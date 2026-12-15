// Package people keeps the inventory's people in step with the family hub.
//
// Everyone the hub lets use the inventory gets a row here, linked by hub_id; name, role, language and theme follow the hub.
// A row the hub no longer lists is hidden (is_active false), until the person comes back; what they own stays, their
// Only me things become Parents.
//
// The refresh state (when the last refresh finished, whether one is running) lives in a People value owned by the
// app (auth.Auth.People), not in package variables as in Python: each test gets its own.
package people

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/mattn/go-sqlite3"

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/pytext"
)

const (
	RefreshSeconds = 60
	// BackoffSeconds: after the hub failed to answer, the next try waits this long (requests go on with the people
	// kept here).
	BackoffSeconds = 10
)

// People refreshes the people from the hub: at most every RefreshSeconds unless forced, one refresh at a time.
type People struct {
	DB  *sql.DB
	Hub *hub.Client
	Log *slog.Logger
	// InBackground: the routine refresh (RefreshSoon) runs beside the request. Tests switch it off, so each sees its
	// effect at once; their own tests of the background switch it on.
	InBackground bool
	// Now is the app's clock (api.Deps.Now), for the rows' created_at and updated_at (nil: time.Now).
	Now func() time.Time
	// IntervalNow is the clock of the refresh interval (nil: time.Now, which reads the monotonic clock).
	IntervalNow func() time.Time

	// mu guards the fields below. Python's Condition is a mutex here plus the running refresh's done channel: a waiter
	// can stop waiting after a timeout, and see how the refresh ended.
	mu      sync.Mutex
	last    time.Time // when the last refresh finished; zero: not yet
	running *refresh  // nil: none
}

// New is the people of the app's database, refreshed through client, with the routine refresh in the background.
func New(conn *sql.DB, client *hub.Client, log *slog.Logger) *People {
	return &People{DB: conn, Hub: client, Log: log, InBackground: true}
}

func (p *People) now() time.Time { return read(p.Now) }

func (p *People) intervalNow() time.Time { return read(p.IntervalNow) }

func read(clock func() time.Time) time.Time {
	if clock != nil {
		return clock()
	}
	return time.Now()
}

func (p *People) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

// Forget makes the next chance refresh (tests, and the fake hub's changes).
func (p *People) Forget() {
	p.mu.Lock()
	p.last = time.Time{}
	p.mu.Unlock()
}

// refresh is one run of a refresh. err and applied are set before done is closed, and read only after.
type refresh struct {
	done chan struct{}
	err  error
	// applied: the hub listed people, and they are the ones kept here now. False without an err: it listed no one.
	applied bool
}

// claim starts a refresh, unless one is running or (not forced) the last is younger than RefreshSeconds (nil: it
// doesn't start). The caller holds p.mu and then calls run.
func (p *People) claim(force bool) *refresh {
	if p.running != nil || (!force && !p.last.IsZero() && p.intervalNow().Sub(p.last) < RefreshSeconds*time.Second) {
		return nil
	}
	p.running = &refresh{done: make(chan struct{})}
	return p.running
}

// Refresh takes the inventory's people from the hub, at most every RefreshSeconds unless forced. Asked with the login of
// the person using the app; when the hub answers no one (that person has no access), nothing changes. One refresh at
// a time: other requests meanwhile go on with the people kept here instead of waiting for a slow hub. Returns
// whether it went to the hub (false: skipped).
func (p *People) Refresh(ctx context.Context, login hub.Login, force bool) (bool, error) {
	p.mu.Lock()
	mine := p.claim(force)
	p.mu.Unlock()
	if mine == nil {
		return false, nil
	}
	p.run(ctx, mine, login)
	return true, mine.err
}

// refreshNowWait is how long RefreshNow waits for others' refreshes: the one running and the one after it.
const refreshNowWait = 2 * hub.TimeoutSeconds * time.Second

