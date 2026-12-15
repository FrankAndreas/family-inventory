package visibility_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/visibility"
)

// The family: the parent Ada (1), the children Ben (2) and Cleo (3).
const (
	ada  = 1
	ben  = 2
	cleo = 3
)

func viewer(id int64, role string, outside bool) auth.Viewer {
	return auth.Viewer{User: q.User{ID: id, Role: role}, Outside: outside}
}

func nullInt(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: id != 0} }

// aThing is a thing made of the fields the rules look at. owner and enteredBy 0: nobody.
func aThing(owner int64, visibility string, createdBy, enteredBy int64, public, deleted bool) *store.Thing {
	th := &store.Thing{Thing: q.Thing{
		ID: "t1", OwnerID: nullInt(owner), Visibility: visibility, CreatedBy: createdBy,
		PriceEnteredBy: nullInt(enteredBy), PricePublic: public,
	}}
	if deleted {
		th.DeletedAt.Valid = true
	}
	return th
}

func TestCanSeeAndCanChange(t *testing.T) {
	parent, child, other := viewer(ada, "PARENT", false), viewer(ben, "CHILD", false), viewer(cleo, "CHILD", false)
	for _, c := range []struct {
		name        string
		v           auth.Viewer
		owner       int64
		visibility  string
		deleted     bool
		see, change bool
	}{
		// ALL: everyone sees it; a parent changes everything, a child only their own
		{"parent, household, ALL", parent, 0, "ALL", false, true, true},
		{"child, household, ALL", child, 0, "ALL", false, true, false},
		{"child, own, ALL", child, ben, "ALL", false, true, true},
		{"child, another child's, ALL", child, cleo, "ALL", false, true, false},
		// PARENTS: the parents and the owner
		{"parent, child's, PARENTS", parent, ben, "PARENTS", false, true, true},
		{"owner child, PARENTS", child, ben, "PARENTS", false, true, true},
		{"other child, PARENTS", other, ben, "PARENTS", false, false, false},
		{"child, household, PARENTS", child, 0, "PARENTS", false, false, false},
		// ONLY_ME: the owner only, a parent too is shut out
		{"parent, child's, ONLY_ME", parent, ben, "ONLY_ME", false, false, false},
		{"owner child, ONLY_ME", child, ben, "ONLY_ME", false, true, true},
		{"owner parent, ONLY_ME", parent, ada, "ONLY_ME", false, true, true},
		// The bin: nobody sees it through the rules for things outside it
		{"parent, deleted", parent, ben, "ALL", true, false, false},
		{"owner, deleted", child, ben, "ALL", true, false, false},
	} {
		th := aThing(c.owner, c.visibility, ada, 0, false, c.deleted)
		if got := visibility.CanSee(c.v, th); got != c.see {
			t.Errorf("CanSee, %s = %v; want %v", c.name, got, c.see)
		}
		if got := visibility.CanChange(c.v, th); got != c.change {
			t.Errorf("CanChange, %s = %v; want %v", c.name, got, c.change)
		}
	}
}

