package api_test

// What a booking of the budget became, and the way back to it. Invented people and things only.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/budget"
	"github.com/frankandreas/family-inventory/backend/internal/budget/fakebudget"
)

// link says where the thing was bought: an id of the budget for the column (transaction, item, asset).
func link(t *testing.T, w *apitest.World, thing fields, column, id string) {
	t.Helper()
	if _, err := w.DB.Exec("UPDATE things SET budget_"+column+"_id = ? WHERE id = ?", id, thing["id"]); err != nil {
		t.Fatal(err)
	}
}

func budgetLinks(w *apitest.World, headers apitest.Headers, query string) *apitest.Response {
	return w.Get("/api/budget-links?"+query, headers)
}

// wantLinks: the booking became these things, in this order, and so many more the viewer doesn't see.
func wantLinks(t *testing.T, got any, hidden int, visible ...fields) {
	t.Helper()
	lines := []fields{}
	for _, thing := range visible {
		lines = append(lines, fields{"id": thing["id"], "name": thing["name"]})
	}
	wantFields(t, fields{"links": got}, fields{"links": fields{"visible": lines, "hidden": hidden}})
}

// linksOf is the answer to a query that the app takes.
func linksOf(t *testing.T, w *apitest.World, headers apitest.Headers, query string) fields {
	t.Helper()
	r := budgetLinks(w, headers, query)
	wantStatus(t, r, http.StatusOK)
	return r.JSON()
}

func TestLinksCountVisibleAndHidden(t *testing.T) {
	w := apitest.New(t)
	a, lena := w.Login(admin), w.AddPerson("Lena", "")
	washer := w.CreateThing(a, fields{"name": "Waschmaschine", "visibility": "ALL"})
	diary := w.CreateThing(lena, fields{"name": "Tagebuch", "owner_id": idOf(w, lena), "visibility": "ONLY_ME"})
	link(t, w, washer, "transaction", "t1")
	link(t, w, diary, "transaction", "t1")
	wantLinks(t, linksOf(t, w, a, "transaction=t1"), 1, washer)
}

func TestLinksAreSortedByNameWithoutCase(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	var made []fields
	for _, name := range []string{"velo", "Helm", "VELO", "anhänger"} {
		made = append(made, w.CreateThing(a, fields{"name": name}))
		link(t, w, made[len(made)-1], "transaction", "t1")
	}
	first, second := made[0], made[2] // the same name apart from case: by id
	if first["id"].(string) > second["id"].(string) {
		first, second = second, first
	}
	wantLinks(t, linksOf(t, w, a, "transaction=t1"), 0, made[3], made[1], first, second)
}

func TestAssetAndPurchaseBookingAreOne(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	bike := w.CreateThing(a, fields{"name": "Velo"})
	link(t, w, bike, "transaction", "t1")
	link(t, w, bike, "asset", "a1")
	wantLinks(t, linksOf(t, w, a, "asset=a1"), 0, bike)
	wantLinks(t, linksOf(t, w, a, "transaction=t1&asset=a1"), 0, bike)
}

func TestBinnedThingsNotCounted(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	bike := w.CreateThing(a, fields{"name": "Velo"})
	link(t, w, bike, "transaction", "t1")
	wantStatus(t, deleteThing(w, a, bike), http.StatusNoContent)
	wantLinks(t, linksOf(t, w, a, "transaction=t1"), 0)
}

func TestDisposedThingsCount(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	bike := w.CreateThing(a, fields{"name": "Velo", "disposed_on": "2026-01-01"})
	link(t, w, bike, "transaction", "t1")
	wantLinks(t, linksOf(t, w, a, "transaction=t1"), 0, bike)
}

func TestLinksRefusedOutside(t *testing.T) {
	w := apitest.New(t)
	wantError(t, budgetLinks(w, apitest.Outside(admin), "transaction=t1"), 403, "not_from_outside")
	wantError(t, budgetLinks(w, apitest.Outside(admin), ""), 403, "not_from_outside")
}

func TestLinksNeedABooking(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	for _, query := range []string{"", "transaction=&asset="} {
		wantError(t, budgetLinks(w, a, query), 422, "booking_required")
	}
}

// listedIDs are the things of the list, sorted by id.
func listedIDs(t *testing.T, w *apitest.World, headers apitest.Headers, query string) []string {
	t.Helper()
	r := w.Get("/api/things?"+query, headers)
	wantStatus(t, r, http.StatusOK)
	ids := []string{}
	for _, thing := range r.List() {
		ids = append(ids, thing["id"].(string))
	}
	slices.Sort(ids)
	return ids
}

