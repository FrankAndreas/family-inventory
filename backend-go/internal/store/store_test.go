package store_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/store"
)

// migrated is a fresh database with the family: the parent Ada (1), the children Ben (2) and Cleo (3).
func migrated(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := db.Open("sqlite:///" + filepath.Join(t.TempDir(), "inventory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.Setup(conn); err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct {
		id   int
		name string
		role string
	}{{1, "Ada", "PARENT"}, {2, "Ben", "CHILD"}, {3, "Cleo", "CHILD"}} {
		exec(t, conn, `INSERT INTO users (id, hub_id, name, name_key, role, is_active, created_at)
			VALUES (?, ?, ?, ?, ?, 1, '2026-01-01 00:00:00.000000')`, u.id, u.id+100, u.name, strings.ToLower(u.name), u.role)
	}
	return conn
}

// execer is a database or a transaction.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func exec(t *testing.T, conn execer, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func thing(t *testing.T, conn execer, id string, owner any, visibility, created, deleted string) {
	t.Helper()
	var del any
	if deleted != "" {
		del = deleted
	}
	exec(t, conn, `INSERT INTO things (id, name, owner_id, visibility, price_public, created_by, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, 0, 1, ?, ?, ?)`, id, "Thing "+id, owner, visibility, created, created, del)
}

func ids(things []*store.Thing) []string {
	var out []string
	for _, th := range things {
		out = append(out, th.ID)
	}
	return out
}

func viewer(id int64, role string) auth.Viewer {
	return auth.Viewer{User: q.User{ID: id, Role: role}}
}

func TestGetIsNilWhenThereIsNone(t *testing.T) {
	conn := migrated(t)
	got, err := store.Get(context.Background(), conn, "nothing")
	if err != nil || got != nil {
		t.Fatalf("Get = %v, %v; want nil, nil", got, err)
	}
}

func TestVisibleLoadsFieldsAndAttachmentsInOrder(t *testing.T) {
	conn := migrated(t)
	thing(t, conn, "b-owned", 2, "ALL", "2026-02-01 10:00:00.000000", "")
	thing(t, conn, "a-household", nil, "ALL", "2026-02-01 10:00:00.000000", "")
	thing(t, conn, "c-older", 3, "ALL", "2026-01-15 08:00:00.000000", "")
	// Fields were entered out of order; positions decide
	for _, f := range []struct {
		thing, label string
		pos          int
	}{{"b-owned", "third", 2}, {"b-owned", "first", 0}, {"b-owned", "second", 1}, {"a-household", "only", 0}} {
		exec(t, conn, `INSERT INTO thing_fields (thing_id, position, label, value) VALUES (?, ?, ?, 'x')`, f.thing, f.pos, f.label)
	}
	// Two attachments at the same instant come in the order they were stored; an older one comes first; one in the bin
	// is there too
	for _, a := range []struct{ id, thing, created, deleted string }{
		{"zzz", "b-owned", "2026-03-01 00:00:00.000000", ""},
		{"aaa", "b-owned", "2026-03-01 00:00:00.000000", ""},
		{"old", "b-owned", "2026-02-02 00:00:00.000000", "2026-03-05 00:00:00.000000"},
	} {
		var del any
		if a.deleted != "" {
			del = a.deleted
		}
		exec(t, conn, `INSERT INTO attachments (id, thing_id, kind, filename, content_type, size, uploaded_by, created_at, deleted_at)
			VALUES (?, ?, 'PHOTO', 'f.jpg', 'image/jpeg', 1, 1, ?, ?)`, a.id, a.thing, a.created, del)
	}

	got, err := store.Visible(context.Background(), conn, viewer(1, "PARENT"), false)
	if err != nil {
		t.Fatal(err)
	}
	// created_at, then id
	if want := []string{"c-older", "a-household", "b-owned"}; !slices.Equal(ids(got), want) {
		t.Fatalf("order = %v; want %v", ids(got), want)
	}
	older, household, owned := got[0], got[1], got[2]
	if older.Owner == nil || older.Owner.Name != "Cleo" || owned.Owner == nil || owned.Owner.Name != "Ben" {
		t.Errorf("owners = %v, %v; want Cleo, Ben", older.Owner, owned.Owner)
	}
	if household.Owner != nil {
		t.Errorf("the Household's owner = %v; want nil", household.Owner)
	}
	var labels []string
	for _, f := range owned.Fields {
		labels = append(labels, f.Label)
	}
	if want := []string{"first", "second", "third"}; !slices.Equal(labels, want) {
		t.Errorf("fields = %v; want %v", labels, want)
	}
	if len(household.Fields) != 1 || len(older.Fields) != 0 {
		t.Errorf("fields of the others = %d, %d; want 1, 0", len(household.Fields), len(older.Fields))
	}
	var attached []string
	for _, a := range owned.Attachments {
		attached = append(attached, a.ID)
	}
	if want := []string{"old", "zzz", "aaa"}; !slices.Equal(attached, want) {
		t.Errorf("attachments = %v; want %v", attached, want)
	}
	if len(household.Attachments) != 0 {
		t.Errorf("the Household thing has %d attachments; want 0", len(household.Attachments))
	}

	// Get loads the same
	one, err := store.Get(context.Background(), conn, "b-owned")
	if err != nil || one == nil {
		t.Fatalf("Get = %v, %v", one, err)
	}
	if len(one.Fields) != 3 || len(one.Attachments) != 3 || one.Attachments[0].ID != "old" || one.Owner == nil {
		t.Errorf("Get = %d fields, %d attachments, owner %v", len(one.Fields), len(one.Attachments), one.Owner)
	}
}

