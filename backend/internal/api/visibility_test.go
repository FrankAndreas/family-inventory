package api_test

// Who sees which thing, and its price (spec: "Who sees what"). Invented people and things only.

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/visibility"
)

var viewers = []string{"parent_a", "parent_b", "child_c", "child_d", "outside_a"}

// seenBy: thing -> the viewers who see it (everyone else gets 404).
var seenBy = map[string][]string{
	"household_all":     {"parent_a", "parent_b", "child_c", "child_d", "outside_a"},
	"household_parents": {"parent_a", "parent_b", "outside_a"},
	"a_only_me":         {"parent_a", "outside_a"},
	"c_all":             {"parent_a", "parent_b", "child_c", "child_d", "outside_a"},
	"c_parents":         {"parent_a", "parent_b", "child_c", "outside_a"},
	"c_only_me":         {"child_c"},
}

// family is the viewers' headers and the things of seenBy.
func family(w *apitest.World) (map[string]apitest.Headers, map[string]fields) {
	a := w.Login(admin)
	b, c, d := w.AddPerson("Robin", "PARENT"), w.AddPerson("Kim", ""), w.AddPerson("Noa", "")
	aID, cID := idOf(w, a), idOf(w, c)
	w.Login("Robin")
	w.Login("Noa")
	made := map[string]fields{
		"household_all":     w.CreateThing(a, fields{"name": "Waschmaschine", "visibility": "ALL"}),
		"household_parents": w.CreateThing(a, fields{"name": "Tresor", "visibility": "PARENTS"}),
		"a_only_me":         w.CreateThing(a, fields{"name": "Tagebuch", "owner_id": aID, "visibility": "ONLY_ME"}),
		"c_all":             w.CreateThing(c, fields{"name": "Velo", "owner_id": cID, "visibility": "ALL"}),
		"c_parents":         w.CreateThing(c, fields{"name": "Gitarre", "owner_id": cID, "visibility": "PARENTS"}),
		"c_only_me":         w.CreateThing(c, fields{"name": "Schatzkiste", "owner_id": cID, "visibility": "ONLY_ME"}),
	}
	return map[string]apitest.Headers{
		"parent_a": a, "parent_b": b, "child_c": c, "child_d": d, "outside_a": apitest.Outside(admin),
	}, made
}

func TestWhoSeesWhat(t *testing.T) {
	w := apitest.New(t)
	headers, made := family(w)
	for _, viewer := range viewers {
		for thing, seers := range seenBy {
			r := w.Get(thingPath(made[thing]), headers[viewer])
			if slices.Contains(seers, viewer) {
				if r.Status != http.StatusOK {
					t.Errorf("%s, %s: %d %s", viewer, thing, r.Status, r.Body)
				}
				continue
			}
			// Hidden things are "not found", so their existence isn't confirmed
			if r.Status != http.StatusNotFound || r.Detail() != "thing_not_found" {
				t.Errorf("%s, %s: %d %s, want 404 thing_not_found", viewer, thing, r.Status, r.Body)
			}
		}
	}
}

func TestAnUnknownThingIs404(t *testing.T) {
	w := apitest.New(t)
	wantError(t, w.Get("/api/things/no-such-thing", w.Login(admin)), 404, "thing_not_found")
}

func TestGiftPriceHiddenFromTheChild(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Lego Zug", "owner_id": idOf(w, c), "visibility": "ALL", "price_cents": 12990})
	wantFields(t, getThing(t, w, c, thing), fields{
		"price_hidden": true, "price_cents": nil, "price_entered_by": nil, "price_public": false,
	})
}

func TestPricePublicShowsThePriceToEveryoneWhoSeesTheThing(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Trampolin", "visibility": "ALL", "price_cents": 39900, "price_public": true})
	wantFields(t, getThing(t, w, c, thing), fields{"price_hidden": false, "price_cents": 39900})
}

