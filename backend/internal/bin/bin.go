// Package bin: what was deleted stays 30 days, comes back on request, and is then removed for good (spec). Who sees what
// in it is package visibility's: only what the viewer could see and change if it weren't deleted, so the bin is no way
// round the hidden things or the receipts.
package bin

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/files"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/visibility"
)

const (
	retention  = 30 * 24 * time.Hour
	purgeEvery = time.Hour
)

// PurgeOn is when something deleted at the moment is removed for good.
func PurgeOn(deletedAt db.Time) db.Time { return db.Time{Time: deletedAt.Add(retention)} }

// Binned is an attachment in the bin and the name of its thing, which is not in the bin.
type Binned struct {
	q.Attachment
	ThingName string
}

// outsideTheBin is the thing as it would be if it weren't deleted, to ask package visibility about it.
func outsideTheBin(t *store.Thing) *store.Thing {
	live := *t
	live.DeletedAt = db.NullTime{}
	return &live
}

// couldSee: the viewer would see the attachment if neither it nor its thing were deleted.
func couldSee(v auth.Viewer, t *store.Thing, a q.Attachment) bool {
	a.DeletedAt = db.NullTime{}
	return visibility.SeesAttachment(v, outsideTheBin(t), a)
}

func newestFirst(a, b db.NullTime) int { return b.V.Compare(a.V.Time) }

// Things is the things in the bin that the viewer could change, the last deleted first.
func Things(ctx context.Context, tx q.DBTX, v auth.Viewer) ([]*store.Thing, error) {
	found, err := store.Visible(ctx, tx, v, true)
	if err != nil {
		return nil, err
	}
	found = slices.DeleteFunc(found, func(t *store.Thing) bool { return !visibility.CanChange(v, outsideTheBin(t)) })
	slices.SortStableFunc(found, func(a, b *store.Thing) int { return newestFirst(a.DeletedAt, b.DeletedAt) })
	return found, nil
}

// Attachments is the binned files of things that are not in the bin themselves (those come back with their thing), the
// last deleted first.
func Attachments(ctx context.Context, tx q.DBTX, v auth.Viewer) ([]Binned, error) {
	things, err := store.Visible(ctx, tx, v, false)
	if err != nil {
		return nil, err
	}
	var found []Binned
	for _, t := range things {
		if !visibility.CanChange(v, t) {
			continue
		}
		for _, a := range t.Attachments {
			if a.DeletedAt.Valid && couldSee(v, t, a) {
				found = append(found, Binned{Attachment: a, ThingName: t.Name})
			}
		}
	}
	slices.SortStableFunc(found, func(a, b Binned) int { return newestFirst(a.DeletedAt, b.DeletedAt) })
	return found, nil
}

// RestoreThing takes the thing out of the bin, with its files but those deleted on their own.
func RestoreThing(ctx context.Context, tx q.DBTX, v auth.Viewer, id string, now db.Time) error {
	t, err := store.Get(ctx, tx, id)
	if err != nil {
		return err
	}
	if t == nil || !t.DeletedAt.Valid || !visibility.CanChange(v, outsideTheBin(t)) {
		return apierr.New(http.StatusNotFound, "thing_not_found", nil)
	}
	return q.New(tx).RestoreThing(ctx, q.RestoreThingParams{UpdatedAt: now, ID: t.ID})
}

// RestoreAttachment takes the file out of the bin. While its thing is in the bin too, only who could restore the file is
// told so: to everyone else it isn't there. The cover stays as it is, so nothing of the thing changes.
func RestoreAttachment(ctx context.Context, tx q.DBTX, v auth.Viewer, id string) error {
	a, t, err := store.OfAttachment(ctx, tx, id)
	if err != nil {
		return err
	}
	if a == nil || !a.DeletedAt.Valid || !visibility.CanChange(v, outsideTheBin(t)) || !couldSee(v, t, *a) {
		return apierr.New(http.StatusNotFound, "attachment_not_found", nil)
	}
	if t.DeletedAt.Valid {
		return apierr.New(http.StatusConflict, "thing_in_bin", nil)
	}
	return q.New(tx).RestoreAttachment(ctx, a.ID)
}

