package api_test

// Adding and changing things, and who may change what (spec: "Who may change what"). Invented things.

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/opt"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/things"
)

type fields = map[string]any

// idOf is the person's id in the inventory (their first request makes their row).
func idOf(w *apitest.World, headers apitest.Headers) any { return me(w, headers).JSON()["id"] }

func thingPath(thing fields) string { return "/api/things/" + thing["id"].(string) }

func getThing(t *testing.T, w *apitest.World, headers apitest.Headers, thing fields) fields {
	t.Helper()
	r := w.Get(thingPath(thing), headers)
	wantStatus(t, r, http.StatusOK)
	return r.JSON()
}

func post(w *apitest.World, headers apitest.Headers, body fields) *apitest.Response {
	return w.Do(http.MethodPost, "/api/things", body, headers, apitest.CSRF)
}

func patch(w *apitest.World, headers apitest.Headers, thing, changes fields) *apitest.Response {
	return w.Do(http.MethodPatch, thingPath(thing), changes, headers, apitest.CSRF)
}

// patched is the thing as the app answers a change that it takes.
func patched(t *testing.T, w *apitest.World, headers apitest.Headers, thing, changes fields) fields {
	t.Helper()
	r := patch(w, headers, thing, changes)
	wantStatus(t, r, http.StatusOK)
	return r.JSON()
}

// wantFields compares some keys of an answer; the values wanted are compared as JSON has them.
func wantFields(t *testing.T, got, want fields) {
	t.Helper()
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var plain fields
	if err := json.Unmarshal(raw, &plain); err != nil {
		t.Fatal(err)
	}
	for key, value := range plain {
		if found, ok := got[key]; !ok || !reflect.DeepEqual(found, value) {
			t.Errorf("%s = %#v (sent: %v), want %#v", key, found, ok, value)
		}
	}
}

func TestCreateWithAllFieldsRoundTrips(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	adminID := idOf(w, a)
	sent := fields{
		"name":           "Kaffeemaschine",
		"manufacturer":   "Beispiel AG",
		"model":          "Barista 3000",
		"shop":           "Testladen",
		"location":       "Küche",
		"notes":          "Filter XY-12, https://example.com/filter",
		"owner_id":       adminID,
		"visibility":     "PARENTS",
		"purchase_date":  "2026-03-14",
		"price_cents":    49900,
		"price_public":   true,
		"warranty_until": "2028-03-14",
		"fields":         []fields{{"label": "Seriennummer", "value": "SN-0042"}, {"label": "Farbe", "value": "Rot"}},
	}
	created := w.CreateThing(a, sent)
	got := getThing(t, w, a, created)
	if !reflect.DeepEqual(got, created) {
		t.Errorf("read back: %v\ncreated: %v", got, created)
	}
	wantFields(t, got, sent)
	wantFields(t, got, fields{
		"owner_name": "Admin", "owner_removed": false, "price_entered_by": adminID, "price_hidden": false,
		"created_by": adminID, "disposed_on": nil, "cover_id": nil,
	})
	if got["created_at"] == "" || got["created_at"] == nil || got["updated_at"] == "" || got["updated_at"] == nil {
		t.Errorf("created_at %v, updated_at %v", got["created_at"], got["updated_at"])
	}
	if _, ok := got["deleted_at"]; ok {
		t.Error("deleted_at is in the answer")
	}
}

func TestHouseholdThingByDefault(t *testing.T) {
	w := apitest.New(t)
	created := w.CreateThing(w.Login(admin), fields{"name": "Staubsauger"})
	wantFields(t, created, fields{
		"owner_id": nil, "owner_name": nil, "owner_removed": false, "visibility": "ALL", "fields": []any{},
		"price_cents": nil, "price_entered_by": nil, "price_public": false,
	})
}

func TestPatchChangesOnlyWhatWasSent(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Bohrmaschine", "manufacturer": "Beispiel", "price_cents": 9900})
	body := patched(t, w, a, thing, fields{"location": "Keller"})
	wantFields(t, body, fields{"location": "Keller", "manufacturer": "Beispiel", "price_cents": 9900})
}

