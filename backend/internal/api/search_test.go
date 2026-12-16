package api_test

// Search, the list and the start page.

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
)

// fixedNow is what the tests' today (2026-10-30) is fixed with.
var fixedNow = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// inDays is the day so many days after the tests' today, as the API has it.
func inDays(days int) string { return fixedNow.AddDate(0, 0, days).Format(time.DateOnly) }

// wantNames compares the names of the list that the query answers, in their order.
func wantNames(t *testing.T, w *apitest.World, headers apitest.Headers, query string, want ...string) {
	t.Helper()
	r := w.Get("/api/things"+query, headers)
	wantStatus(t, r, http.StatusOK)
	if got := namesIn(r.List()); !slices.Equal(got, want) {
		t.Errorf("%q: %v, want %v", query, got, want)
	}
}

func namesIn(things []fields) []string {
	var found []string
	for _, thing := range things {
		found = append(found, thing["name"].(string))
	}
	return found
}

func search(words string) string { return "?q=" + url.QueryEscape(words) }

type homePage struct {
	EndingSoon []fields `json:"ending_soon"`
	Recent     []fields `json:"recent"`
}

func home(t *testing.T, w *apitest.World, headers apitest.Headers) homePage {
	t.Helper()
	r := w.Get("/api/home", headers)
	wantStatus(t, r, http.StatusOK)
	var page homePage
	r.Decode(&page)
	return page
}

func TestSearchFindsAPartOfAWord(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Kaffeemaschine"})
	w.CreateThing(a, fields{"name": "Toaster"})
	wantNames(t, w, a, search("kaffee"), "Kaffeemaschine")
}

func TestSearchIgnoresAccentsAndCase(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Kühlschrank"})
	wantNames(t, w, a, search("kuhlschrank"), "Kühlschrank")
	wantNames(t, w, a, search("KÜHLSCHRANK"), "Kühlschrank")
}

func TestSearchFindsACustomFieldValue(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Drucker", "fields": []fields{{"label": "Seriennummer", "value": "SN-0042"}}})
	w.CreateThing(a, fields{"name": "Lampe"})
	wantNames(t, w, a, search("SN-0042"), "Drucker")
}

func TestSearchNeedsEveryWord(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Kaffeemaschine", "location": "Küche"})
	w.CreateThing(a, fields{"name": "Kaffeemühle", "location": "Keller"})
	wantNames(t, w, a, search("kaffee kuche"), "Kaffeemaschine")
	wantNames(t, w, a, search("kaffee garage"))
}

func TestDisposedThingsAreHiddenUnlessAsked(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Alt", "disposed_on": "2026-01-01"})
	w.CreateThing(a, fields{"name": "Neu"})
	wantNames(t, w, a, "", "Neu")
	wantNames(t, w, a, "?disposed=false", "Neu")
	wantNames(t, w, a, "?disposed=true", "Alt")
	wantNames(t, w, a, "?disposed=all", "Alt", "Neu")
}

func TestFilterByOwnerAndHousehold(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	adminID := idOf(w, a)
	w.CreateThing(a, fields{"name": "Meins", "owner_id": adminID})
	w.CreateThing(a, fields{"name": "Gemeinsam"})
	wantNames(t, w, a, "?owner=household", "Gemeinsam")
	wantNames(t, w, a, fmt.Sprintf("?owner=%v", adminID), "Meins")
}

func TestListIsSortedByNameWithoutAccents(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	for _, name := range []string{"Zange", "Äpfelpresse", "Bohrer"} {
		w.CreateThing(a, fields{"name": name})
	}
	wantNames(t, w, a, "", "Äpfelpresse", "Bohrer", "Zange")
}

func TestWarrantyRunningFilter(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Läuft", "warranty_until": inDays(5)})
	w.CreateThing(a, fields{"name": "Vorbei", "warranty_until": inDays(-5)})
	w.CreateThing(a, fields{"name": "Ohne"})
	wantNames(t, w, a, "?warranty=running", "Läuft")
}