// counting counts the queries a function asks of the database.
type counting struct {
	q.DBTX
	n int
}

func (c *counting) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c.n++
	return c.DBTX.QueryContext(ctx, query, args...)
}

func (c *counting) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	c.n++
	return c.DBTX.QueryRowContext(ctx, query, args...)
}

func TestAListCostsFourQueriesAndAnEmptyOneOne(t *testing.T) {
	conn := migrated(t)
	c := &counting{DBTX: conn}
	got, err := store.Visible(context.Background(), c, viewer(1, "PARENT"), false)
	if err != nil || len(got) != 0 || c.n != 1 {
		t.Fatalf("empty: %d things, %v, %d queries; want 0, nil, 1", len(got), err, c.n)
	}
	// Two things with fields and attachments, owned by two people: one query each for the things, fields, attachments
	// and owners
	thing(t, conn, "t1", 2, "ALL", "2026-02-01 10:00:00.000000", "")
	thing(t, conn, "t2", 3, "ALL", "2026-02-01 10:00:00.000000", "")
	for _, id := range []string{"t1", "t2"} {
		exec(t, conn, `INSERT INTO thing_fields (thing_id, position, label, value) VALUES (?, 0, 'l', 'v')`, id)
		exec(t, conn, `INSERT INTO attachments (id, thing_id, kind, filename, content_type, size, uploaded_by, created_at)
			VALUES (?, ?, 'PHOTO', 'f.jpg', 'image/jpeg', 1, 1, '2026-02-01 10:00:00.000000')`, "a-"+id, id)
	}
	c.n = 0
	got, err = store.Visible(context.Background(), c, viewer(1, "PARENT"), false)
	if err != nil || len(got) != 2 || c.n != 4 || len(got[0].Fields) != 1 || len(got[1].Attachments) != 1 {
		t.Fatalf("two things: %d things, %v, %d queries; want 2, nil, 4 (with fields and attachments)", len(got), err, c.n)
	}

	// Only the Household's things: no owners to load, so three
	house := migrated(t)
	thing(t, house, "h1", nil, "ALL", "2026-02-02 10:00:00.000000", "")
	exec(t, house, `INSERT INTO thing_fields (thing_id, position, label, value) VALUES ('h1', 0, 'l', 'v')`)
	c = &counting{DBTX: house}
	got, err = store.Visible(context.Background(), c, viewer(1, "PARENT"), false)
	if err != nil || len(got) != 1 || c.n != 3 || got[0].Owner != nil {
		t.Fatalf("Household only: %d things, %v, %d queries; want 1, nil, 3", len(got), err, c.n)
	}
}

func TestTheBinHoldsOnlyDeletedThings(t *testing.T) {
	conn := migrated(t)
	thing(t, conn, "live", nil, "ALL", "2026-02-01 10:00:00.000000", "")
	thing(t, conn, "gone", nil, "ALL", "2026-02-02 10:00:00.000000", "2026-03-01 00:00:00.000000")
	p := viewer(1, "PARENT")
	live, err := store.Visible(context.Background(), conn, p, false)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := store.Visible(context.Background(), conn, p, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids(live), []string{"live"}) || !slices.Equal(ids(bin), []string{"gone"}) {
		t.Errorf("live = %v, bin = %v", ids(live), ids(bin))
	}
}

