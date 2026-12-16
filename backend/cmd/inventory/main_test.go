package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/frankandreas/family-hub/go/hub"
	"github.com/frankandreas/family-hub/go/hub/fakehub"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/bin"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/files"
)

func TestServeListensOn8000OrTheGivenPort(t *testing.T) {
	cases := []struct {
		args []string
		addr string
	}{
		{nil, ":8000"},
		{[]string{"--port", "8101"}, ":8101"},
		{[]string{"--port=8101"}, ":8101"},
	}
	for _, c := range cases {
		addr, err := serveAddr(c.args)
		if err != nil || addr != c.addr {
			t.Errorf("%v: %q %v, want %q", c.args, addr, err, c.addr)
		}
	}
	for _, bad := range [][]string{{"--port"}, {"--port", "x"}, {"--port", "0"}, {"--port", "70000"}, {"other"}} {
		if addr, err := serveAddr(bad); err == nil {
			t.Errorf("%v: %q, want an error", bad, addr)
		}
	}
}

func TestBackupWritesTheDatabaseOfDatabaseURL(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATABASE_URL", "sqlite:///"+filepath.Join(dir, "inventory.db"))
	conn, err := db.Open(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Setup(conn); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	var out bytes.Buffer
	if err := backup([]string{"-"}, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte("SQLite format 3\x00")) {
		t.Error("not an SQLite file")
	}
	for _, bad := range [][]string{nil, {"a", "b"}} {
		if err := backup(bad, &out); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

// The container has no tzdata of its own to rely on: time/tzdata is linked in (main.go), so the family's zone loads
// even where ZONEINFO points nowhere.
func TestTimeZoneIsBuiltIn(t *testing.T) {
	t.Setenv("ZONEINFO", t.TempDir())
	if _, err := time.LoadLocation("Europe/Zurich"); err != nil {
		t.Fatal(err)
	}
}

// oldInTheBin is a thing with a photo, in the bin for 40 days, and the headers of the parent who put it there.
func oldInTheBin(t *testing.T, w *apitest.World) (parent apitest.Headers, thing, photo map[string]any) {
	t.Helper()
	parent = w.Login(apitest.Admin)
	thing = w.CreateThing(parent, map[string]any{"name": "Alt"})
	photo = w.Upload(parent, thing, "PHOTO", false)
	if r := w.Do(http.MethodDelete, "/api/things/"+thing["id"].(string), nil, parent, apitest.CSRF); r.Status != http.StatusNoContent {
		t.Fatalf("deleting: %d %s", r.Status, r.Body)
	}
	if _, err := w.DB.Exec("UPDATE things SET deleted_at = ?", db.Time{Time: time.Now().AddDate(0, 0, -40)}); err != nil {
		t.Fatal(err)
	}
	return parent, thing, photo
}

// rows is how many things and attachments there are, also in the bin.
func rows(t *testing.T, w *apitest.World) (n int) {
	t.Helper()
	if err := w.DB.QueryRow("SELECT (SELECT count(*) FROM things) + (SELECT count(*) FROM attachments)").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPurgeRunsAtStart(t *testing.T) {
	w := apitest.New(t)
	oldInTheBin(t, w)
	if err := start(w.DB, w.Purger); err != nil {
		t.Fatal(err)
	}
	if n := rows(t, w); n != 0 {
		t.Errorf("%d rows left", n)
	}
}

// The start's purge runs beside serve, which would end without waiting for it: with a taken port it must not begin. The
// start sets up the database first, so an empty one tells that it wasn't reached.
func TestATakenPortEndsServeBeforeTheStart(t *testing.T) {
	taken, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	t.Setenv("DATABASE_URL", "sqlite:///"+filepath.Join(t.TempDir(), "inventory.db"))
	ended := make(chan error, 1)
	go func() { ended <- serve([]string{"--port", strconv.Itoa(taken.Addr().(*net.TCPAddr).Port)}) }()
	if err := within(t, "serve", ended); !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("serve: %v, want the port in use", err)
	}
	conn, err := db.Open(databaseURL())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var tables int
	if err := conn.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Errorf("the start ran: %d tables and indexes", tables)
	}
}

func TestAFailingPurgeNeverBreaksHomeOrStart(t *testing.T) {
	w := apitest.New(t)
	parent, _, photo := oldInTheBin(t, w)
	if _, err := w.DB.Exec("CREATE TRIGGER stays BEFORE DELETE ON things BEGIN SELECT RAISE(ABORT, 'boom'); END"); err != nil {
		t.Fatal(err)
	}
	logged := captureLog(t)
	w.Purger.Log = nil // the default, as in serve

	if r := w.Get("/api/home", parent); r.Status != http.StatusOK {
		t.Errorf("home: %d %s", r.Status, r.Body)
	}
	if n := strings.Count(logged.String(), "boom"); n != 1 {
		t.Errorf("home met the failing purge %d times, want once: %s", n, logged)
	}
	if err := start(w.DB, &bin.Purger{DB: w.DB}); err != nil {
		t.Errorf("start: %v", err)
	}
	if n := strings.Count(logged.String(), "boom"); n != 2 {
		t.Errorf("start didn't meet the failing purge: %s", logged)
	}
	// All or nothing: the rows are still there, and so is the file
	if n := rows(t, w); n != 2 {
		t.Errorf("%d rows, want the thing and its photo", n)
	}
	path, err := files.Path(photo["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}

// captureLog collects what is logged through the default logger until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &out
}

// within is what comes through the channel; the test ends when nothing does.
func within[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: nothing after 5 seconds", what)
		panic("unreachable")
	}
}

// blocked is a step that tells when it is reached and then waits to be released, at the latest when the test ends.
type blocked struct{ entered, release chan struct{} }

func newBlocked(t *testing.T) (b blocked, release func()) {
	b = blocked{make(chan struct{}), make(chan struct{})}
	release = sync.OnceFunc(func() { close(b.release) })
	t.Cleanup(release)
	return b, release
}

func (b blocked) wait() {
	close(b.entered)
	<-b.release
}

func TestStartDoesNotWaitForTheFilesOfThePurge(t *testing.T) {
	w := apitest.New(t)
	oldInTheBin(t, w)
	removal, release := newBlocked(t)
	purger := bin.NewPurger(w.DB)
	purger.RemoveFile = func(string) error {
		removal.wait()
		return nil
	}
	started := make(chan error, 1)
	go func() { started <- start(w.DB, purger) }()
	if err := within(t, "start", started); err != nil {
		t.Error(err)
	}
	within(t, "the purge", removal.entered)
	release()
	if !purger.Wait(t.Context()) {
		t.Error("the purge didn't finish")
	}
}

// running is the app of w, serving on an address of its own. stop is the stop signal; ended is what serve returned.
func running(t *testing.T, w *apitest.World, handler http.Handler, grace time.Duration) (addr string, stop func(), ended <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	a := &app{conn: w.DB, purger: w.Purger, people: w.People, handler: handler}
	go func() { done <- a.serve(ctx, listener, grace) }()
	return listener.Addr().String(), cancel, done
}

// wantStopping: the app takes no more connections, but hasn't ended, and its database is still open.
func wantStopping(t *testing.T, w *apitest.World, addr string, ended <-chan error) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			break
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("still takes connections")
		}
	}
	select {
	case err := <-ended:
		t.Fatalf("ended before its work did: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := w.DB.Ping(); err != nil {
		t.Errorf("the database: %v", err)
	}
}

func wantEnded(t *testing.T, w *apitest.World, ended <-chan error) {
	t.Helper()
	if err := within(t, "the end", ended); err != nil {
		t.Error(err)
	}
	if w.DB.Ping() == nil {
		t.Error("the database is still open")
	}
}

func TestARunningRequestGetsItsAnswerWhenTheAppStops(t *testing.T) {
	w := apitest.New(t)
	parent := w.Login(apitest.Admin)
	w.CreateThing(parent, map[string]any{"name": "Velo"})
	request, release := newBlocked(t)
	addr, stop, ended := running(t, w, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		request.wait()
		w.Handler.ServeHTTP(rw, r)
	}), 5*time.Second)
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/api/things", nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range parent {
		req.Header.Set(k, v)
	}
	answer := make(chan string, 1)
	go func() {
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			answer <- err.Error()
			return
		}
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		if err != nil {
			answer <- err.Error()
			return
		}
		answer <- r.Status + " " + string(body)
	}()
	within(t, "the request", request.entered)
	stop()
	wantStopping(t, w, addr, ended)
	release()
	if got := within(t, "the answer", answer); !strings.HasPrefix(got, "200 OK") || !strings.Contains(got, "Velo") {
		t.Errorf("answered %s", got)
	}
	wantEnded(t, w, ended)
}

