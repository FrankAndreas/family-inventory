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
	// One line per viewer and visibility; the results are for the owners [Household, Ada, Ben, Cleo], written out from
	// the rules: ALL everyone, PARENTS the parents and the owner, ONLY_ME the owner only; a parent changes all they
	// see, a child their own things. Where the viewer is makes no difference to the thing itself.
	owners := []int64{0, ada, ben, cleo}
	for _, c := range []struct {
		viewer     string
		id         int64
		role       string
		visibility string
		see        [4]bool
		change     [4]bool
	}{
		{"Ada (parent)", ada, "PARENT", "ALL", [4]bool{true, true, true, true}, [4]bool{true, true, true, true}},
		{"Ada (parent)", ada, "PARENT", "PARENTS", [4]bool{true, true, true, true}, [4]bool{true, true, true, true}},
		{"Ada (parent)", ada, "PARENT", "ONLY_ME", [4]bool{false, true, false, false}, [4]bool{false, true, false, false}},
		{"Ben (child)", ben, "CHILD", "ALL", [4]bool{true, true, true, true}, [4]bool{false, false, true, false}},
		{"Ben (child)", ben, "CHILD", "PARENTS", [4]bool{false, false, true, false}, [4]bool{false, false, true, false}},
		{"Ben (child)", ben, "CHILD", "ONLY_ME", [4]bool{false, false, true, false}, [4]bool{false, false, true, false}},
		{"Cleo (child)", cleo, "CHILD", "ALL", [4]bool{true, true, true, true}, [4]bool{false, false, false, true}},
		{"Cleo (child)", cleo, "CHILD", "PARENTS", [4]bool{false, false, false, true}, [4]bool{false, false, false, true}},
		{"Cleo (child)", cleo, "CHILD", "ONLY_ME", [4]bool{false, false, false, true}, [4]bool{false, false, false, true}},
	} {
		for _, outside := range []bool{false, true} {
			v := viewer(c.id, c.role, outside)
			for i, owner := range owners {
				th := aThing(owner, c.visibility, ada, 0, false, false)
				if got := visibility.CanSee(v, th); got != c.see[i] {
					t.Errorf("CanSee, %s, outside %v, owner %d, %s = %v; want %v", c.viewer, outside, owner, c.visibility, got, c.see[i])
				}
				if got := visibility.CanChange(v, th); got != c.change[i] {
					t.Errorf("CanChange, %s, outside %v, owner %d, %s = %v; want %v", c.viewer, outside, owner, c.visibility, got, c.change[i])
				}
				// Nobody sees or changes a thing in the bin
				gone := aThing(owner, c.visibility, ada, 0, false, true)
				if visibility.CanSee(v, gone) || visibility.CanChange(v, gone) {
					t.Errorf("%s, outside %v, owner %d, %s: a thing in the bin is seen or changed", c.viewer, outside, owner, c.visibility)
				}
			}
		}
	}
}

// The price, for every combination of: price_public (off, on) x who entered the price (nobody, the viewer, the other)
// x who added the thing (the viewer, the other); the thing is Ben's, for all to see. The results are in that order:
//
//	off: nobody/viewer, nobody/other, viewer/viewer, viewer/other, other/viewer, other/other; then the same with on.
//
// The rule: not from outside, whatever else; inside, parents; the family with the switch on; whoever entered the price;
// whoever added the thing while nobody entered a price.
func TestSeesPrice(t *testing.T) {
	for _, c := range []struct {
		name         string
		v, otherUser auth.Viewer
		want         [12]bool
	}{
		{"parent inside", viewer(ada, "PARENT", false), viewer(ben, "CHILD", false), [12]bool{
			true, true, true, true, true, true,
			true, true, true, true, true, true}},
		{"child inside", viewer(ben, "CHILD", false), viewer(cleo, "CHILD", false), [12]bool{
			true, false, true, true, false, false,
			true, true, true, true, true, true}},
		{"parent outside", viewer(ada, "PARENT", true), viewer(ben, "CHILD", false), [12]bool{
			false, false, false, false, false, false,
			false, false, false, false, false, false}},
		{"child outside", viewer(ben, "CHILD", true), viewer(cleo, "CHILD", false), [12]bool{
			false, false, false, false, false, false,
			false, false, false, false, false, false}},
	} {
		i := 0
		for _, public := range []bool{false, true} {
			for _, who := range []struct{ enteredBy, addedBy string }{
				{"nobody", "viewer"}, {"nobody", "other"}, {"viewer", "viewer"}, {"viewer", "other"}, {"other", "viewer"}, {"other", "other"},
			} {
				var entered, added int64
				if who.enteredBy == "viewer" {
					entered = c.v.ID
				} else if who.enteredBy == "other" {
					entered = c.otherUser.ID
				}
				added = c.otherUser.ID
				if who.addedBy == "viewer" {
					added = c.v.ID
				}
				th := aThing(ben, "ALL", added, entered, public, false)
				if got := visibility.SeesPrice(c.v, th); got != c.want[i] {
					t.Errorf("SeesPrice, %s, price_public %v, entered by %s, added by %s = %v; want %v", c.name, public, who.enteredBy, who.addedBy, got, c.want[i])
				}
				i++
			}
		}
	}
	// What the viewer can't see has no price for them, switch or not; nor has a thing in the bin
	hidden := aThing(cleo, "ONLY_ME", ben, ben, true, false)
	if visibility.SeesPrice(viewer(ben, "CHILD", false), hidden) || visibility.SeesPrice(viewer(ada, "PARENT", false), hidden) {
		t.Error("SeesPrice of a thing the viewer can't see = true; want false")
	}
	gone := aThing(ben, "ALL", ben, ben, true, true)
	if visibility.SeesPrice(viewer(ada, "PARENT", false), gone) || visibility.SeesPrice(viewer(ben, "CHILD", false), gone) {
		t.Error("SeesPrice of a thing in the bin = true; want false")
	}
}

