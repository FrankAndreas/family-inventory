package db_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/db"
)

// SQLAlchemy's Date column stores "YYYY-MM-DD" text; the driver may hand a DATE column back as a time.Time.
func TestDateIsStoredAndSentAsPythonDoes(t *testing.T) {
	conn := migrated(t)
	exec(t, conn, "CREATE TABLE trial (id INTEGER PRIMARY KEY, day DATE)")
	day := db.Date{Time: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)}
	exec(t, conn, "INSERT INTO trial (id, day) VALUES (1, ?)", day)
	exec(t, conn, "INSERT INTO trial (id, day) VALUES (2, NULL)")

	var raw string
	if err := conn.QueryRow("SELECT CAST(day AS TEXT) FROM trial WHERE id = 1").Scan(&raw); err != nil || raw != "2026-10-30" {
		t.Fatalf("stored %q, %v; want 2026-10-30", raw, err)
	}

	var back db.NullDate
	if err := conn.QueryRow("SELECT day FROM trial WHERE id = 1").Scan(&back); err != nil || !back.Valid {
		t.Fatalf("read %+v, %v", back, err)
	}
	if !back.V.Equal(day.Time) {
		t.Errorf("read %v, want %v", back.V, day)
	}
	sent, err := json.Marshal(back.V)
	if err != nil || string(sent) != `"2026-10-30"` {
		t.Errorf("JSON %s, %v; want \"2026-10-30\"", sent, err)
	}

	var none db.NullDate
	if err := conn.QueryRow("SELECT day FROM trial WHERE id = 2").Scan(&none); err != nil || none.Valid {
		t.Fatalf("NULL read as %+v, %v", none, err)
	}
}

func TestDateReadsAndRefusesText(t *testing.T) {
	var d db.Date
	if err := d.Scan("2026-02-28"); err != nil || d.Format("2006-01-02") != "2026-02-28" {
		t.Errorf("Scan = %v, %v", d, err)
	}
	if err := d.Scan([]byte("2026-03-01")); err != nil || d.Format("2006-01-02") != "2026-03-01" {
		t.Errorf("Scan bytes = %v, %v", d, err)
	}
	if err := d.Scan(time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)); err != nil || d.Format("2006-01-02") != "2026-03-02" {
		t.Errorf("Scan time = %v, %v", d, err)
	}
	for _, bad := range []any{"30.10.2026", "2026-02-30", 5} {
		if err := d.Scan(bad); err == nil {
			t.Errorf("Scan(%v) was accepted", bad)
		}
	}
}

func TestDateTakesOnlyADayFromJSON(t *testing.T) {
	var d db.Date
	if err := json.Unmarshal([]byte(`"2026-10-30"`), &d); err != nil || d.Format("2006-01-02") != "2026-10-30" {
		t.Errorf("read %v, %v; want 2026-10-30", d, err)
	}
	for _, bad := range []string{
		`"30.10.2026"`, `"2026-02-30"`, `"2026-1-5"`, `"2026-10-30T00:00:00"`, `" 2026-10-30"`, `""`, `20261030`, `null`,
	} {
		got := d
		// Called directly: encoding/json would not say what happens with null
		err := got.UnmarshalJSON([]byte(bad))
		if err == nil {
			t.Errorf("%s was taken as %v", bad, got)
		} else if strings.Contains(err.Error(), "2026") {
			t.Errorf("%s: the error repeats what was sent: %v", bad, err)
		}
	}
}
