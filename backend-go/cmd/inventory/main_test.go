package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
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
	if _, err := start(w.DB); err != nil {
		t.Fatal(err)
	}
	if n := rows(t, w); n != 0 {
		t.Errorf("%d rows left", n)
	}
}

func TestAFailingPurgeNeverBreaksHomeOrStart(t *testing.T) {
	w := apitest.New(t)
	parent, _, photo := oldInTheBin(t, w)
	if _, err := w.DB.Exec("CREATE TRIGGER stays BEFORE DELETE ON things BEGIN SELECT RAISE(ABORT, 'boom'); END"); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(before)
	w.Purger.Log = nil // the default, as in serve

	if r := w.Get("/api/home", parent); r.Status != http.StatusOK {
		t.Errorf("home: %d %s", r.Status, r.Body)
	}
	if n := strings.Count(logged.String(), "boom"); n != 1 {
		t.Errorf("home met the failing purge %d times, want once: %s", n, &logged)
	}
	if _, err := start(w.DB); err != nil {
		t.Errorf("start: %v", err)
	}
	if n := strings.Count(logged.String(), "boom"); n != 2 {
		t.Errorf("start didn't meet the failing purge: %s", &logged)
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