func attachment(kind string, uploadedBy int64, deleted bool) q.Attachment {
	a := q.Attachment{ID: "a1", ThingID: "t1", Kind: kind, UploadedBy: uploadedBy}
	a.DeletedAt.Valid = deleted
	return a
}

// An attachment of a thing the viewer sees, for every combination of price_public (off, on) x uploaded by (the
// viewer, the other); the results are in the order: off/viewer, off/other, on/viewer, on/other.
//
// Photos, manuals and others: seen wherever the thing is seen, from outside too. Receipts and warranties: not from
// outside, whatever else; inside, parents; the family with the switch on; whoever uploaded it.
func TestSeesAttachment(t *testing.T) {
	always := [4]bool{true, true, true, true}
	never := [4]bool{}
	for _, c := range []struct {
		name         string
		v, otherUser auth.Viewer
		file         [4]bool // PHOTO, MANUAL, OTHER
		receipt      [4]bool // RECEIPT, WARRANTY
	}{
		{"parent inside", viewer(ada, "PARENT", false), viewer(ben, "CHILD", false), always, always},
		{"child inside", viewer(ben, "CHILD", false), viewer(cleo, "CHILD", false), always, [4]bool{true, false, true, true}},
		{"parent outside", viewer(ada, "PARENT", true), viewer(ben, "CHILD", false), always, never},
		{"child outside", viewer(ben, "CHILD", true), viewer(cleo, "CHILD", false), always, never},
	} {
		for _, kind := range []string{"PHOTO", "MANUAL", "OTHER", "RECEIPT", "WARRANTY"} {
			want := c.file
			if kind == "RECEIPT" || kind == "WARRANTY" {
				want = c.receipt
			}
			i := 0
			for _, public := range []bool{false, true} {
				for _, byViewer := range []bool{true, false} {
					uploader := c.otherUser.ID
					if byViewer {
						uploader = c.v.ID
					}
					th := aThing(ben, "ALL", ada, ada, public, false)
					if got := visibility.SeesAttachment(c.v, th, attachment(kind, uploader, false)); got != want[i] {
						t.Errorf("SeesAttachment, %s, %s, price_public %v, uploaded by viewer %v = %v; want %v", c.name, kind, public, byViewer, got, want[i])
					}
					if kind == "RECEIPT" || kind == "WARRANTY" {
						if got := visibility.SeesReceipt(c.v, th, attachment(kind, uploader, false)); got != want[i] {
							t.Errorf("SeesReceipt, %s, %s, price_public %v, uploaded by viewer %v = %v; want %v", c.name, kind, public, byViewer, got, want[i])
						}
					}
					i++
				}
			}
		}
	}

	parent, child := viewer(ada, "PARENT", false), viewer(ben, "CHILD", false)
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
							var want bool
							if deleted {
								// The bin holds what is deleted and would be seen if it weren't
								th.DeletedAt.Valid = false
								want = isDeleted && visibility.CanSee(viewing, th)
							} else {
								want = visibility.CanSee(viewing, th)
							}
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