func TestARunningPurgeIsFinishedBeforeTheDatabaseCloses(t *testing.T) {
	w := apitest.New(t)
	_, _, photo := oldInTheBin(t, w)
	removal, release := newBlocked(t)
	w.Purger.InBackground = true
	w.Purger.RemoveFile = func(id string) error {
		removal.wait()
		return files.Remove(id)
	}
	addr, stop, ended := running(t, w, w.Handler, 5*time.Second)
	w.Purger.IfDue(t.Context(), db.Time{Time: time.Now()})
	within(t, "the purge", removal.entered)
	stop()
	wantStopping(t, w, addr, ended)
	release()
	wantEnded(t, w, ended)
	path, err := files.Path(photo["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the purged file: %v, want it gone", err)
	}
}

func TestARunningPeopleRefreshIsFinishedBeforeTheDatabaseCloses(t *testing.T) {
	w := apitest.New(t)
	fetch, release := newBlocked(t)
	w.Client.Transport = func(path string, headers map[string]string) (int, []byte, error) {
		fetch.wait()
		return w.Hub.Transport(path, headers)
	}
	logged := captureLog(t)
	w.People.Log = nil // the default: a refresh that meets a closed database would say so
	w.People.InBackground = true
	addr, stop, ended := running(t, w, w.Handler, 5*time.Second)
	w.People.RefreshSoon(hub.Login{Token: fakehub.Token(apitest.Admin)})
	within(t, "the refresh", fetch.entered)
	stop()
	wantStopping(t, w, addr, ended)
	release()
	wantEnded(t, w, ended)
	if logged.Len() != 0 {
		t.Errorf("logged: %s", logged)
	}
}

func TestWhatNeverEndsDoesNotHoldTheStop(t *testing.T) {
	w := apitest.New(t)
	oldInTheBin(t, w)
	logged := captureLog(t)
	removal, _ := newBlocked(t)
	w.Purger.InBackground = true
	w.Purger.RemoveFile = func(string) error {
		removal.wait()
		return nil
	}
	w.Purger.IfDue(t.Context(), db.Time{Time: time.Now()})
	within(t, "the purge", removal.entered)
	entered, cutOff := make(chan struct{}), make(chan struct{})
	addr, stop, ended := running(t, w, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(cutOff)
	}), 100*time.Millisecond)
	go func() {
		if r, err := http.Get("http://" + addr); err == nil {
			r.Body.Close()
		}
	}()
	within(t, "the request", entered)
	stop()
	wantEnded(t, w, ended)
	within(t, "the request's end", cutOff)
	for _, want := range []string{"Requests", "purge"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("logged %q, want a line about: %s", logged, want)
		}
	}
}