func TestSummaryCarriesNoPrice(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Teuer", "price_cents": 1000})
	summary := w.Get("/api/things", a).List()[0]
	want := []string{
		"cover_id", "disposed_on", "id", "manufacturer", "model", "name", "owner_id", "owner_name", "visibility",
		"warranty_until",
	}
	if got := slices.Sorted(maps.Keys(summary)); !slices.Equal(got, want) {
		t.Errorf("keys %v, want %v", got, want)
	}
}

func TestSearchAndHomeSkipHiddenThings(t *testing.T) {
	w := apitest.New(t)
	w.SetNow(fixedNow)
	a, b := w.Login(admin), w.AddPerson("Robin", "PARENT")
	w.CreateThing(b, fields{
		"name": "Geheimkiste", "owner_id": idOf(w, b), "visibility": "ONLY_ME", "warranty_until": inDays(10),
	})
	if r := w.Get("/api/things"+search("geheim"), a); string(r.Body) != "[]\n" {
		t.Errorf("search: %d %s", r.Status, r.Body)
	}
	if r := w.Get("/api/home", a); string(r.Body) != `{"ending_soon":[],"recent":[]}`+"\n" {
		t.Errorf("home: %d %s", r.Status, r.Body)
	}
}

func TestHomeListsEndingSoonAndTheLastSix(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	moment := fixedNow
	add := func(thing fields) {
		moment = moment.Add(time.Second)
		w.SetNow(moment)
		w.CreateThing(a, thing)
	}
	for i := range 8 {
		add(fields{"name": fmt.Sprintf("Ding %d", i)})
	}
	add(fields{"name": "Bald", "warranty_until": inDays(3)})
	add(fields{"name": "Weg", "disposed_on": "2026-01-01"})
	page := home(t, w, a)
	if got := namesIn(page.EndingSoon); !slices.Equal(got, []string{"Bald"}) {
		t.Errorf("ending soon: %v", got)
	}
	if got := namesIn(page.Recent); !slices.Equal(got, []string{"Bald", "Ding 7", "Ding 6", "Ding 5", "Ding 4", "Ding 3"}) {
		t.Errorf("recent: %v", got)
	}
}

func TestHomeRecentIsTheSameForThingsAddedAtOnce(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.SetNow(fixedNow)
	var made []string
	for i := range 8 {
		made = append(made, w.CreateThing(a, fields{"name": fmt.Sprintf("Gleichzeitig %d", i)})["id"].(string))
	}
	slices.Sort(made)
	slices.Reverse(made)
	var recent []string
	for _, thing := range home(t, w, a).Recent {
		recent = append(recent, thing["id"].(string))
	}
	if !slices.Equal(recent, made[:6]) {
		t.Errorf("recent %v, want %v", recent, made[:6])
	}
}

// --- More cases -------------------------------------------------------------------------------------------------------

// The day is the family's (TZ), not the server's UTC: at 23:30 UTC it is already tomorrow in Zurich.
func TestTodayIsTheDayAtHome(t *testing.T) {
	t.Setenv("TZ", "Europe/Zurich")
	w := apitest.New(t)
	a := w.Login(admin)
	w.CreateThing(a, fields{"name": "Letzter Tag", "warranty_until": "2026-10-30"})
	w.SetNow(time.Date(2026, 10, 30, 22, 30, 0, 0, time.UTC))
	wantNames(t, w, a, "?warranty=running", "Letzter Tag")
	if got := namesIn(home(t, w, a).EndingSoon); !slices.Equal(got, []string{"Letzter Tag"}) {
		t.Errorf("ending soon on the last day: %v", got)
	}
	w.SetNow(time.Date(2026, 10, 30, 23, 30, 0, 0, time.UTC))
	wantNames(t, w, a, "?warranty=running")
	if got := home(t, w, a).EndingSoon; len(got) != 0 {
		t.Errorf("ending soon the day after: %v", got)
	}
}

func TestAnUnknownFilterValueIsRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	for _, query := range []string{"?disposed=geheim", "?warranty=geheim"} {
		r := w.Get("/api/things"+query, a)
		wantStatus(t, r, http.StatusUnprocessableEntity)
		entry := r.Detail().([]any)[0].(map[string]any)
		if entry["msg"] == "" {
			t.Errorf("%s: no message: %s", query, r.Body)
		}
	}
}
