// Package apitest is the shared setup of the API tests: a fresh database, a fake family hub with the parent Admin and a
// fake family budget per test, requests straight into the handler.
package apitest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/frankandreas/family-hub/go/hub"
	"github.com/frankandreas/family-hub/go/hub/fakehub"

	"github.com/frankandreas/family-inventory/backend/internal/api"
	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/bin"
	"github.com/frankandreas/family-inventory/backend/internal/budget"
	"github.com/frankandreas/family-inventory/backend/internal/budget/fakebudget"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/people"
)

// Admin is the parent every test starts with.
const Admin = "Admin"

// The test routes: only the test handler has them (see testRoutes).
const (
	// ChangeRoute is a POST route behind the login for the tests of the change header (conftest's change_route): it
	// answers {"changed": true}.
	ChangeRoute = "/api/_test/change"
	// RefuseRoute is a POST route behind the login that always refuses with 409 {"detail": {"code": "refused",
	// "n": 3}}, for what the login adds to an answer that is an error.
	RefuseRoute = "/api/_test/refuse"
)

// Headers are request headers, as the Python helpers pass them around.
type Headers map[string]string

// With is a copy of h with more headers added (later ones win).
func (h Headers) With(more ...Headers) Headers {
	out := Headers{}
	for _, part := range append([]Headers{h}, more...) {
		for k, v := range part {
			out[k] = v
		}
	}
	return out
}

var (
	// CSRF is what a change made with the hub's cookie must carry (auth.CSRFValue).
	CSRF = Headers{auth.CSRFHeader: auth.CSRFValue}
	// OutsideIP marks a request as coming through the Cloudflare tunnel (helpers.OUTSIDE).
	OutsideIP = Headers{auth.TunnelHeader: "203.0.113.7"}
)

// Bearer logs in with a hub token as Authorization: Bearer.
func Bearer(token string) Headers { return Headers{"Authorization": "Bearer " + token} }

// Cookie logs in with the person's hub_session cookie, as the browser does at home; csrf adds the header a change
// needs.
func Cookie(name string, csrf bool) Headers {
	h := Headers{"Cookie": auth.CookieName + "=" + fakehub.Token(name)}
	if csrf {
		return h.With(CSRF)
	}
	return h
}

// Outside is a request through the Cloudflare tunnel, logged in with Cloudflare Access's token for name.
func Outside(name string, extra ...Headers) Headers {
	return OutsideIP.With(append([]Headers{{auth.CloudflareHeader: fakehub.CloudflareToken(name)}}, extra...)...)
}

// World is one test's app: its database, hub client, fake hub, budget client, fake budget, login and people, and the
// handler.
type World struct {
	t  *testing.T
	DB *sql.DB
	// DataDir is the folder of the app's files (DATA_DIR), empty at first.
	DataDir string
	Client  *hub.Client
	Hub     *fakehub.Hub
	// BudgetClient asks Budget, until a test changes its Transport.
	BudgetClient *budget.Client
	Budget       *fakebudget.Budget
	Auth         *auth.Auth
	People       *people.People
	Purger       *bin.Purger
	Handler      http.Handler

	mu  sync.Mutex
	now time.Time
}

// SetNow fixes the app's clock at `at` (naive UTC, as the database holds it), as conftest's now fixture does; call it
// again to move it. Until it is called the clock is the real one.
func (w *World) SetNow(at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = at
}

// Now is the app's clock (Deps.Now): the moment SetNow fixed, or the real time.
func (w *World) Now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.now.IsZero() {
		return time.Now().UTC()
	}
	return w.now
}

// New is conftest's setup: an empty database, a data folder of its own, and a fake hub with the parent Admin, who is
// logged in: their row exists (id 1), and the next request asks the hub again. The fake budget is empty and switched on.
// The routine people refresh runs inline (People.InBackground false), so a test sees its effect at once.
func New(t *testing.T) *World {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	t.Setenv("DEFAULT_LANGUAGE", "de")
	conn, err := db.Open("sqlite:///" + filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Setup(conn); err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := &hub.Client{DefaultAppKey: "inventory"}
	a := auth.New(conn, client, quiet)
	a.People.InBackground = false
	w := &World{t: t, DB: conn, Client: client, Auth: a, People: a.People, DataDir: dir}
	w.Budget = fakebudget.New()
	w.BudgetClient = &budget.Client{Transport: w.Budget.Transport}
	t.Setenv("BUDGET_URL", w.Budget.Base)
	t.Setenv("BUDGET_PUBLIC_URL", "http://budget.local.test")
	w.Purger = &bin.Purger{DB: conn, Log: quiet}
	a.People.Now = w.Now
	w.Hub = fakehub.New(client, a.People.Forget)
	w.Hub.Add(Admin, "PARENT")

	mux := http.NewServeMux()
	mux.Handle("/api/_test/", testRoutes(a))
	mux.Handle("/", api.New(api.Deps{
		DB: conn, Hub: client, Auth: a, Budget: w.BudgetClient, Purger: w.Purger, Now: w.Now,
	}))
	w.Handler = mux

	t.Cleanup(func() {
		// A refresh still running beside a request finishes before the database goes
		a.People.WaitForRunning(context.Background(), 5*time.Second)
		client.Forget(nil)
		a.People.Forget()
		a.Forget()
		conn.Close()
	})
	w.Login(Admin)
	client.Forget(nil)
	a.People.Forget()
	return w
}

func testRoutes(a *auth.Auth) http.Handler {
	mux := http.NewServeMux()
	config := huma.DefaultConfig("test", "0")
	config.CreateHooks = nil
	h := humago.New(mux, config)
	loggedIn := huma.Middlewares{a.Middleware(h)}
	huma.Register(h, huma.Operation{
		OperationID: "test-change", Method: http.MethodPost, Path: ChangeRoute, Middlewares: loggedIn,
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body map[string]bool }, error) {
		return &struct{ Body map[string]bool }{map[string]bool{"changed": true}}, nil
	})
	huma.Register(h, huma.Operation{
		OperationID: "test-refuse", Method: http.MethodPost, Path: RefuseRoute, Middlewares: loggedIn,
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body map[string]bool }, error) {
		return nil, apierr.New(http.StatusConflict, "refused", map[string]any{"n": 3})
	})
	return mux
}