// RefreshNow is a forced Refresh that isn't skipped, for what must be the hub's state as of now. Only a refresh that
// began after the call counts, its own or another request's: one already running may have asked the hub before the
// change that matters here, so RefreshNow waits for it to end. Returns whether the hub listed people, who are now the
// ones kept here (false: it listed no one for this login, nothing changed), or why that refresh failed;
// hub.ErrUnavailable when the others take too long.
func (p *People) RefreshNow(ctx context.Context, login hub.Login) (bool, error) {
	timer := time.NewTimer(refreshNowWait)
	defer timer.Stop()
	p.mu.Lock()
	before := p.running
	p.mu.Unlock()
	for {
		p.mu.Lock()
		other := p.running
		mine := p.claim(true)
		p.mu.Unlock()
		if mine != nil {
			p.run(ctx, mine, login)
			return mine.applied, mine.err
		}
		select {
		case <-other.done:
		case <-ctx.Done():
			return false, ctx.Err()
		case <-timer.C:
			return false, fmt.Errorf("%w: another refresh of the people takes too long", hub.ErrUnavailable)
		}
		// The hub listing no one for another login says nothing about this one
		if other != before && (other.applied || other.err != nil) {
			return other.applied, other.err
		}
	}
}

// applyTimeout limits a refresh's work in the database. The hub's answer has its own limit (hub.TimeoutSeconds).
const applyTimeout = 5 * time.Second

// errAborted is the outcome of a refresh that panicked.
var errAborted = errors.New("people: the refresh was aborted")

// run is a claimed refresh, with its outcome in r. The request that started it may hang up meanwhile: the refresh
// still ends (a half-aborted one helps no one).
func (p *People) run(ctx context.Context, r *refresh, login hub.Login) {
	r.err = errAborted
	defer func() {
		p.mu.Lock()
		p.running = nil
		close(r.done)
		p.mu.Unlock()
	}()
	r.applied, r.err = p.fetchAndApply(context.WithoutCancel(ctx), login)
}

