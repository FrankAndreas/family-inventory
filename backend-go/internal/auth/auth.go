// Package auth says who is logged in: the family hub's login.
//
// At home the browser sends the hub's cookie hub_session (set for local.<domain>, so every family app gets it);
// tests and scripts may send the same token as Authorization: Bearer. The hub says whose login it is and whether
// they may use the inventory; the inventory's people come from the hub too (package people). From outside (through the
// Cloudflare tunnel) the Viewer says so, and the rules about what an outside viewer sees build on it.
package auth

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/people"
)

const (
	CookieName = "hub_session"
	// CSRFHeader: with the cookie, a change must carry this header. Another site can make the browser send the
	// cookie (sibling apps share the site), but not a custom header without this app allowing it.
	CSRFHeader = "X-Requested-With"
	CSRFValue  = "inventory"
	// TunnelHeader: Cloudflare sets it on everything through its tunnel.
	TunnelHeader = "Cf-Connecting-Ip"
	// CloudflareHeader: from outside, Cloudflare Access sends the login it checked (the person's e-mail code).
	CloudflareHeader = "Cf-Access-Jwt-Assertion"
	// RenewHeader: the hub login is in its last week; the page sends the browser once through the hub, which renews
	// it (api.ts).
	RenewHeader = "X-Hub-Renew"
)

var safeMethods = map[string]bool{http.MethodGet: true, http.MethodHead: true, http.MethodOptions: true}

// Viewer is who is looking, and from where: the visibility rules need both.
type Viewer struct {
	q.User
	Outside bool
}

func (v Viewer) IsParent() bool { return v.Role == "PARENT" }

type forcedKey struct {
	person int
	login  string // hub.Key of the login
}

// Auth resolves the requests' logins. It owns the app's People and the memory of forced refreshes (Python's
// module-level _forced_for), so each test starts afresh.
type Auth struct {
	DB     *sql.DB
	Hub    *hub.Client
	People *people.People
	Log    *slog.Logger

	mu sync.Mutex
	// The login theme a people refresh was last forced for, per person and login: one person's logins on several
	// devices can carry different looks and mustn't take turns forcing (family-sized, so never pruned)
	forcedFor map[forcedKey]string
}

// New is the login of the app's database, asked through client, with its own People.
func New(conn *sql.DB, client *hub.Client, log *slog.Logger) *Auth {
	return &Auth{DB: conn, Hub: client, People: people.New(conn, client, log), Log: log}
}

func (a *Auth) log() *slog.Logger {
	if a.Log != nil {
		return a.Log
	}
	return slog.Default()
}

// Forget drops the memory of forced refreshes (tests).
func (a *Auth) Forget() {
	a.mu.Lock()
	a.forcedFor = nil
	a.mu.Unlock()
}

// IsOutside says whether the request came through the Cloudflare tunnel.
func IsOutside(r *http.Request) bool {
	_, ok := r.Header[TunnelHeader]
	return ok
}

// RequestToken is the hub token of the request (empty: none), and whether it came as the cookie.
func RequestToken(r *http.Request) (string, bool) {
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if strings.EqualFold(scheme, "bearer") && strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value), false
	}
	if cookie, err := r.Cookie(CookieName); err == nil && cookie.Value != "" {
		return cookie.Value, true
	}
	return "", false
}

// RequestLogin is the request's login (nil: none), and whether a change needs the header. From outside only
// Cloudflare Access's login counts: a hub login arriving that way can only be a stolen home cookie (family-hub
// README, "For apps"), and Cloudflare's own cookie comes with every request. At home the hub's token; a Cloudflare
// token there is passed on as one and is no login.
func RequestLogin(r *http.Request) (*hub.Login, bool) {
	if IsOutside(r) {
		ip := r.Header.Get(TunnelHeader)
		if assertion := r.Header.Get(CloudflareHeader); assertion != "" {
			return &hub.Login{Token: assertion, OutsideIP: &ip}, true
		}
		return nil, true
	}
	token, fromCookie := RequestToken(r)
	if token == "" {
		return nil, fromCookie
	}
	return &hub.Login{Token: token}, fromCookie
}

func notLoggedIn() error {
	return &apierr.Error{
		Status: http.StatusUnauthorized, Detail: "not_logged_in", Headers: http.Header{"Www-Authenticate": {"Bearer"}},
	}
}

// Resolve is the person behind the request's login, and whether the hub login asks to be renewed. The errors are
// the API's answers: 401 not_logged_in (with WWW-Authenticate), 403 csrf, 403 no_access, 503 hub_unavailable;
// anything else is an error 500.
func (a *Auth) Resolve(r *http.Request) (Viewer, bool, error) {
	login, needsHeader := RequestLogin(r)
	outside := IsOutside(r)
	if login == nil {
		return Viewer{}, false, notLoggedIn()
	}
	if needsHeader && !safeMethods[r.Method] && r.Header.Get(CSRFHeader) != CSRFValue {
		return Viewer{}, false, apierr.New(http.StatusForbidden, "csrf", nil)
	}
	user, renew, err := a.resolve(r.Context(), *login, outside)
	if errors.Is(err, hub.ErrUnavailable) {
		a.log().Warn("The family hub can't be reached", "error", err)
		return Viewer{}, false, apierr.New(http.StatusServiceUnavailable, "hub_unavailable", nil)
	}
	if err != nil {
		return Viewer{}, false, err
	}
	return Viewer{User: user, Outside: outside}, renew, nil
}