func TestPatchReplacesFields(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo", "fields": []fields{{"label": "Rahmennummer", "value": "RN-1"}}})
	two := fields{"fields": []fields{{"label": "Farbe", "value": "Blau"}, {"label": "Grösse", "value": "M"}}}
	wantFields(t, patched(t, w, a, thing, two), two)
	// Not sent: the list stays
	wantFields(t, patched(t, w, a, thing, fields{"notes": "Neu"}), two)
	emptied := patched(t, w, a, thing, fields{"fields": []any{}})
	wantFields(t, emptied, fields{"fields": []any{}})
	if emptied["updated_at"].(string) <= thing["updated_at"].(string) {
		t.Errorf("updated_at %v, was %v", emptied["updated_at"], thing["updated_at"])
	}
}

func TestPatchSetsAValueBackToEmpty(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo", "shop": "Velohändler", "price_cents": 50000})
	changed := patched(t, w, a, thing, fields{"shop": nil, "price_cents": nil})
	wantFields(t, changed, fields{"shop": nil, "price_cents": nil, "price_entered_by": nil})
}

func TestChildCreatesOwnThings(t *testing.T) {
	w := apitest.New(t)
	c := w.AddPerson("Kim", "")
	kimID := idOf(w, c)
	created := w.CreateThing(c, fields{
		"name": "Lego Burg", "owner_id": kimID, "visibility": "ONLY_ME", "price_cents": 8990,
	})
	wantFields(t, created, fields{"owner_id": kimID, "price_cents": 8990, "price_entered_by": kimID})
}

func TestChildCantCreateForSomeoneElse(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	wantError(t, post(w, c, fields{"name": "Fremdes", "owner_id": idOf(w, a)}), 403, "own_things_only")
}

func TestChildCantCreateAHouseholdThing(t *testing.T) {
	w := apitest.New(t)
	c := w.AddPerson("Kim", "")
	idOf(w, c)
	wantError(t, post(w, c, fields{"name": "Sofa"}), 403, "own_things_only")
}

func TestChildCantSetPricePublic(t *testing.T) {
	w := apitest.New(t)
	c := w.AddPerson("Kim", "")
	kimID := idOf(w, c)
	wantError(t, post(w, c, fields{"name": "Velo", "owner_id": kimID, "price_public": true}), 403, "parents_only")
	thing := w.CreateThing(c, fields{"name": "Velo", "owner_id": kimID, "price_cents": 30000})
	wantError(t, patch(w, c, thing, fields{"price_public": true}), 403, "parents_only")
}

// Exactly what the page's form sends for a child (thingForm.toNew): the switch as it is, off, is no change.
func TestChildAddsAThingWithThePagesPayload(t *testing.T) {
	w := apitest.New(t)
	c := w.AddPerson("Kim", "")
	kimID := idOf(w, c)
	created := post(w, c, fields{
		"name":           "Trottinett",
		"manufacturer":   nil,
		"model":          nil,
		"shop":           nil,
		"location":       "Keller",
		"notes":          nil,
		"owner_id":       kimID,
		"visibility":     "ALL",
		"purchase_date":  "2026-11-20",
		"price_cents":    12000,
		"price_public":   false,
		"warranty_until": "2028-11-20",
		"fields":         []any{},
	})
	wantStatus(t, created, http.StatusCreated)
	body := created.JSON()
	wantFields(t, body, fields{"price_cents": 12000, "price_public": false, "price_entered_by": kimID})
	// Sending the switch as it is on a change is no change either; turning it on stays the parents'
	wantStatus(t, patch(w, c, body, fields{"name": "Mein Trottinett", "price_public": false}), http.StatusOK)
}

func TestOnlyParentsChangeTheOwner(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	adminID, kimID := idOf(w, a), idOf(w, c)
	thing := w.CreateThing(c, fields{"name": "Velo", "owner_id": kimID})
	wantError(t, patch(w, c, thing, fields{"owner_id": adminID}), 403, "parents_only")
	wantError(t, patch(w, c, thing, fields{"owner_id": nil}), 403, "parents_only")
	// Sending the owner it has is no change
	wantStatus(t, patch(w, c, thing, fields{"owner_id": kimID, "name": "Mein Velo"}), http.StatusOK)
	wantFields(t, patched(t, w, a, thing, fields{"owner_id": adminID}), fields{"owner_id": adminID})
}