// Response is an answer of the handler.
type Response struct {
	t      *testing.T
	Status int
	Header http.Header
	Body   []byte
}

// Decode reads the JSON body into v.
func (r *Response) Decode(v any) {
	r.t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		r.t.Fatalf("answer %d is not the JSON expected (%v): %s", r.Status, err, r.Body)
	}
}

// JSON is the body as a JSON object.
func (r *Response) JSON() map[string]any {
	r.t.Helper()
	var m map[string]any
	r.Decode(&m)
	return m
}

// List is the body as a JSON list of objects.
func (r *Response) List() []map[string]any {
	r.t.Helper()
	var l []map[string]any
	r.Decode(&l)
	return l
}

// Detail is the body's "detail" (an error's code, or the code with its values).
func (r *Response) Detail() any { return r.JSON()["detail"] }

// Do sends a request to the handler; body (unless nil) goes as JSON.
func (w *World) Do(method, path string, body any, headers ...Headers) *Response {
	w.t.Helper()
	if body == nil {
		return w.send(method, path, nil, headers)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		w.t.Fatal(err)
	}
	return w.send(method, path, bytes.NewReader(raw), headers)
}

func (w *World) send(method, path string, body io.Reader, headers []Headers) *Response {
	return w.Serve(newRequest(method, path, body, headers))
}

func newRequest(method, path string, body io.Reader, headers []Headers) *http.Request {
	req := httptest.NewRequest(method, path, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, h := range headers {
		for k, v := range h {
			req.Header.Set(k, v)
		}
	}
	return req
}

// Serve is the handler's answer to the request. It never ends the test, so it may run in a goroutine.
func (w *World) Serve(req *http.Request) *Response {
	rec := httptest.NewRecorder()
	w.Handler.ServeHTTP(rec, req)
	return &Response{t: w.t, Status: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes()}
}

// Get is Do with GET and no body.
func (w *World) Get(path string, headers ...Headers) *Response {
	w.t.Helper()
	return w.Do(http.MethodGet, path, nil, headers...)
}

// Call is a request as `who`, logged in with their hub token (Bearer logins need no CSRF header).
func (w *World) Call(who, method, path string, body any) *Response {
	w.t.Helper()
	return w.Do(method, path, body, Bearer(fakehub.Token(who)))
}

// Login is the (fake) hub's login of a person it lists, as the app gets it; their first request is made.
func (w *World) Login(name string) Headers {
	w.t.Helper()
	headers := Bearer(fakehub.Token(name))
	if r := w.Get("/api/me", headers); r.Status != http.StatusOK {
		w.t.Fatalf("login of %s: %d %s", name, r.Status, r.Body)
	}
	return headers
}

// AddPerson adds a family member in the (fake) hub with access to the inventory (role "" is CHILD) and returns their
// headers. The app's row for them appears with their first request (or the next refresh of the people).
func (w *World) AddPerson(name, role string) Headers {
	if role == "" {
		role = "CHILD"
	}
	return Bearer(w.Hub.Add(name, role))
}

// RemoveFromHub: the hub no longer lists the person for the inventory; their data stays here, hidden.
func (w *World) RemoveFromHub(name string) { w.Hub.RemoveAccess(name) }

// CreateThing is a thing added through the API by the person behind headers: its JSON as the app answers it.
func (w *World) CreateThing(headers Headers, fields map[string]any) map[string]any {
	w.t.Helper()
	r := w.Do(http.MethodPost, "/api/things", fields, headers, CSRF)
	if r.Status != http.StatusCreated {
		w.t.Fatalf("adding %v: %d %s", fields, r.Status, r.Body)
	}
	return r.JSON()
}