func wantListedIDs(t *testing.T, w *apitest.World, headers apitest.Headers, query string, things ...fields) {
	t.Helper()
	want := []string{}
	for _, thing := range things {
		want = append(want, thing["id"].(string))
	}
	slices.Sort(want)
	if got := listedIDs(t, w, headers, query); !slices.Equal(got, want) {
		t.Errorf("%q lists %v, want %v", query, got, want)
	}
}

func TestListFilteredByBooking(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	bike := w.CreateThing(a, fields{"name": "Velo"})
	pump := w.CreateThing(a, fields{"name": "Pumpe"})
	other := w.CreateThing(a, fields{"name": "Anderes"})
	link(t, w, bike, "transaction", "t1")
	link(t, w, pump, "asset", "a1")
	wantListedIDs(t, w, a, "budget_transaction=t1", bike)
	wantListedIDs(t, w, a, "budget_asset=a1", pump)
	wantListedIDs(t, w, a, "budget_transaction=t1&budget_asset=a1", bike, pump)
	wantListedIDs(t, w, a, "", bike, pump, other)
}

func TestBudgetLinkedFlag(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	bike := w.CreateThing(a, fields{"name": "Velo"})
	pump := w.CreateThing(a, fields{"name": "Pumpe"})
	link(t, w, bike, "asset", "a1")
	wantFields(t, getThing(t, w, a, bike), fields{"budget_linked": true})
	wantFields(t, getThing(t, w, a, pump), fields{"budget_linked": false})
	wantFields(t, getThing(t, w, apitest.Outside(admin), bike), fields{"budget_linked": false})
}

func TestListFilterTakesBothIdsAsOr(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	booked := w.CreateThing(a, fields{"name": "Velo"})
	invested := w.CreateThing(a, fields{"name": "Pumpe"})
	other := w.CreateThing(a, fields{"name": "Anderes"})
	link(t, w, booked, "transaction", "t1")
	link(t, w, invested, "asset", "a1")
	link(t, w, other, "transaction", "t2")
	link(t, w, other, "asset", "a2")
	wantListedIDs(t, w, a, "budget_transaction=t1&budget_asset=a1", booked, invested)
}

func TestListFilterRefusedOutside(t *testing.T) {
	w := apitest.New(t)
	for _, query := range []string{"budget_transaction=t1", "budget_asset=a1"} {
		wantError(t, w.Get("/api/things?"+query, apitest.Outside(admin)), 403, "not_from_outside")
	}
}

func TestListFilterHidesUnseenThings(t *testing.T) {
	w := apitest.New(t)
	a, lena := w.Login(admin), w.AddPerson("Lena", "")
	mine := w.CreateThing(a, fields{"name": "Velo"})
	secret := w.CreateThing(lena, fields{"name": "Tagebuch", "owner_id": idOf(w, lena), "visibility": "ONLY_ME"})
	link(t, w, mine, "transaction", "t1")
	link(t, w, secret, "transaction", "t1")
	wantListedIDs(t, w, a, "budget_transaction=t1", mine)
}

func budgetLink(w *apitest.World, headers apitest.Headers, thing fields) *apitest.Response {
	return w.Get(thingPath(thing)+"/budget-link", headers)
}

func wantBudgetLink(t *testing.T, w *apitest.World, headers apitest.Headers, thing fields, url string) {
	t.Helper()
	r := budgetLink(w, headers, thing)
	wantStatus(t, r, http.StatusOK)
	wantFields(t, r.JSON(), fields{"url": url})
}

func wantBudgetNotAsked(t *testing.T, w *apitest.World) {
	t.Helper()
	if calls := w.Budget.Calls(); len(calls) != 0 {
		t.Errorf("the budget was asked: %v", calls)
	}
}

func TestBudgetLinkNotRelativeWithoutPublicUrl(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.Budget.Transactions["t1"] = fakebudget.Entry{"id": "t1"}
	bike := w.CreateThing(a, fields{"name": "Velo"})
	link(t, w, bike, "transaction", "t1")
	t.Setenv("BUDGET_PUBLIC_URL", "")
	wantError(t, budgetLink(w, a, bike), 404, "budget_not_found")
}