func TestOwnPriceStaysVisibleToTheChild(t *testing.T) {
	w := apitest.New(t)
	c := w.AddPerson("Kim", "")
	thing := w.CreateThing(c, fields{"name": "Velo", "owner_id": idOf(w, c), "visibility": "ONLY_ME", "price_cents": 45000})
	wantFields(t, getThing(t, w, c, thing), fields{"price_cents": 45000})
}

func TestChildAddsThePriceOfTheirOwnThingLater(t *testing.T) {
	w := apitest.New(t)
	c := w.AddPerson("Kim", "")
	kimID := idOf(w, c)
	thing := w.CreateThing(c, fields{"name": "Skateboard", "owner_id": kimID, "visibility": "ALL"})
	wantFields(t, thing, fields{"price_hidden": false})
	added := patched(t, w, c, thing, fields{"price_cents": 7900})
	wantFields(t, added, fields{"price_cents": 7900, "price_entered_by": kimID})
	// Clearing the price doesn't lock the child out: they can enter it again
	wantFields(t, patched(t, w, c, thing, fields{"price_cents": nil}), fields{"price_hidden": false})
	patched(t, w, c, thing, fields{"price_cents": 8500})
	wantFields(t, getThing(t, w, c, thing), fields{"price_cents": 8500})
}

// A parent's thing for the child: its price is the parents', also while it has none.
func TestChildCantPriceAGiftWithoutOne(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Puppenhaus", "owner_id": idOf(w, c), "visibility": "ALL"})
	wantFields(t, getThing(t, w, c, thing), fields{"price_hidden": true})
	wantError(t, patch(w, c, thing, fields{"price_cents": 1}), 403, "parents_only")
}

func TestAParentsPriceOnTheChildsThingIsHiddenFromTheChild(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(c, fields{"name": "Gitarre", "owner_id": idOf(w, c), "visibility": "ALL"})
	patched(t, w, a, thing, fields{"price_cents": 29900})
	wantFields(t, getThing(t, w, c, thing), fields{"price_hidden": true, "price_cents": nil})
}

func TestOutsideNeverGetsThePrice(t *testing.T) {
	w := apitest.New(t)
	thing := w.CreateThing(w.Login(admin), fields{
		"name": "TV", "visibility": "ALL", "price_cents": 89900, "price_public": true,
	})
	wantFields(t, getThing(t, w, apitest.Outside(admin), thing), fields{
		"price_cents": nil, "price_hidden": true, "price_entered_by": nil,
	})
}

func TestChildPatchKeepsTheHiddenPrice(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Lego Zug", "owner_id": idOf(w, c), "visibility": "ALL", "price_cents": 12990})
	changed := patched(t, w, c, thing, fields{"notes": "Anleitung im Schrank"})
	wantFields(t, changed, fields{"notes": "Anleitung im Schrank", "price_cents": nil})
	wantFields(t, getThing(t, w, a, thing), fields{
		"price_cents": 12990, "price_entered_by": idOf(w, a), "notes": "Anleitung im Schrank",
	})
}

func TestChildCantOverwriteTheHiddenPrice(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Lego Zug", "owner_id": idOf(w, c), "visibility": "ALL", "price_cents": 12990})
	wantError(t, patch(w, c, thing, fields{"price_cents": 1}), 403, "parents_only")
	wantFields(t, getThing(t, w, a, thing), fields{"price_cents": 12990})
}

func TestRemovedOwnerOnlyMeBecomesParents(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(c, fields{"name": "Schatzkiste", "owner_id": idOf(w, c), "visibility": "ONLY_ME"})
	wantStatus(t, w.Get(thingPath(thing), a), http.StatusNotFound)
	w.RemoveFromHub("Kim")
	wantFields(t, getThing(t, w, a, thing), fields{"visibility": "PARENTS", "owner_removed": true, "owner_name": "Kim"})
}