func TestChildChangesOwnThingAParentAdded(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	thing := w.CreateThing(a, fields{"name": "Lego Zug", "owner_id": idOf(w, c)})
	wantFields(t, patched(t, w, c, thing, fields{"visibility": "ONLY_ME"}), fields{"visibility": "ONLY_ME"})
	// Now the parents no longer see it
	wantStatus(t, w.Get(thingPath(thing), a), http.StatusNotFound)
}

func TestChildCantChangeWhatIsntTheirs(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	idOf(w, c)
	thing := w.CreateThing(a, fields{"name": "Waschmaschine", "visibility": "ALL"})
	wantError(t, patch(w, c, thing, fields{"notes": "kaputt"}), 403, "parents_only")
}

func TestChangingAHiddenThingIs404(t *testing.T) {
	w := apitest.New(t)
	a, b := w.Login(admin), w.AddPerson("Robin", "PARENT")
	thing := w.CreateThing(b, fields{"name": "Geschenk", "owner_id": idOf(w, b), "visibility": "ONLY_ME"})
	wantError(t, patch(w, a, thing, fields{"notes": "gefunden"}), 404, "thing_not_found")
}

func TestHouseholdCantBeOnlyMe(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	wantError(t, post(w, a, fields{"name": "Sofa", "visibility": "ONLY_ME"}), 400, "household_not_private")
	thing := w.CreateThing(a, fields{"name": "Sofa"})
	wantError(t, patch(w, a, thing, fields{"visibility": "ONLY_ME"}), 400, "household_not_private")
	mine := w.CreateThing(a, fields{"name": "Tagebuch", "owner_id": idOf(w, a), "visibility": "ONLY_ME"})
	wantError(t, patch(w, a, mine, fields{"owner_id": nil}), 400, "household_not_private")
}

func TestUnknownOwnerRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	wantError(t, post(w, a, fields{"name": "Sofa", "owner_id": 999}), 400, "owner_not_found")
}

func TestPriceFromOutsideRefused(t *testing.T) {
	w := apitest.New(t)
	a, outside := w.Login(admin), apitest.Outside(admin)
	thing := w.CreateThing(a, fields{"name": "TV", "price_cents": 89900})
	wantError(t, patch(w, outside, thing, fields{"price_cents": 1}), 403, "not_from_outside")
	wantError(t, patch(w, outside, thing, fields{"price_public": true}), 403, "not_from_outside")
	wantError(t, post(w, outside, fields{"name": "Radio", "price_cents": 5000}), 403, "not_from_outside")
	wantFields(t, getThing(t, w, a, thing), fields{"price_cents": 89900})
}

func TestOutsidePatchKeepsThePrice(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "TV", "price_cents": 89900})
	changed := patched(t, w, apitest.Outside(admin), thing, fields{"location": "Stube"})
	wantFields(t, changed, fields{"price_cents": nil})
	wantFields(t, getThing(t, w, a, thing), fields{"price_cents": 89900, "location": "Stube"})
}

func TestOutsidePatchNeedsTheHeader(t *testing.T) {
	w := apitest.New(t)
	thing := w.CreateThing(w.Login(admin), fields{"name": "TV"})
	refused := w.Do(http.MethodPatch, thingPath(thing), fields{"location": "Stube"}, apitest.Outside(admin))
	wantError(t, refused, 403, "csrf")
}

func TestNameIsRequired(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	wantStatus(t, post(w, a, fields{"name": "  "}), http.StatusUnprocessableEntity)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	wantStatus(t, patch(w, a, thing, fields{"name": nil}), http.StatusUnprocessableEntity)
}