func TestOfAttachment(t *testing.T) {
	conn := migrated(t)
	thing(t, conn, "t1", 2, "ALL", "2026-02-01 10:00:00.000000", "")
	exec(t, conn, `INSERT INTO attachments (id, thing_id, kind, filename, content_type, size, uploaded_by, created_at)
		VALUES ('a1', 't1', 'RECEIPT', 'r.pdf', 'application/pdf', 1, 1, '2026-02-01 10:00:00.000000')`)
	a, th, err := store.OfAttachment(context.Background(), conn, "a1")
	if err != nil || a == nil || th == nil || a.ID != "a1" || th.ID != "t1" || th.Owner == nil || len(th.Attachments) != 1 {
		t.Fatalf("OfAttachment = %v, %v, %v", a, th, err)
	}
	a, th, err = store.OfAttachment(context.Background(), conn, "nope")
	if a != nil || th != nil || err != nil {
		t.Fatalf("OfAttachment(nope) = %v, %v, %v; want nil, nil, nil", a, th, err)
	}
}

func TestIsReceipt(t *testing.T) {
	for kind, want := range map[string]bool{"RECEIPT": true, "WARRANTY": true, "PHOTO": false, "MANUAL": false, "OTHER": false} {
		if got := store.IsReceipt(q.Attachment{Kind: kind}); got != want {
			t.Errorf("IsReceipt(%s) = %v; want %v", kind, got, want)
		}
	}
}

func named(t *testing.T, conn *sql.DB, id string) string {
	t.Helper()
	var name string
	err := conn.QueryRow(`SELECT name FROM things WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func TestInTxCommitsOnSuccess(t *testing.T) {
	conn := migrated(t)
	err := store.InTx(context.Background(), conn, func(tx *sql.Tx) error {
		thing(t, tx, "x", nil, "ALL", "2026-02-01 10:00:00.000000", "")
		return nil
	})
	if err != nil || named(t, conn, "x") == "" {
		t.Fatalf("InTx = %v, thing stored: %v; want nil, true", err, named(t, conn, "x") != "")
	}
}

func TestInTxRollsBackOnAnError(t *testing.T) {
	conn := migrated(t)
	boom := errors.New("boom")
	err := store.InTx(context.Background(), conn, func(tx *sql.Tx) error {
		thing(t, tx, "x", nil, "ALL", "2026-02-01 10:00:00.000000", "")
		return boom
	})
	if err != boom || named(t, conn, "x") != "" {
		t.Fatalf("InTx = %v, thing stored: %v; want boom, false", err, named(t, conn, "x") != "")
	}
}

func TestInTxRollsBackOnAPanicAndLetsItGoOn(t *testing.T) {
	conn := migrated(t)
	func() {
		defer func() {
			if r := recover(); r != "oops" {
				t.Errorf("recovered %v; want the panic to go on", r)
			}
		}()
		_ = store.InTx(context.Background(), conn, func(tx *sql.Tx) error {
			thing(t, tx, "x", nil, "ALL", "2026-02-01 10:00:00.000000", "")
			panic("oops")
		})
	}()
	if named(t, conn, "x") != "" {
		t.Error("the thing of the panicking transaction was stored")
	}
	// The one connection is free again (a transaction left open would block this)
	thing(t, conn, "y", nil, "ALL", "2026-02-01 10:00:00.000000", "")
}

// A client may leave between the last query and the commit: that is its going away, not a fault of the database.
func TestInTxSaysTheContextEndedWhenItEndsAtTheCommit(t *testing.T) {
	conn := migrated(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := store.InTx(ctx, conn, func(tx *sql.Tx) error {
		thing(t, tx, "x", nil, "ALL", "2026-02-01 10:00:00.000000", "")
		cancel()
		// database/sql rolls back in a goroutine of its own: the commit comes after it
		for {
			if _, err := tx.Exec("SELECT 1"); errors.Is(err, sql.ErrTxDone) {
				return nil
			}
			time.Sleep(time.Millisecond)
		}
	})
	if !errors.Is(err, context.Canceled) || named(t, conn, "x") != "" {
		t.Errorf("InTx = %v, thing stored: %v; want context canceled, false", err, named(t, conn, "x") != "")
	}
}

// A transaction ended inside fn, with nobody gone, stays the error it is.
func TestInTxKeepsErrTxDoneWhileTheContextLives(t *testing.T) {
	err := store.InTx(context.Background(), migrated(t), func(tx *sql.Tx) error { return tx.Rollback() })
	if !errors.Is(err, sql.ErrTxDone) {
		t.Errorf("InTx = %v; want %v", err, sql.ErrTxDone)
	}
}