// store.Visible (SQL, for lists and search) and visibility.CanSee (one thing) must agree, also for the bin.
func TestTheQuerySaysWhatCanSeeSays(t *testing.T) {
	w := apitest.New(t)
	ctx := context.Background()
	_, made := family(w)
	deleted := []string{"c_only_me", "household_all"}
	for _, key := range deleted {
		if _, err := w.DB.Exec("UPDATE things SET deleted_at = updated_at WHERE id = ?", made[key]["id"]); err != nil {
			t.Fatal(err)
		}
	}
	users, err := q.New(w.DB).AllUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keyOf := map[string]string{}
	for key, thing := range made {
		keyOf[thing["id"].(string)] = key
	}
	listed := func(v auth.Viewer, bin bool) []string {
		found, err := store.Visible(ctx, w.DB, v, bin)
		if err != nil {
			t.Fatal(err)
		}
		keys := []string{}
		for _, thing := range found {
			keys = append(keys, keyOf[thing.ID])
		}
		slices.Sort(keys)
		return keys
	}
	people := map[string]string{"parent_a": admin, "parent_b": "Robin", "child_c": "Kim", "child_d": "Noa", "outside_a": admin}
	for _, key := range viewers {
		i := slices.IndexFunc(users, func(u q.User) bool { return u.Name == people[key] })
		v := auth.Viewer{User: users[i], Outside: key == "outside_a"}
		wantListed, wantBinned, canSee := []string{}, []string{}, []string{}
		for _, thing := range slices.Sorted(maps.Keys(seenBy)) {
			if slices.Contains(seenBy[thing], key) {
				if slices.Contains(deleted, thing) {
					wantBinned = append(wantBinned, thing)
				} else {
					wantListed = append(wantListed, thing)
				}
			}
			stored, err := store.Get(ctx, w.DB, made[thing]["id"].(string))
			if err != nil {
				t.Fatal(err)
			}
			if visibility.CanSee(v, stored) {
				canSee = append(canSee, thing)
			}
		}
		if got := listed(v, false); !slices.Equal(got, wantListed) || !slices.Equal(got, canSee) {
			t.Errorf("%s: listed %v, want %v; CanSee says %v", key, got, wantListed, canSee)
		}
		if got := listed(v, true); !slices.Equal(got, wantBinned) {
			t.Errorf("%s: in the bin %v, want %v", key, got, wantBinned)
		}
	}
}

func TestBackInTheHubTheThingStaysParents(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	kimID := idOf(w, c)
	thing := w.CreateThing(c, fields{"name": "Schatzkiste", "owner_id": kimID, "visibility": "ONLY_ME"})
	w.RemoveFromHub("Kim")
	wantStatus(t, w.Get(thingPath(thing), a), http.StatusOK)
	w.Hub.GiveAccess("Kim")
	if got := idOf(w, c); got != kimID {
		t.Errorf("Kim's id is %v, was %v", got, kimID)
	}
	wantFields(t, getThing(t, w, c, thing), fields{"visibility": "PARENTS", "owner_removed": false})
}

func TestARemovedPersonGetsNothingNew(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	kimID := idOf(w, c)
	w.RemoveFromHub("Kim")
	w.Login(admin) // the next request sees the hub without Kim
	wantError(t, post(w, a, fields{"name": "Puzzle", "owner_id": kimID}), 400, "owner_not_found")
}

func TestARemovedOwnersThingCantBeHiddenAgain(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Puzzle", "owner_id": idOf(w, c), "visibility": "ALL"})
	w.RemoveFromHub("Kim")
	wantError(t, patch(w, a, thing, fields{"visibility": "ONLY_ME"}), 400, "owner_removed")
	wantFields(t, getThing(t, w, a, thing), fields{"visibility": "ALL"})
	// Other changes to the removed person's thing go on
	wantFields(t, patched(t, w, a, thing, fields{"visibility": "PARENTS"}), fields{"visibility": "PARENTS"})
}