// Issue #3: the switch as stored was dropped as a no-op even from outside, so 200 or 403 told whether it was on.
func TestOutsideAChildLearnsNothingFromThePriceSwitch(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	kimID := idOf(w, c)
	off := w.CreateThing(a, fields{"name": "Velo", "owner_id": kimID})
	on := w.CreateThing(a, fields{"name": "Helm", "owner_id": kimID, "price_public": true})
	for _, thing := range []fields{off, on} {
		for _, value := range []bool{true, false} {
			refused := patch(w, apitest.Outside("Kim"), thing, fields{"price_public": value})
			wantError(t, refused, 403, "not_from_outside")
		}
	}
}

// --- Not in the Python tests -----------------------------------------------------------------------------------------

func TestPatchRefusesNullForWhatCantBeEmpty(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{
		"name": "Velo", "visibility": "PARENTS", "price_public": true,
		"fields": []fields{{"label": "Farbe", "value": "Blau"}},
	})
	for _, key := range []string{"name", "visibility", "price_public", "fields"} {
		wantStatus(t, patch(w, a, thing, fields{key: nil, "notes": "Neu"}), http.StatusUnprocessableEntity)
		if got := getThing(t, w, a, thing); !reflect.DeepEqual(got, thing) {
			t.Errorf("%s null changed the thing: %v\nwas %v", key, got, thing)
		}
	}
}

func TestUpdatedAtMovesWithEveryChange(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	moment := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	w.SetNow(moment)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	stored := func() time.Time {
		t.Helper()
		var at db.Time
		if err := w.DB.QueryRow("SELECT updated_at FROM things WHERE id = ?", thing["id"]).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at.Time
	}
	if got := stored(); !got.Equal(moment) {
		t.Fatalf("added: updated_at %v, want %v", got, moment)
	}
	for _, step := range []struct {
		what   string
		moves  bool
		action func() *apitest.Response
	}{
		{"a text", true, func() *apitest.Response { return patch(w, a, thing, fields{"notes": "Neu"}) }},
		{"only the custom fields", true, func() *apitest.Response {
			return patch(w, a, thing, fields{"fields": []fields{{"label": "Farbe", "value": "Blau"}}})
		}},
		{"reading the thing", false, func() *apitest.Response { return w.Get(thingPath(thing), a) }},
		{"reading the list", false, func() *apitest.Response { return w.Get("/api/things", a) }},
		{"reading the start page", false, func() *apitest.Response { return w.Get("/api/home", a) }},
		{"disposing", true, func() *apitest.Response { return dispose(w, a, thing, fields{"disposed_on": "2026-10-30"}) }},
		{"deleting", true, func() *apitest.Response { return deleteThing(w, a, thing) }},
	} {
		before := stored()
		moment = moment.Add(time.Minute)
		w.SetNow(moment)
		if r := step.action(); r.Status >= 300 {
			t.Fatalf("%s: %d %s", step.what, r.Status, r.Body)
		}
		want := before
		if step.moves {
			want = moment
		}
		if got := stored(); !got.Equal(want) {
			t.Errorf("%s: updated_at %v, want %v", step.what, got, want)
		}
	}
}

func dispose(w *apitest.World, headers apitest.Headers, thing, body fields) *apitest.Response {
	return w.Do(http.MethodPost, thingPath(thing)+"/dispose", body, headers, apitest.CSRF)
}

func deleteThing(w *apitest.World, headers apitest.Headers, thing fields) *apitest.Response {
	return w.Do(http.MethodDelete, thingPath(thing), nil, headers, apitest.CSRF)
}

func TestUnknownKeysAreRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing := w.CreateThing(a, fields{"name": "Velo"})
	wantStatus(t, post(w, a, fields{"nmae": "x"}), http.StatusUnprocessableEntity)
	wantStatus(t, post(w, a, fields{"name": "Velo", "nmae": "x"}), http.StatusUnprocessableEntity)
	wantStatus(t, patch(w, a, thing, fields{"nmae": "x"}), http.StatusUnprocessableEntity)
	wantStatus(t, dispose(w, a, thing, fields{"nmae": "x"}), http.StatusUnprocessableEntity)
	wantStatus(t, dispose(w, a, thing, fields{"disposed_on": "2026-10-30", "nmae": "x"}), http.StatusUnprocessableEntity)
	if got := getThing(t, w, a, thing); !reflect.DeepEqual(got, thing) {
		t.Errorf("changed: %v\nwas %v", got, thing)
	}
	// Inside a custom field it is ignored
	changed := patched(t, w, a, thing, fields{"fields": []fields{{"label": "Farbe", "value": "Blau", "nmae": "x"}}})
	wantFields(t, changed, fields{"fields": []fields{{"label": "Farbe", "value": "Blau"}}})
}