func (a *Auth) active(ctx context.Context, hubID int) (q.User, bool, error) {
	user, err := q.New(a.DB).ActiveUserByHubID(ctx, int64(hubID))
	if errors.Is(err, sql.ErrNoRows) {
		return q.User{}, false, nil
	}
	return user, err == nil, err
}

func (a *Auth) forced(key forcedKey) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	theme, ok := a.forcedFor[key]
	return theme, ok
}

func (a *Auth) setForced(key forcedKey, theme string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.forcedFor == nil {
		a.forcedFor = map[forcedKey]string{}
	}
	a.forcedFor[key] = theme
}

func (a *Auth) settled(key forcedKey) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.forcedFor, key)
}

func (a *Auth) resolve(ctx context.Context, login hub.Login, outside bool) (q.User, bool, error) {
	session, err := a.Hub.Session(login)
	if err != nil {
		return q.User{}, false, err
	}
	person := session.Person
	if person == nil {
		if outside {
			// Cloudflare let the address in, but the hub knows no one with it (not confirmed there)
			return q.User{}, false, apierr.New(http.StatusForbidden, "no_access", nil)
		}
		return q.User{}, false, notLoggedIn()
	}
	if !session.Access {
		return q.User{}, false, apierr.New(http.StatusForbidden, "no_access", nil)
	}
	key := forcedKey{person.ID, hub.Key(login)}
	user, found, err := a.active(ctx, person.ID)
	if err != nil {
		return q.User{}, false, err
	}
	if !found {
		// Given access a moment ago: the people kept here are older than that
		if _, err := a.People.RefreshNow(ctx, login); err != nil {
			return q.User{}, false, err
		}
		if user, found, err = a.active(ctx, person.ID); err != nil {
			return q.User{}, false, err
		}
	}
	if !found {
		return q.User{}, false, apierr.New(http.StatusForbidden, "no_access", nil)
	}
	reload := func() error {
		user, found, err = a.active(ctx, person.ID)
		if err == nil && !found {
			// The refresh hid the row: removed from the hub a moment ago, whatever the kept login says. The row still has
			// its old role, which must not count any more; their next request gets the same answer
			err = apierr.New(http.StatusForbidden, "no_access", nil)
		}
		return err
	}
	switch {
	case user.Role != person.Role:
		// The hub's role may be newer than the row's (refreshed once a minute); a hub that doesn't answer now is a
		// 503, not an error 500. Not skipped for a running refresh: the old role may allow more
		applied, err := a.People.RefreshNow(ctx, login)
		if err != nil {
			return q.User{}, false, err
		}
		if err := reload(); err != nil {
			return q.User{}, false, err
		}
		if !applied && user.Role != person.Role {
			// The hub listed no one for this login, so the row can't be settled: the lower of the two roles counts for
			// this request. They differ, so one of them is CHILD
			user.Role = "CHILD"
		}
	case user.Theme.String != person.Theme:
		// The look (theme) picked in the hub a moment ago: the people kept here don't have it yet. The kept
		// login can also be older than the people: during an outage the person kept here still answers. Once per
		// person and login theme: when the login is the older one, another refresh can't settle it
		if was, ok := a.forced(key); !ok || was != person.Theme {
			ran, err := a.People.Refresh(ctx, login, true)
			if errors.Is(err, hub.ErrUnavailable) {
				ran = true
			} else if err != nil {
				return q.User{}, false, err
			}
			if ran {
				a.setForced(key, person.Theme)
			} else {
				// Skipped, another refresh is running and may have fetched before the change: wait, and force
				// again at the next request
				a.People.WaitForRunning(ctx, hub.TimeoutSeconds*time.Second)
			}
			if err := reload(); err != nil {
				return q.User{}, false, err
			}
		}
	default:
		// Settled: a look set back to an earlier one must be forced anew
		a.settled(key)
	}
	// The routine refresh comes last and runs beside the request, so nobody waits for the hub's people list. Started
	// earlier it would be the one refresh at a time, and what the request must know now would be skipped for it
	a.People.RefreshSoon(login)
	return user, session.Renew, nil
}

type viewerKey struct{}

// Middleware is the Huma operation middleware of the routes behind the login: it resolves the viewer (ViewerFrom),
// sets X-Hub-Renew when the hub asks, or answers the error.
func (a *Auth) Middleware(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		r, _ := humago.Unwrap(ctx)
		viewer, renew, err := a.Resolve(r)
		if err != nil {
			apierr.Write(api, ctx, err)
			return
		}
		if renew {
			ctx = &renewing{ctx}
		}
		next(huma.WithValue(ctx, viewerKey{}, viewer))
	}
}

// renewing adds X-Hub-Renew to an answer that went well. FastAPI drops the headers a dependency set when the
// endpoint raises, so an error answer doesn't ask for the renewal (the next request will).
type renewing struct{ inner }

// inner names the embedded context otherwise than Context, which huma.Context has as a method
type inner = huma.Context

func (c *renewing) SetStatus(code int) {
	if code < http.StatusBadRequest {
		c.inner.SetHeader(RenewHeader, "1")
	}
	c.inner.SetStatus(code)
}

// Unwrap lets humago.Unwrap reach the request.
func (c *renewing) Unwrap() huma.Context { return c.inner }

// ViewerFrom is the viewer Middleware resolved for the request.
func ViewerFrom(ctx context.Context) Viewer {
	return ctx.Value(viewerKey{}).(Viewer)
}
