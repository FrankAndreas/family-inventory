package db_test

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/db"
)

// A database with a person in it.
func withData(t *testing.T) string {
	t.Helper()
	u := url(t.TempDir())
	conn, err := db.Open(u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.Setup(conn); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO users (hub_id, name, name_key, role, is_active, created_at)
		VALUES (7, 'Lena', 'lena', 'PARENT', 1, '2026-12-14 10:00:00.000000')`); err != nil {
		t.Fatal(err)
	}
	return u
}

func countsOf(t *testing.T, path string) (users int, version string) {
	t.Helper()
	conn, err := sql.Open("sqlite3", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.QueryRow("SELECT count(*) FROM users WHERE name = 'Lena'").Scan(&users); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow("SELECT version_num FROM alembic_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return users, version
}

func TestBackupToAFileHasTheSameRows(t *testing.T) {
	u := withData(t)
	out := filepath.Join(t.TempDir(), "backup.db")
	if err := db.Backup(u, out, nil); err != nil {
		t.Fatal(err)
	}
	if users, version := countsOf(t, out); users != 1 || version != db.Head {
		t.Errorf("backup has %d users, version %q", users, version)
	}
}

func TestBackupToStdoutIsAWholeSQLiteFile(t *testing.T) {
	u := withData(t)
	var buf bytes.Buffer
	if err := db.Backup(u, "-", &buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("SQLite format 3\x00")) {
		t.Fatalf("not an SQLite file: %q", buf.Bytes()[:min(16, buf.Len())])
	}
	path := filepath.Join(t.TempDir(), "from-stdout.db")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if users, _ := countsOf(t, path); users != 1 {
		t.Errorf("backup has %d users", users)
	}
}

func TestBackupOfAMissingDatabaseFailsAndCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	u := "sqlite:///" + filepath.Join(dir, "none.db")
	var buf bytes.Buffer
	if err := db.Backup(u, "-", &buf); err == nil {
		t.Error("no error")
	}
	if _, err := os.Stat(filepath.Join(dir, "none.db")); !os.IsNotExist(err) {
		t.Errorf("the database was created: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("%d bytes written", buf.Len())
	}
}