// Where two things are wrong, the order of Python's checks says which error is answered.
func TestTheOrderOfTheChecksIsPythons(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	adminID, kimID := idOf(w, a), idOf(w, c)
	outside, outsideKim := apitest.Outside(admin), apitest.Outside("Kim")

	// A new thing: whose, the price, the owner, the visibility, the cover
	wantError(t, post(w, outsideKim, fields{"name": "X", "price_cents": 1}), 403, "own_things_only")
	wantError(t, post(w, outsideKim, fields{"name": "X", "owner_id": kimID, "price_public": true}), 403, "not_from_outside")
	wantError(t, post(w, outside, fields{"name": "X", "price_cents": 1, "owner_id": 999}), 403, "not_from_outside")
	wantError(t, post(w, a, fields{"name": "X", "owner_id": 999, "visibility": "ONLY_ME", "cover_id": "x"}), 400, "owner_not_found")
	wantError(t, post(w, a, fields{"name": "X", "visibility": "ONLY_ME", "cover_id": "x"}), 400, "household_not_private")

	// A change: whose, the price, the owner, the visibility, the cover
	household := w.CreateThing(a, fields{"name": "Sofa"})
	gift := w.CreateThing(a, fields{"name": "Velo", "owner_id": kimID, "price_cents": 30000})
	wantError(t, patch(w, outsideKim, household, fields{"price_cents": 1}), 403, "parents_only")
	wantError(t, patch(w, outsideKim, gift, fields{"price_cents": 1, "owner_id": adminID}), 403, "not_from_outside")
	wantError(t, patch(w, outside, gift, fields{"price_cents": 1, "owner_id": 999}), 403, "not_from_outside")
	// An unknown owner is the parents' business as well
	wantError(t, patch(w, c, gift, fields{"owner_id": 999, "cover_id": "x"}), 403, "parents_only")
	wantError(t, patch(w, a, household, fields{"owner_id": 999, "visibility": "ONLY_ME"}), 400, "owner_not_found")
	wantError(t, patch(w, a, household, fields{"visibility": "ONLY_ME", "cover_id": "x"}), 400, "household_not_private")
	wantError(t, patch(w, a, household, fields{"cover_id": "x"}), 400, "cover_not_a_photo")
}

// A child's form sends the switch as it is; the rest of the change goes through, on a gift with the switch on too.
func TestAChildSendingTheSwitchAsItIsChangesNothingOfThePrice(t *testing.T) {
	w := apitest.New(t)
	a, c := w.Login(admin), w.AddPerson("Kim", "")
	gift := w.CreateThing(a, fields{"name": "Helm", "owner_id": idOf(w, c), "price_cents": 4900, "price_public": true})
	patched(t, w, c, gift, fields{"notes": "im Keller", "price_public": true})
	wantFields(t, getThing(t, w, a, gift), fields{
		"notes": "im Keller", "price_cents": 4900, "price_public": true, "price_entered_by": idOf(w, a),
	})
	wantError(t, patch(w, c, gift, fields{"price_public": false}), 403, "parents_only")
}

// insertFile stores a file's row for the thing. Uploading comes with Task 8.
func insertFile(t *testing.T, w *apitest.World, thing fields, id, kind string, thumbnail bool, deletedAt any) {
	t.Helper()
	if _, err := w.DB.Exec(`INSERT INTO attachments
			(id, thing_id, kind, filename, content_type, size, has_thumbnail, uploaded_by, created_at, deleted_at)
		VALUES (?, ?, ?, 'foto.jpg', 'image/jpeg', 5, ?, 1, '2026-10-30 12:00:00.000000', ?)`,
		id, thing["id"], kind, thumbnail, deletedAt); err != nil {
		t.Fatal(err)
	}
}

