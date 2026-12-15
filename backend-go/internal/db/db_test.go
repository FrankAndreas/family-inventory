package db_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
)

func url(dir string) string { return "sqlite:///" + filepath.Join(dir, "data", "inventory.db") }

// opened is an empty database in a folder that does not exist yet.
func opened(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := db.Open(url(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// migrated is a database after db.Setup (the Go counterpart of the Python tests' _migrated).
func migrated(t *testing.T) *sql.DB {
	t.Helper()
	conn := opened(t)
	if err := db.Setup(conn); err != nil {
		t.Fatal(err)
	}
	return conn
}

func exec(t *testing.T, conn *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func count(t *testing.T, conn *sql.DB, table string) (n int) {
	t.Helper()
	if err := conn.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// normalised is the schema in the format of schema_0002.sql: "type|name|tbl_name|sql" per row of
// sqlite_master (no sqlite_% internals), sorted by type and name, whitespace collapsed, then the alembic version.
func normalised(t *testing.T, conn *sql.DB) string {
	t.Helper()
	rows, err := conn.Query(`SELECT type, name, tbl_name, sql FROM sqlite_master
		WHERE name NOT LIKE 'sqlite\_%' ESCAPE '\' AND sql IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct{ typ, name, line string }
	var all []row
	for rows.Next() {
		var typ, name, tbl, stmt string
		if err := rows.Scan(&typ, &name, &tbl, &stmt); err != nil {
			t.Fatal(err)
		}
		all = append(all, row{typ, name, fmt.Sprintf("%s|%s|%s|%s", typ, name, tbl, strings.Join(strings.Fields(stmt), " "))})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].typ != all[j].typ {
			return all[i].typ < all[j].typ
		}
		return all[i].name < all[j].name
	})
	var out strings.Builder
	for _, r := range all {
		out.WriteString(r.line + "\n")
	}
	var version string
	if err := conn.QueryRow("SELECT version_num FROM alembic_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return out.String() + "alembic_version|" + version + "\n"
}

func TestSetupCreatesTheAlembicSchema(t *testing.T) {
	want, err := os.ReadFile("schema_0002.sql")
	if err != nil {
		t.Fatal(err)
	}
	if got := normalised(t, migrated(t)); got != string(want) {
		t.Errorf("schema differs from schema_0002.sql\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestFreshDatabaseUpgradesToHead(t *testing.T) {
	conn := migrated(t)
	for _, table := range []string{"users", "alembic_version"} {
		var name string
		if err := conn.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&name); err != nil {
			t.Errorf("table %s: %v", table, err)
		}
	}
	var version string
	if err := conn.QueryRow("SELECT version_num FROM alembic_version").Scan(&version); err != nil || version != "0002" {
		t.Errorf("version = %q, %v; want 0002", version, err)
	}
	versions, err := q.New(conn).AlembicVersion(t.Context())
	if err != nil || len(versions) != 1 || versions[0] != "0002" {
		t.Errorf("q.AlembicVersion = %v, %v; want [0002]", versions, err)
	}
}

func TestOpenCreatesTheFolderAndSerialisesWrites(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.Open(url(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Ping(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "inventory.db")); err != nil {
		t.Error(err)
	}
	if n := conn.Stats().MaxOpenConnections; n != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1", n)
	}
	var fk int
	if err := conn.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys = %d, %v; want 1", fk, err)
	}
	var mode string
	if err := conn.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "delete" {
		t.Errorf("journal_mode = %q, %v; want delete (no WAL)", mode, err)
	}
}

func TestOpenRefusesOtherUrls(t *testing.T) {
	for _, u := range []string{"postgresql://x/y", "data/inventory.db", ""} {
		if conn, err := db.Open(u); err == nil {
			conn.Close()
			t.Errorf("Open(%q) succeeded", u)
		}
	}
}

func TestSetupIsIdempotent(t *testing.T) {
	conn := migrated(t)
	exec(t, conn, "INSERT INTO users (id, hub_id, name, name_key, role, is_active, created_at) VALUES (1, 1, 'Admin', 'admin', 'PARENT', 1, '2026-10-30 12:00:00.000000')")
	if err := db.Setup(conn); err != nil { // a second start must not fail
		t.Fatal(err)
	}
	if n := count(t, conn, "users"); n != 1 {
		t.Errorf("users = %d after the second Setup, want 1", n)
	}
}

func TestSetupAcceptsVersion0002(t *testing.T) {
	conn := migrated(t)
	exec(t, conn, "UPDATE alembic_version SET version_num = '0002'")
	if err := db.Setup(conn); err != nil {
		t.Fatal(err)
	}
}

func TestSetupRefusesOtherVersions(t *testing.T) {
	for _, version := range []string{"0001", "0003"} {
		t.Run(version, func(t *testing.T) {
			conn := migrated(t)
			exec(t, conn, "UPDATE alembic_version SET version_num = ?", version)
			err := db.Setup(conn)
			if err == nil || !strings.Contains(err.Error(), version) {
				t.Errorf("Setup error = %v, want one naming %s", err, version)
			}
		})
	}
}

func TestSetupRefusesAnUnversionedDatabase(t *testing.T) {
	conn := opened(t)
	exec(t, conn, "CREATE TABLE users (id INTEGER)")
	if err := db.Setup(conn); err == nil {
		t.Error("Setup accepted a database without alembic_version")
	}
}

func TestConstraintsAreNamed(t *testing.T) {
	conn := migrated(t)
	rows, err := conn.Query("SELECT name, sql FROM sqlite_master WHERE type = 'table' AND sql IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	unnamed := regexp.MustCompile(`(?:^|[^\w ]\s*|,\s*)UNIQUE\s*\(`)
	for rows.Next() {
		var name, stmt string
		if err := rows.Scan(&name, &stmt); err != nil {
			t.Fatal(err)
		}
		if unnamed.MatchString(stmt) {
			t.Errorf("%s has an unnamed unique constraint", name)
		}
	}
}

// --- constraints ---

var now = db.Time{Time: time.Date(2026, 12, 14, 10, 16, 47, 123456000, time.UTC)}

// thing adds the person Lena and her thing Kaffeemaschine; returns both ids.
func thing(t *testing.T, conn *sql.DB) (owner int64, thingID string) {
	t.Helper()
	res, err := conn.Exec("INSERT INTO users (hub_id, name, name_key, role, is_active, created_at) VALUES (2, 'Lena', 'lena', 'PARENT', 1, ?)", now)
	if err != nil {
		t.Fatal(err)
	}
	owner, _ = res.LastInsertId()
	thingID = "6f1c2d4e-8a9b-4c3d-9e8f-1a2b3c4d5e6f"
	exec(t, conn, `INSERT INTO things (id, name, owner_id, visibility, created_by, created_at, updated_at)
		VALUES (?, 'Kaffeemaschine', ?, 'ALL', ?, ?, ?)`, thingID, owner, owner, now, now)
	return owner, thingID
}

func TestDeletingAThingDeletesItsFieldsAndAttachments(t *testing.T) {
	conn := migrated(t)
	owner, thingID := thing(t, conn)
	exec(t, conn, "INSERT INTO thing_fields (thing_id, position, label, value) VALUES (?, 1, 'Seriennummer', 'SN-0042')", thingID)
	exec(t, conn, `INSERT INTO attachments (id, thing_id, kind, filename, content_type, size, uploaded_by, created_at)
		VALUES ('0b9c3c1e-6d1a-4c55-9a43-6f1f2a3b4c5d', ?, 'PHOTO', 'a.jpg', 'image/jpeg', 10, ?, ?)`, thingID, owner, now)

	exec(t, conn, "DELETE FROM things WHERE id = ?", thingID)

	for _, table := range []string{"things", "thing_fields", "attachments"} {
		if n := count(t, conn, table); n != 0 {
			t.Errorf("%s has %d rows left", table, n)
		}
	}
	if n := count(t, conn, "users"); n != 1 {
		t.Errorf("users = %d, want 1", n)
	}
}

func TestAPersonWithThingsCannotBeDeleted(t *testing.T) {
	conn := migrated(t)
	owner, _ := thing(t, conn)
	if _, err := conn.Exec("DELETE FROM users WHERE id = ?", owner); err == nil {
		t.Error("a person who owns a thing was deleted: foreign keys are off")
	}
}

func TestUserIdsAreNeverReused(t *testing.T) {
	conn := migrated(t)
	owner, thingID := thing(t, conn)
	exec(t, conn, "DELETE FROM things WHERE id = ?", thingID)
	exec(t, conn, "DELETE FROM users WHERE id = ?", owner)
	res, err := conn.Exec("INSERT INTO users (hub_id, name, name_key, role, is_active, created_at) VALUES (3, 'Jonas', 'jonas', 'CHILD', 1, ?)", now)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := res.LastInsertId(); id <= owner {
		t.Errorf("new id %d reuses %d", id, owner)
	}
}

// --- db.Time ---

func TestTimeRoundTripsPythonsFormat(t *testing.T) {
	conn := migrated(t)
	cases := []struct{ stored, written string }{
		{"2026-12-14 10:16:47.123456", "2026-12-14 10:16:47.123456"},
		// SQLAlchemy writes the fraction even when it is zero; Go must write what Python reads back
		{"2026-12-14 10:16:47", "2026-12-14 10:16:47.000000"},
	}
	for _, c := range cases {
		t.Run(c.stored, func(t *testing.T) {
			exec(t, conn, "DELETE FROM users")
			// Stored text as Python wrote it (or an older row without fraction): read it
			exec(t, conn, "INSERT INTO users (id, hub_id, name, name_key, role, is_active, created_at) VALUES (1, 1, 'A', 'a', 'PARENT', 1, ?)", c.stored)
			var got db.Time
			if err := conn.QueryRow("SELECT created_at FROM users").Scan(&got); err != nil {
				t.Fatal(err)
			}
			want, _ := time.Parse("2006-01-02 15:04:05.999999", c.stored)
			if !got.Equal(want) || got.Location() != time.UTC {
				t.Errorf("read %v, want %v UTC", got, want)
			}
			// Write it back and see the stored text
			exec(t, conn, "UPDATE users SET created_at = ?", got)
			var text string
			if err := conn.QueryRow("SELECT CAST(created_at AS TEXT) FROM users").Scan(&text); err != nil {
				t.Fatal(err)
			}
			if text != c.written {
				t.Errorf("stored %q, want %q", text, c.written)
			}
		})
	}
}

func TestTimeIsWrittenInUTCAndNullable(t *testing.T) {
	conn := migrated(t)
	zone := time.FixedZone("CET", 3600)
	local := db.Time{Time: time.Date(2026, 12, 14, 11, 16, 47, 5000, zone)} // 10:16:47.000005 UTC
	exec(t, conn, "INSERT INTO users (id, hub_id, name, name_key, role, is_active, created_at) VALUES (1, 1, 'A', 'a', 'PARENT', 1, ?)", local)
	var text string
	if err := conn.QueryRow("SELECT CAST(created_at AS TEXT) FROM users").Scan(&text); err != nil {
		t.Fatal(err)
	}
	if text != "2026-12-14 10:16:47.000005" {
		t.Errorf("stored %q", text)
	}

	_, thingID := thing(t, conn)
	var deleted db.NullTime
	if err := conn.QueryRow("SELECT deleted_at FROM things WHERE id = ?", thingID).Scan(&deleted); err != nil || deleted.Valid {
		t.Errorf("NULL read as %+v, %v", deleted, err)
	}
	deleted = db.NullTime{V: now, Valid: true}
	exec(t, conn, "UPDATE things SET deleted_at = ?", deleted)
	var back db.NullTime
	if err := conn.QueryRow("SELECT deleted_at FROM things").Scan(&back); err != nil || !back.Valid || !back.V.Equal(now.Time) {
		t.Errorf("read back %+v, %v", back, err)
	}
}