// Purger removes for good what has been in the bin for more than 30 days. There is no scheduler on the NAS: the start
// of the app and its start page ask for it.
type Purger struct {
	DB  *sql.DB
	Log *slog.Logger // nil: the default
	// RemoveFile removes an attachment's files (nil: files.Remove); tests put another in its place.
	RemoveFile func(id string) error
	// InBackground: IfDue purges beside its caller. Tests switch it off, so each sees the purge's effect at once; their
	// own tests of the background switch it on.
	InBackground bool

	mu      sync.Mutex
	last    time.Time     // when the last purge began; zero: not yet
	running chan struct{} // closed when the running purge ends; nil: none
}

// NewPurger is the purger of the app's database, purging in the background.
func NewPurger(conn *sql.DB) *Purger { return &Purger{DB: conn, InBackground: true} }

func (p *Purger) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

// claim says whether a purge is to begin now, and counts it as begun: none is running, and the last began an hour ago.
func (p *Purger) claim(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running != nil || !p.last.IsZero() && now.Sub(p.last) < purgeEvery {
		return false
	}
	p.last, p.running = now, make(chan struct{})
	return true
}

// IfDue purges, unless that was tried within the last hour. Housekeeping never takes down the start or the start page: in
// the background they don't wait for it, the end of ctx doesn't end it, and a failure is logged and tried again in an hour.
// The purge is claimed before the goroutine starts, so a Wait right after sees it.
func (p *Purger) IfDue(ctx context.Context, now db.Time) {
	if !p.claim(now.Time) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if p.InBackground {
		go p.quietly(ctx, now)
	} else {
		p.quietly(ctx, now)
	}
}

func (p *Purger) quietly(ctx context.Context, now db.Time) {
	defer func() {
		p.mu.Lock()
		close(p.running)
		p.running = nil
		p.mu.Unlock()
	}()
	// A panic beside the caller would end the whole server: log it (its type and where, never its value) and go on
	defer func() {
		if r := recover(); r != nil {
			p.log().Error("Purge of the bin panicked", "panic", fmt.Sprintf("%T", r), "stack", string(debug.Stack()))
		}
	}()
	if _, err := p.Run(ctx, now); err != nil {
		p.log().Error("Purge of the bin failed", "error", err)
	}
}

// Wait waits until a running purge of IfDue has finished, not longer than ctx, and says whether none is running any more.
func (p *Purger) Wait(ctx context.Context) bool {
	p.mu.Lock()
	running := p.running
	p.mu.Unlock()
	if running == nil {
		return true
	}
	select {
	case <-running:
		return true
	case <-ctx.Done():
		return false
	}
}

// Run removes what went into the bin more than 30 days before now, rows and files, and returns how many things and
// attachments went.
func (p *Purger) Run(ctx context.Context, now db.Time) (int, error) {
	cutoff := db.NullTime{V: db.Time{Time: now.Add(-retention)}, Valid: true}
	var things int64
	var attachments []string
	err := store.InTx(ctx, p.DB, func(tx *sql.Tx) error {
		queries := q.New(tx)
		var err error
		if attachments, err = queries.PurgeAttachments(ctx, cutoff); err != nil {
			return err
		}
		things, err = queries.PurgeThings(ctx, cutoff)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("bin: %w", err)
	}
	// After the commit: a file without a row is a harmless leftover, a row without its file would be a broken link
	remove := p.RemoveFile
	if remove == nil {
		remove = files.Remove
	}
	for _, id := range attachments {
		if err := remove(id); err != nil {
			// The rows are gone for good already: one stuck file (permissions, busy) must not keep the others
			p.log().Warn("Purge: the file of an attachment could not be removed", "attachment", id, "error", err)
		}
	}
	return int(things) + len(attachments), nil
}