func TestBudgetLinkForParentAtHome(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.Budget.Transactions["t1"] = fakebudget.Entry{"id": "t1"}
	w.Budget.Assets["a1"] = fakebudget.Entry{"id": "a1"}
	booked := w.CreateThing(a, fields{"name": "Velo"})
	invested := w.CreateThing(a, fields{"name": "Pumpe"})
	link(t, w, booked, "transaction", "t1")
	link(t, w, booked, "asset", "a1")
	link(t, w, invested, "asset", "a1")
	wantBudgetLink(t, w, a, booked, "http://budget.local.test/?booking=t1")
	wantBudgetLink(t, w, a, invested, "http://budget.local.test/?asset=a1")
	// The viewer's own token confirmed it
	if got := w.Budget.Calls()[0].Headers["Authorization"]; got != "Bearer tok-Admin" {
		t.Errorf("asked as %q", got)
	}
}

func TestBudgetLinkFallsBackToTheAssetWhenTheBookingIsRefused(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	// The booking is another parent's (403 for this token), the investment is open
	w.Budget.Transactions["t1"] = fakebudget.Entry{"id": "t1"}
	w.Budget.Assets["a1"] = fakebudget.Entry{"id": "a1"}
	w.Budget.AllowedTokens["t1"] = []string{"tok-Other"}
	bike := w.CreateThing(a, fields{"name": "Velo"})
	link(t, w, bike, "transaction", "t1")
	link(t, w, bike, "asset", "a1")
	wantBudgetLink(t, w, a, bike, "http://budget.local.test/?asset=a1")
	// Both refused: not found, as before
	w.Budget.AllowedTokens["a1"] = []string{"tok-Other"}
	wantError(t, budgetLink(w, a, bike), 404, "budget_not_found")
}

func TestBudgetLinkChild404(t *testing.T) {
	w := apitest.New(t)
	a, lena := w.Login(admin), w.AddPerson("Lena", "")
	w.Budget.Transactions["t1"] = fakebudget.Entry{"id": "t1"}
	bike := w.CreateThing(a, fields{"name": "Velo"})
	link(t, w, bike, "transaction", "t1")
	wantError(t, budgetLink(w, lena, bike), 404, "budget_not_found")
	wantBudgetNotAsked(t, w)
}

func TestBudgetLinkOutside403(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	w.Budget.Transactions["t1"] = fakebudget.Entry{"id": "t1"}
	bike := w.CreateThing(a, fields{"name": "Velo"})
	link(t, w, bike, "transaction", "t1")
	wantError(t, budgetLink(w, apitest.Outside(admin), bike), 403, "not_from_outside")
	wantBudgetNotAsked(t, w)
}

func TestBudgetLinkWhenBudgetRefuses404(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	bike := w.CreateThing(a, fields{"name": "Velo"})
	wantError(t, budgetLink(w, a, bike), 404, "budget_not_found") // no id of the budget
	link(t, w, bike, "transaction", "gone")
	wantError(t, budgetLink(w, a, bike), 404, "budget_not_found")
}

// budgetDown lets the budget fail to answer what is asked under the path; the rest is answered as before.
func budgetDown(w *apitest.World, path string) {
	w.BudgetClient.Transport = func(ctx context.Context, url string, headers map[string]string) (int, []byte, string, error) {
		if strings.Contains(url, path) {
			return 0, nil, "", budget.ErrUnavailable
		}
		return w.Budget.Transport(ctx, url, headers)
	}
}

func TestBudgetLinkBudgetDown503(t *testing.T) {
	w := apitest.New(t)
	a := w.Login(admin)
	bike := w.CreateThing(a, fields{"name": "Velo"})
	link(t, w, bike, "transaction", "t1")
	budgetDown(w, "/")
	wantError(t, budgetLink(w, a, bike), 503, "budget_unavailable")
}

func TestBudgetLinkOfAHiddenThingIs404(t *testing.T) {
	w := apitest.New(t)
	a, lena := w.Login(admin), w.AddPerson("Lena", "")
	w.Budget.Transactions["t1"] = fakebudget.Entry{"id": "t1"}
	diary := w.CreateThing(lena, fields{"name": "Tagebuch", "owner_id": idOf(w, lena), "visibility": "ONLY_ME"})
	link(t, w, diary, "transaction", "t1")
	for _, headers := range []apitest.Headers{a, apitest.Outside(admin)} {
		wantError(t, budgetLink(w, headers, diary), 404, "thing_not_found")
	}
	wantBudgetNotAsked(t, w)
}