func TestSeesPrice(t *testing.T) {
	// enteredBy 0: nobody entered a price; the thing is Ben's, for everyone to see (ALL)
	for _, c := range []struct {
		name      string
		v         auth.Viewer
		public    bool
		enteredBy int64
		createdBy int64
		want      bool
	}{
		// A parent sees every price, a gift's too
		{"parent, hidden, nobody entered, someone else added", viewer(ada, "PARENT", false), false, 0, cleo, true},
		{"parent, hidden, a child entered it", viewer(ada, "PARENT", false), false, ben, ben, true},
		// A child: with the switch on, yes
		{"child, public, nobody entered, other added", viewer(ben, "CHILD", false), true, 0, cleo, true},
		{"child, public, other entered, other added", viewer(ben, "CHILD", false), true, cleo, cleo, true},
		// Without the switch: whoever entered it
		{"child, hidden, viewer entered, other added", viewer(ben, "CHILD", false), false, ben, cleo, true},
		{"child, hidden, viewer entered, viewer added", viewer(ben, "CHILD", false), false, ben, ben, true},
		// Without the switch: whoever added the thing, while nobody entered a price
		{"child, hidden, nobody entered, viewer added", viewer(ben, "CHILD", false), false, 0, ben, true},
		// ... but not once someone else entered one (a parent's price stays hidden)
		{"child, hidden, other entered, viewer added", viewer(ben, "CHILD", false), false, ada, ben, false},
		{"child, hidden, nobody entered, other added", viewer(ben, "CHILD", false), false, 0, cleo, false},
		{"child, hidden, other entered, other added", viewer(ben, "CHILD", false), false, cleo, cleo, false},
		// Never from outside, whatever the switch and whoever entered it
		{"outside parent", viewer(ada, "PARENT", true), true, ada, ada, false},
		{"outside child, public", viewer(ben, "CHILD", true), true, ben, ben, false},
		{"outside child, entered it", viewer(ben, "CHILD", true), false, ben, ben, false},
	} {
		th := aThing(ben, "ALL", c.createdBy, c.enteredBy, c.public, false)
		if got := visibility.SeesPrice(c.v, th); got != c.want {
			t.Errorf("SeesPrice, %s = %v; want %v", c.name, got, c.want)
		}
	}
	// What the viewer can't see has no price for them, switch or not
	hidden := aThing(cleo, "ONLY_ME", ben, ben, true, false)
	if visibility.SeesPrice(viewer(ben, "CHILD", false), hidden) || visibility.SeesPrice(viewer(ada, "PARENT", false), hidden) {
		t.Error("SeesPrice of a thing the viewer can't see = true; want false")
	}
	gone := aThing(ben, "ALL", ben, ben, true, true)
	if visibility.SeesPrice(viewer(ada, "PARENT", false), gone) {
		t.Error("SeesPrice of a thing in the bin = true; want false")
	}
}

func attachment(kind string, uploadedBy int64, deleted bool) q.Attachment {
	a := q.Attachment{ID: "a1", ThingID: "t1", Kind: kind, UploadedBy: uploadedBy}
	a.DeletedAt.Valid = deleted
	return a
}

func TestSeesAttachment(t *testing.T) {
	parent, child, outsideChild := viewer(ada, "PARENT", false), viewer(ben, "CHILD", false), viewer(ben, "CHILD", true)
	outsideParent := viewer(ada, "PARENT", true)
	for _, c := range []struct {
		name       string
		v          auth.Viewer
		kind       string
		public     bool
		uploadedBy int64
		want       bool
	}{
		// Whoever sees the thing sees its photos, manuals and others, from outside too
		{"parent, photo", parent, "PHOTO", false, cleo, true},
		{"child, photo", child, "PHOTO", false, cleo, true},
		{"outside child, manual", outsideChild, "MANUAL", false, cleo, true},
		{"outside parent, other", outsideParent, "OTHER", false, ada, true},
		// Receipts and warranties: parents, or the family with the switch on, or whoever uploaded them
		{"parent, receipt", parent, "RECEIPT", false, cleo, true},
		{"parent, warranty", parent, "WARRANTY", false, cleo, true},
		{"child, receipt, hidden, other uploaded", child, "RECEIPT", false, cleo, false},
		{"child, warranty, hidden, other uploaded", child, "WARRANTY", false, cleo, false},
		{"child, receipt, hidden, viewer uploaded", child, "RECEIPT", false, ben, true},
		{"child, receipt, public, other uploaded", child, "RECEIPT", true, cleo, true},
		// Never from outside, whatever the switch says and whoever uploaded
		{"outside child, receipt, public", outsideChild, "RECEIPT", true, cleo, false},
		{"outside child, receipt, viewer uploaded", outsideChild, "WARRANTY", false, ben, false},
		{"outside parent, receipt", outsideParent, "RECEIPT", false, ada, false},
	} {
		th := aThing(ben, "ALL", ada, ada, c.public, false)
		if got := visibility.SeesAttachment(c.v, th, attachment(c.kind, c.uploadedBy, false)); got != c.want {
			t.Errorf("SeesAttachment, %s = %v; want %v", c.name, got, c.want)
		}
	}

	th := aThing(ben, "ALL", ada, ada, true, false)
	if visibility.SeesAttachment(parent, th, attachment("PHOTO", ada, true)) {
		t.Error("an attachment in the bin is seen = true; want false")
	}
	elsewhere := attachment("PHOTO", ada, false)
	elsewhere.ThingID = "t2"
	if visibility.SeesAttachment(parent, th, elsewhere) {
		t.Error("an attachment of another thing is seen = true; want false")
	}
	if visibility.SeesAttachment(parent, aThing(ben, "ALL", ada, ada, true, true), attachment("PHOTO", ada, false)) {
		t.Error("an attachment of a thing in the bin is seen = true; want false")
	}
	if visibility.SeesAttachment(child, aThing(cleo, "ONLY_ME", ada, ada, true, false), attachment("PHOTO", cleo, false)) {
		t.Error("an attachment of a thing the viewer can't see is seen = true; want false")
	}
}