func TestTheCoverIsAPhotoOfTheThing(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	thing, other := w.CreateThing(a, fields{"name": "Velo"}), w.CreateThing(a, fields{"name": "Helm"})
	insertFile(t, w, thing, "photo", "PHOTO", true, nil)
	insertFile(t, w, thing, "no-thumbnail", "PHOTO", false, nil)
	insertFile(t, w, thing, "manual", "MANUAL", true, nil)
	insertFile(t, w, thing, "binned", "PHOTO", true, "2026-10-30 13:00:00.000000")
	insertFile(t, w, other, "others", "PHOTO", true, nil)
	for _, wrong := range []string{"no-thumbnail", "manual", "binned", "others", "no-such-file", ""} {
		wantError(t, patch(w, a, thing, fields{"cover_id": wrong}), 400, "cover_not_a_photo")
	}
	wantError(t, post(w, a, fields{"name": "Neu", "cover_id": "photo"}), 400, "cover_not_a_photo")
	wantFields(t, patched(t, w, a, thing, fields{"cover_id": "photo"}), fields{"cover_id": "photo"})
	wantFields(t, patched(t, w, a, thing, fields{"cover_id": nil}), fields{"cover_id": nil})
}

func TestDisposeAndDeleteFollowTheRuleOfChanging(t *testing.T) {
	w := apitest.New(t)
	a, c, b := w.Login(admin), w.AddPerson("Kim", ""), w.AddPerson("Robin", "PARENT")
	kimID := idOf(w, c)
	day := fields{"disposed_on": "2026-10-30"}

	household := w.CreateThing(a, fields{"name": "Sofa"})
	wantError(t, dispose(w, c, household, day), 403, "parents_only")
	wantError(t, deleteThing(w, c, household), 403, "parents_only")
	hidden := w.CreateThing(b, fields{"name": "Geschenk", "owner_id": idOf(w, b), "visibility": "ONLY_ME"})
	wantError(t, dispose(w, a, hidden, day), 404, "thing_not_found")
	wantError(t, deleteThing(w, a, hidden), 404, "thing_not_found")

	own := w.CreateThing(c, fields{"name": "Velo", "owner_id": kimID})
	disposed := dispose(w, c, own, fields{"disposed_on": "2026-10-30", "remove_manuals_and_photos": true})
	wantStatus(t, disposed, http.StatusOK)
	wantFields(t, disposed.JSON(), day)
	wantFields(t, patched(t, w, c, own, fields{"disposed_on": nil}), fields{"disposed_on": nil})

	gone := deleteThing(w, c, own)
	wantStatus(t, gone, http.StatusNoContent)
	if len(gone.Body) != 0 {
		t.Errorf("204 with a body: %s", gone.Body)
	}
	wantError(t, w.Get(thingPath(own), c), 404, "thing_not_found")
	wantError(t, deleteThing(w, c, own), 404, "thing_not_found")
}

// Only the import from the budget gives a thing its booking; no route of the things does.
func TestInsertKeepsWhereTheThingWasBought(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	booking, item, asset := "b1", "i1", "a1"
	var thing *store.Thing
	err := store.InTx(context.Background(), w.DB, func(tx *sql.Tx) error {
		id, err := things.Insert(context.Background(), tx, auth.Viewer{User: q.User{ID: 1, Role: "PARENT"}},
			things.Changes{Name: opt.Of[string]{Set: true, Value: "TV"}},
			things.BudgetLink{TransactionID: &booking, ItemID: &item, AssetID: &asset}, db.Time{Time: w.Now()})
		if err != nil {
			return err
		}
		thing, err = store.Get(context.Background(), tx, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if thing.BudgetTransactionID.String != booking || thing.BudgetItemID.String != item || thing.BudgetAssetID.String != asset {
		t.Errorf("bought with %+v %+v %+v", thing.BudgetTransactionID, thing.BudgetItemID, thing.BudgetAssetID)
	}
	wantFields(t, getThing(t, w, a, fields{"id": thing.ID}), fields{"budget_linked": true})
	wantFields(t, w.CreateThing(a, fields{"name": "Radio"}), fields{"budget_linked": false})
}