// fetchAndApply returns whether the hub listed people and they were applied.
func (p *People) fetchAndApply(ctx context.Context, login hub.Login) (bool, error) {
	people, err := p.Hub.FetchPeople(login)
	if err != nil {
		if errors.Is(err, hub.ErrUnavailable) {
			p.mu.Lock()
			p.last = p.intervalNow().Add(-(RefreshSeconds - BackoffSeconds) * time.Second)
			p.mu.Unlock()
		}
		return false, err
	}
	if len(people) == 0 {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	err = p.apply(ctx, people)
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code == sqlite3.ErrConstraint {
		// Another process got there first: start from what it wrote
		err = p.apply(ctx, people)
	}
	if err != nil {
		return false, err
	}
	p.mu.Lock()
	p.last = p.intervalNow()
	p.mu.Unlock()
	return true, nil
}

// RefreshSoon is the routine refresh, when one is due: beside the request instead of in it. On a NAS short of memory
// a call to the hub can take a second or two, and the request needn't wait: it goes on with the people kept here, as
// it does while the hub is down. A hub that doesn't answer is asked again after BackoffSeconds. What can't wait
// (someone the app doesn't know yet, a role changed) stays in the request (RefreshNow).
//
// Unlike Python the refresh is claimed before the goroutine starts, so WaitForRunning right after sees it.
func (p *People) RefreshSoon(login hub.Login) {
	p.mu.Lock()
	mine := p.claim(false)
	p.mu.Unlock()
	if mine == nil {
		return
	}
	if p.InBackground {
		go p.quietly(mine, login)
	} else {
		p.quietly(mine, login)
	}
}

func (p *People) quietly(mine *refresh, login hub.Login) {
	// A panic beside the request would end the whole server: log it (its type and where, never its value, which may
	// carry the login) and go on serving. run has released the refresh by then.
	defer func() {
		if r := recover(); r != nil {
			p.log().Error("The people refresh panicked", "panic", fmt.Sprintf("%T", r), "stack", string(debug.Stack()))
		}
	}()
	p.run(context.Background(), mine, login)
	switch err := mine.err; {
	case errors.Is(err, hub.ErrUnavailable):
		p.log().Warn("The family hub's people can't be fetched; the people kept here stay", "error", err)
	case err != nil:
		p.log().Error("The people refresh failed", "error", err)
	}
}

// WaitForRunning waits until a running refresh has finished, at most d and not longer than ctx; how it ended is not
// said. For a changed theme, whose refresh is tried again at the next request (auth), and for tests. Who needs the
// hub's state as of now uses RefreshNow; everyone else goes on without waiting.
func (p *People) WaitForRunning(ctx context.Context, d time.Duration) {
	p.mu.Lock()
	running := p.running
	p.mu.Unlock()
	if running == nil {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-running.done:
	case <-ctx.Done():
	case <-timer.C:
	}
}

// nameKey is Python's name.strip().casefold(): names are unique regardless of case.
func nameKey(name string) string { return pytext.Casefold(pytext.Strip(name)) }

func language(l string) sql.NullString {
	if l == "de" || l == "en" {
		return sql.NullString{String: l, Valid: true}
	}
	return sql.NullString{}
}

func nullable(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func (p *People) apply(ctx context.Context, people []hub.Person) error {
	for _, person := range people {
		if person.Role != "PARENT" && person.Role != "CHILD" {
			return fmt.Errorf("people: the hub sent the unknown role %q", person.Role)
		}
	}
	now := db.Time{Time: p.now()}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qtx := q.New(tx)
	rows, err := qtx.AllUsers(ctx)
	if err != nil {
		return err
	}
	byHub := map[int64]q.User{}
	for _, row := range rows {
		byHub[row.HubID] = row
	}
	matched := map[int]q.User{} // by the person's hub id
	listed := map[int64]bool{}  // row ids
	hubName := map[int64]string{}
	for _, person := range people {
		if row, ok := byHub[int64(person.ID)]; ok {
			matched[person.ID] = row
			listed[row.ID] = true
			hubName[row.ID] = person.Name
		}
	}

	// Names are unique here too: before renaming, every row in the way steps aside (names may be swapped in the
	// hub, or a hidden person's name taken by someone new, who then keeps it)
	wanted := map[string]bool{}
	for _, person := range people {
		wanted[nameKey(person.Name)] = true
	}
	setName := func(id int64, name string) error {
		return qtx.SetUserName(ctx, q.SetUserNameParams{Name: name, NameKey: nameKey(name), ID: id})
	}
	for _, row := range rows {
		switch {
		case listed[row.ID] && row.Name != hubName[row.ID]:
			err = setName(row.ID, fmt.Sprintf("~%d", row.ID))
		case !listed[row.ID] && wanted[row.NameKey]:
			err = setName(row.ID, fmt.Sprintf("%s (%d)", row.Name, row.ID))
		}
		if err != nil {
			return err
		}
	}

	// As SQLAlchemy flushes: the updates (in id order), then the new rows
	for _, row := range rows {
		if !listed[row.ID] {
			if err := qtx.HideUser(ctx, row.ID); err != nil {
				return err
			}
			if !row.IsActive {
				continue
			}
			// Nothing stays invisible for ever: a removed person's Only me things go to the parents. One-way: back in
			// the hub, the person finds them as Parents
			err := qtx.RemovedPersonsThingsToParents(ctx, q.RemovedPersonsThingsToParentsParams{
				Now: now, OwnerID: sql.NullInt64{Int64: row.ID, Valid: true},
			})
			if err != nil {
				return err
			}
		}
	}
	for _, person := range people {
		if row, ok := matched[person.ID]; ok {
			err = qtx.UpdateUserFromHub(ctx, q.UpdateUserFromHubParams{
				Name: person.Name, NameKey: nameKey(person.Name), Role: person.Role,
				Language: language(person.Language), Theme: nullable(person.Theme),
				ID: row.ID,
			})
			if err != nil {
				return err
			}
		}
	}
	for _, person := range people {
		if _, ok := matched[person.ID]; !ok {
			err = qtx.InsertUser(ctx, q.InsertUserParams{
				HubID: int64(person.ID), Name: person.Name, NameKey: nameKey(person.Name), Role: person.Role,
				Language: language(person.Language), Theme: nullable(person.Theme),
				CreatedAt: now,
			})
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