func TestSeesReceiptIgnoresDeletion(t *testing.T) {
	bin := aThing(ben, "ALL", ada, ada, false, true)
	if !visibility.SeesReceipt(viewer(ada, "PARENT", false), bin, attachment("RECEIPT", cleo, true)) {
		t.Error("a parent would see the receipt if it weren't in the bin: SeesReceipt = false; want true")
	}
	if visibility.SeesReceipt(viewer(ben, "CHILD", false), bin, attachment("RECEIPT", cleo, true)) {
		t.Error("a child, hidden, other uploaded: SeesReceipt = true; want false")
	}
	if visibility.SeesReceipt(viewer(ada, "PARENT", true), bin, attachment("RECEIPT", ada, true)) {
		t.Error("from outside: SeesReceipt = true; want false")
	}
}

func TestTheQuerySaysWhatCanSeeSays(t *testing.T) {
	conn, err := db.Open("sqlite:///" + filepath.Join(t.TempDir(), "inventory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.Setup(conn); err != nil {
		t.Fatal(err)
	}
	for id, role := range map[int]string{ada: "PARENT", ben: "CHILD", cleo: "CHILD"} {
		if _, err := conn.Exec(`INSERT INTO users (id, hub_id, name, name_key, role, is_active, created_at)
			VALUES (?, ?, ?, ?, ?, 1, '2026-01-01 00:00:00.000000')`, id, id+100, fmt.Sprint("user", id), fmt.Sprint("user", id), role); err != nil {
			t.Fatal(err)
		}
	}
	// Every owner, visibility and state of deletion
	for _, owner := range []int64{0, ada, ben, cleo} {
		for _, vis := range []string{"ALL", "PARENTS", "ONLY_ME"} {
			for _, deleted := range []bool{false, true} {
				var del any
				if deleted {
					del = "2026-03-01 00:00:00.000000"
				}
				id := fmt.Sprintf("owner%d-%s-%v", owner, vis, deleted)
				var o any
				if owner != 0 {
					o = owner
				}
				if _, err := conn.Exec(`INSERT INTO things (id, name, owner_id, visibility, price_public, created_by, created_at, updated_at, deleted_at)
					VALUES (?, ?, ?, ?, 0, 1, '2026-02-01 00:00:00.000000', '2026-02-01 00:00:00.000000', ?)`, id, id, o, vis, del); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	ctx := context.Background()
	for _, v := range []struct {
		name string
		id   int64
		role string
	}{{"parent", ada, "PARENT"}, {"child", ben, "CHILD"}, {"other child", cleo, "CHILD"}} {
		for _, outside := range []bool{false, true} {
			viewing := viewer(v.id, v.role, outside)
			for _, deleted := range []bool{false, true} {
				got, err := store.Visible(ctx, conn, viewing, deleted)
				if err != nil {
					t.Fatal(err)
				}
				inQuery := map[string]bool{}
				for _, th := range got {
					inQuery[th.ID] = true
				}
				for _, owner := range []int64{0, ada, ben, cleo} {
					for _, vis := range []string{"ALL", "PARENTS", "ONLY_ME"} {
						for _, isDeleted := range []bool{false, true} {
							id := fmt.Sprintf("owner%d-%s-%v", owner, vis, isDeleted)
							th, err := store.Get(ctx, conn, id)
							if err != nil || th == nil {
								t.Fatalf("Get(%s) = %v, %v", id, th, err)
							}
							// The bin holds what is deleted and would be seen if it weren't
							th.DeletedAt.Valid = false
							want := visibility.CanSee(viewing, th) && isDeleted == deleted
							if inQuery[id] != want {
								t.Errorf("%s (outside %v), bin %v: Visible holds %s = %v; CanSee says %v", v.name, outside, deleted, id, inQuery[id], want)
							}
						}
					}
				}
			}
		}
	}
}
