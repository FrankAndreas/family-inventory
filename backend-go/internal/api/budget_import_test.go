package api_test

// New things from a booking or an investment of the budget, with its receipts copied. Invented bookings, people and
// receipts only: the repository is public.

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankandreas/family-inventory/backend/internal/api"
	"github.com/frankandreas/family-inventory/backend/internal/apitest"
	"github.com/frankandreas/family-inventory/backend/internal/budget/fakebudget"
	"github.com/frankandreas/family-inventory/backend/internal/files"
	"github.com/frankandreas/family-inventory/backend/internal/files/filestest"
	"github.com/frankandreas/family-inventory/backend/internal/store"
)

var (
	receiptPDF  = fields{"id": "f1", "filename": "quittung-velo.pdf", "content_type": "application/pdf"}
	receiptMail = fields{"id": "f2", "filename": "bestellung.eml", "content_type": "message/rfc822"}
	receiptJPEG = fields{"id": "f3", "filename": "kassenzettel.jpg", "content_type": "image/jpeg"}
)

// shopping is a family whose budget has the booking t1: a bike with a discount line, its receipt as a PDF and the
// order's e-mail.
type shopping struct {
	*apitest.World
	admin, lena     apitest.Headers
	lenaID, lenaHub any
	booking         fakebudget.Entry
}

func shopped(t *testing.T) *shopping {
	t.Helper()
	w := apitest.New(t)
	s := &shopping{World: w, admin: w.Login(admin), lena: w.AddPerson("Lena", "")}
	s.lenaID = idOf(w, s.lena)
	var hubID int64
	if err := w.DB.QueryRow("SELECT hub_id FROM users WHERE name = 'Lena'").Scan(&hubID); err != nil {
		t.Fatal(err)
	}
	s.lenaHub = hubID
	s.booking = fakebudget.Entry{
		"id": "t1", "date": "2026-09-14", "text": "Velohaus Muster", "amount_cents": 84900,
		"account_owner_hub_id": 1, "member_hub_id": hubID, "asset_id": nil,
		"items": []fields{
			{"id": "i1", "name": "Velo", "amount_cents": 89900, "person_hub_id": hubID},
			{"id": "i2", "name": "Rabatt", "amount_cents": -5000, "person_hub_id": nil},
		},
		"attachments": []fields{receiptPDF, receiptMail},
	}
	w.Budget.Transactions["t1"] = s.booking
	w.Budget.Files["f1"] = fakebudget.File{Data: apitest.PDF, ContentType: "application/pdf"}
	w.Budget.Files["f2"] = fakebudget.File{Data: []byte("From: shop@example.test\n\nDanke"), ContentType: "message/rfc822"}
	w.Budget.Files["f3"] = fakebudget.File{Data: apitest.JPEG(40, 20), ContentType: "image/jpeg"}
	return s
}

func (s *shopping) preview(headers apitest.Headers, source, id string) *apitest.Response {
	return s.Get("/api/budget/"+source+"/"+id, headers)
}

// previewed is a preview the app answers, for the Admin.
func (s *shopping) previewed(t *testing.T, source, id string) fields {
	t.Helper()
	r := s.preview(s.admin, source, id)
	wantStatus(t, r, http.StatusOK)
	return r.JSON()
}

func (s *shopping) imported(headers apitest.Headers, source, id string, things ...fields) *apitest.Response {
	return s.Do(http.MethodPost, "/api/budget/things", importBody(source, id, things...), headers, apitest.CSRF)
}

func importBody(source, id string, things ...fields) fields {
	return fields{"source": source, "id": id, "things": slices.Concat([]fields{}, things)}
}

// made are the things of an import the app takes.
func made(t *testing.T, r *apitest.Response) []fields {
	t.Helper()
	wantStatus(t, r, http.StatusCreated)
	return listIn(r.JSON(), "things")
}

func listIn(body fields, key string) []fields {
	out := []fields{}
	for _, entry := range body[key].([]any) {
		out = append(out, entry.(fields))
	}
	return out
}

// things is every thing in the database, by the moment added.
func (s *shopping) things(t *testing.T) []*store.Thing {
	t.Helper()
	rows, err := s.DB.Query("SELECT id FROM things ORDER BY created_at, rowid")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	var out []*store.Thing
	for _, id := range ids {
		thing, err := store.Get(t.Context(), s.DB, id)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, thing)
	}
	return out
}

// onlyThing is the one thing in the database.
func (s *shopping) onlyThing(t *testing.T) *store.Thing {
	t.Helper()
	found := s.things(t)
	if len(found) != 1 {
		t.Fatalf("%d things, want 1", len(found))
	}
	return found[0]
}

// wantNothingMade: no thing, no attachment, no file.
func (s *shopping) wantNothingMade(t *testing.T) {
	t.Helper()
	var rows int
	if err := s.DB.QueryRow(`SELECT (SELECT count(*) FROM things) + (SELECT count(*) FROM thing_fields)
			+ (SELECT count(*) FROM attachments)`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("%d rows are left", rows)
	}
	wantNothingOnDisk(t, s.World)
}

func (s *shopping) addAsset(id string, more fields) {
	s.Budget.Assets[id] = fakebudget.Entry{
		"id": id, "name": "Velo Lena", "price_cents": 89900, "purchase_date": "2026-09-14",
		"owner_hub_id": s.lenaHub, "common": false, "purchase_transaction_id": "t1",
	}
	maps.Copy(s.Budget.Assets[id], more)
}

func TestPreviewBooking(t *testing.T) {
	s := shopped(t)
	body := s.previewed(t, "transactions", "t1")
	wantFields(t, body, fields{
		"source": "transaction", "id": "t1", "transaction_id": "t1", "asset_id": nil, "date": "2026-09-14",
		"text": "Velohaus Muster", "amount_cents": 84900, "suggested_owner_id": s.lenaID,
		"items": []fields{
			{"id": "i1", "name": "Velo", "amount_cents": 89900, "suggested_owner_id": s.lenaID, "pickable": true},
			{"id": "i2", "name": "Rabatt", "amount_cents": -5000, "suggested_owner_id": nil, "pickable": false},
		},
		"receipts": []fields{
			{"id": "f1", "filename": "quittung-velo.pdf", "content_type": "application/pdf", "copied": true},
			{"id": "f2", "filename": "bestellung.eml", "content_type": "message/rfc822", "copied": false},
		},
	})
	wantLinks(t, body["links"], 0)
}

func TestPreviewUnknownPersonNoSuggestion(t *testing.T) {
	s := shopped(t)
	line := s.booking["items"].([]fields)[0]
	wantNoSuggestion := func() {
		t.Helper()
		body := s.previewed(t, "transactions", "t1")
		wantFields(t, body, fields{"suggested_owner_id": nil})
		wantFields(t, listIn(body, "items")[0], fields{"suggested_owner_id": nil})
	}
	line["person_hub_id"], s.booking["member_hub_id"] = 999, nil
	wantNoSuggestion()

	line["person_hub_id"], s.booking["member_hub_id"] = s.lenaHub, s.lenaHub
	s.RemoveFromHub("Lena")
	// The people are refreshed with the Admin's next request
	wantStatus(t, me(s.World, s.admin), http.StatusOK)
	wantNoSuggestion()
}

func TestPreviewAssetReadsPurchaseBooking(t *testing.T) {
	s := shopped(t)
	s.booking["asset_id"] = "a1"
	s.addAsset("a1", nil)
	body := s.previewed(t, "assets", "a1")
	wantFields(t, body, fields{
		"source": "asset", "id": "a1", "transaction_id": "t1", "asset_id": "a1", "text": "Velo Lena",
		"amount_cents": 89900, "date": "2026-09-14", "items": []any{}, "suggested_owner_id": s.lenaID,
	})
	receipts := listIn(body, "receipts")
	if len(receipts) != 2 || receipts[0]["id"] != "f1" || receipts[1]["id"] != "f2" {
		t.Errorf("receipts %v", receipts)
	}

	s.addAsset("a2", fields{
		"name": "Waschmaschine", "price_cents": 120000, "purchase_date": nil, "common": true, "purchase_transaction_id": nil,
	})
	wantFields(t, s.previewed(t, "assets", "a2"), fields{
		"suggested_owner_id": nil, "transaction_id": nil, "date": nil, "receipts": []any{},
	})
}

func TestPreviewBookingCarriesItsAsset(t *testing.T) {
	s := shopped(t)
	s.booking["asset_id"] = "a1"
	wantFields(t, s.previewed(t, "transactions", "t1"), fields{"asset_id": "a1"})
}

// A date and time counts as its day, something else as no date.
func TestPreviewTakesTheDayOfADate(t *testing.T) {
	s := shopped(t)
	for sent, want := range map[string]any{
		"2026-09-14T10:16:47": "2026-09-14", "14.09.2026": nil, "": nil, "2026-9-14": nil, "ä": nil,
	} {
		s.booking["date"] = sent
		wantFields(t, s.previewed(t, "transactions", "t1"), fields{"date": want})
	}
}

func TestPreviewShowsExistingLinks(t *testing.T) {
	s := shopped(t)
	bike := made(t, s.imported(s.admin, "transaction", "t1", fields{"name": "Velo", "budget_item_id": "i1"}))[0]
	wantLinks(t, s.previewed(t, "transactions", "t1")["links"], 0, bike)
}

func TestPreviewHidesUnseenLinks(t *testing.T) {
	s := shopped(t)
	made(t, s.imported(s.lena, "transaction", "t1",
		fields{"name": "Tagebuch", "owner_id": s.lenaID, "visibility": "ONLY_ME"}))
	wantLinks(t, s.previewed(t, "transactions", "t1")["links"], 1)
}

func TestCreateTwoThingsFromLinesCopiesReceiptToEach(t *testing.T) {
	s := shopped(t)
	adminID := idOf(s.World, s.admin)
	out := made(t, s.imported(s.admin, "transaction", "t1",
		fields{
			"name": "Velo", "owner_id": s.lenaID, "visibility": "PARENTS", "price_cents": 89900, "budget_item_id": "i1",
			"fields": []fields{{"label": "Rahmennummer", "value": "R-0042"}},
		},
		fields{"name": "Veloschloss", "visibility": "ALL", "price_cents": 2000, "budget_item_id": "i1"},
	))
	if len(out) != 2 {
		t.Fatalf("%d things", len(out))
	}
	wantFields(t, out[0], fields{
		"name": "Velo", "owner_id": s.lenaID, "visibility": "PARENTS", "price_cents": 89900,
		"fields": []fields{{"label": "Rahmennummer", "value": "R-0042"}},
	})
	wantFields(t, out[1], fields{"name": "Veloschloss", "owner_id": nil, "visibility": "ALL", "price_cents": 2000})
	for _, answered := range out {
		wantFields(t, answered, fields{"budget_linked": true})
		receipts := listIn(answered, "attachments")
		if len(receipts) != 1 {
			t.Fatalf("attachments %v", receipts)
		}
		wantFields(t, receipts[0], fields{"kind": "RECEIPT", "filename": "quittung-velo.pdf"})
	}
	things := s.things(t)
	if len(things) != 2 {
		t.Fatalf("%d things are stored", len(things))
	}
	for i, thing := range things {
		if thing.ID != out[i]["id"] {
			t.Errorf("stored as number %d: %s, want the order sent", i+1, thing.Name)
		}
		if thing.BudgetTransactionID.String != "t1" || thing.BudgetItemID.String != "i1" || thing.BudgetAssetID.Valid {
			t.Errorf("bought with %v, line %v, investment %v", thing.BudgetTransactionID, thing.BudgetItemID, thing.BudgetAssetID)
		}
		if float64(thing.PriceEnteredBy.Int64) != adminID {
			t.Errorf("price entered by %v", thing.PriceEnteredBy)
		}
		if len(thing.Attachments) != 1 {
			t.Fatalf("%d attachments", len(thing.Attachments))
		}
		a := thing.Attachments[0]
		if a.Kind != "RECEIPT" || float64(a.UploadedBy) != adminID {
			t.Errorf("a %s uploaded by %d", a.Kind, a.UploadedBy)
		}
		content := s.Get("/api/attachments/"+a.ID, s.admin)
		wantStatus(t, content, http.StatusOK)
		if !bytes.Equal(content.Body, apitest.PDF) {
			t.Errorf("the file is %q", content.Body)
		}
	}
}

func TestCreateFromAssetSetsBothIds(t *testing.T) {
	s := shopped(t)
	s.booking["asset_id"] = "a1"
	s.addAsset("a1", nil)
	// An investment is offered without lines, so none can be named
	made(t, s.imported(s.admin, "asset", "a1", fields{"name": "Velo", "budget_item_id": "i1"}))
	thing := s.onlyThing(t)
	if thing.BudgetAssetID.String != "a1" || thing.BudgetTransactionID.String != "t1" || thing.BudgetItemID.Valid {
		t.Errorf("investment %v, booking %v, line %v", thing.BudgetAssetID, thing.BudgetTransactionID, thing.BudgetItemID)
	}
	if len(thing.Attachments) != 1 {
		t.Errorf("%d attachments", len(thing.Attachments))
	}
}

func TestStaleItemIdIgnored(t *testing.T) {
	s := shopped(t)
	made(t, s.imported(s.admin, "transaction", "t1", fields{"name": "Velo", "budget_item_id": "i-old"}))
	if thing := s.onlyThing(t); thing.BudgetItemID.Valid || thing.BudgetTransactionID.String != "t1" {
		t.Errorf("line %v, booking %v", thing.BudgetItemID, thing.BudgetTransactionID)
	}
}

func TestChildWithJugendlohnOwnBooking(t *testing.T) {
	s := shopped(t)
	out := made(t, s.imported(s.lena, "transaction", "t1",
		fields{"name": "Velo", "owner_id": s.lenaID, "price_cents": 89900}))
	seen := getThing(t, s.World, s.lena, out[0])
	wantFields(t, seen, fields{"price_cents": 89900})
	if receipts := listIn(seen, "attachments"); len(receipts) != 1 || receipts[0]["kind"] != "RECEIPT" {
		t.Errorf("attachments %v", receipts)
	}

	r := s.imported(s.lena, "transaction", "t1", fields{"name": "Velo", "owner_id": idOf(s.World, s.admin)})
	wantError(t, r, 403, "own_things_only")
	s.onlyThing(t)
}

func TestChildCheckedBeforeAnyIsMade(t *testing.T) {
	s := shopped(t)
	r := s.imported(s.lena, "transaction", "t1", fields{"name": "Velo", "owner_id": s.lenaID}, fields{"name": "Pumpe"})
	wantError(t, r, 403, "own_things_only")
	s.wantNothingMade(t)
}

func TestRefusedByBudget(t *testing.T) {
	s := shopped(t)
	wantError(t, s.preview(s.admin, "transactions", "missing"), 404, "budget_not_found")
	wantError(t, s.preview(s.admin, "assets", "missing"), 404, "budget_not_found")
	wantError(t, s.imported(s.admin, "transaction", "missing", fields{"name": "Velo"}), 404, "budget_not_found")
	// A child the budget doesn't show the booking to
	s.Budget.AllowedTokens["t1"] = []string{"tok-Admin"}
	r := s.imported(s.lena, "transaction", "t1", fields{"name": "Velo", "owner_id": s.lenaID})
	wantError(t, r, 404, "budget_not_found")
	s.wantNothingMade(t)
}

func TestBudgetDownNothingLeft(t *testing.T) {
	s := shopped(t)
	budgetDown(s.World, "/attachments/")
	r := s.imported(s.admin, "transaction", "t1", fields{"name": "Velo"}, fields{"name": "Pumpe"})
	wantError(t, r, 503, "budget_unavailable")
	s.wantNothingMade(t)
}

// The PDF is fine, then the picture turns out unreadable: nothing is made.
func TestFailureWhileCreatingLeavesNothing(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptPDF, receiptJPEG}
	s.Budget.Files["f3"] = fakebudget.File{Data: []byte("not a picture"), ContentType: "image/jpeg"}
	r := s.imported(s.admin, "transaction", "t1", fields{"name": "Velo"}, fields{"name": "Pumpe"})
	wantError(t, r, 400, "file_unreadable")
	s.wantNothingMade(t)
}

func TestImagesCopied(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptJPEG}
	out := made(t, s.imported(s.admin, "transaction", "t1", fields{"name": "Velo"}))
	receipts := listIn(out[0], "attachments")
	if len(receipts) != 1 {
		t.Fatalf("attachments %v", receipts)
	}
	wantFields(t, receipts[0], fields{"kind": "RECEIPT", "filename": "kassenzettel.jpg", "has_thumbnail": true})
}

func TestOutsideRefused(t *testing.T) {
	s := shopped(t)
	outside := apitest.Outside(admin)
	for _, source := range []string{"transactions", "assets"} {
		wantError(t, s.preview(outside, source, "t1"), 403, "not_from_outside")
	}
	wantError(t, s.imported(outside, "transaction", "t1", fields{"name": "Velo"}), 403, "not_from_outside")
	// Also when the home's login comes along
	for _, home := range []apitest.Headers{s.admin, apitest.Cookie(admin, true)} {
		wantError(t, s.preview(outside.With(home), "transactions", "t1"), 403, "not_from_outside")
	}
	wantBudgetNotAsked(t, s.World)
	s.wantNothingMade(t)
}

func TestNotConfigured(t *testing.T) {
	s := shopped(t)
	t.Setenv("BUDGET_URL", "")
	wantError(t, s.preview(s.admin, "transactions", "t1"), 404, "budget_not_configured")
	wantError(t, s.imported(s.admin, "transaction", "t1", fields{"name": "Velo"}), 404, "budget_not_configured")
	wantBudgetNotAsked(t, s.World)
}

func TestTokenForwarded(t *testing.T) {
	s := shopped(t)
	for _, login := range []apitest.Headers{s.lena, apitest.Cookie("Lena", true)} {
		s.Budget.ForgetCalls()
		wantStatus(t, s.preview(login, "transactions", "t1"), http.StatusOK)
		made(t, s.imported(login, "transaction", "t1", fields{"name": "Velo", "owner_id": s.lenaID}))
		calls := s.Budget.Calls()
		if len(calls) != 3 { // the booking twice, the PDF
			t.Errorf("%d calls", len(calls))
		}
		for _, call := range calls {
			if want := map[string]string{"Authorization": "Bearer tok-Lena"}; !reflect.DeepEqual(call.Headers, want) {
				t.Errorf("%s asked with %v", call.URL, call.Headers)
			}
		}
	}
}

func TestThingsLimit(t *testing.T) {
	s := shopped(t)
	wantStatus(t, s.imported(s.admin, "transaction", "t1"), http.StatusUnprocessableEntity)
	var many []fields
	for n := range 21 {
		many = append(many, fields{"name": fmt.Sprintf("Ding %d", n)})
	}
	wantStatus(t, s.imported(s.admin, "transaction", "t1", many...), http.StatusUnprocessableEntity)
	if out := made(t, s.imported(s.admin, "transaction", "t1", many[:20]...)); len(out) != 20 {
		t.Errorf("%d things", len(out))
	}
}

// privately is a common investment (a3) bought from the other parent's own account: the Admin sees the asset, not the
// booking.
func (s *shopping) privately() {
	s.addAsset("a3", fields{"name": "Waschmaschine", "price_cents": 120000, "owner_hub_id": nil, "common": true})
	s.Budget.AllowedTokens["t1"] = []string{"tok-Other"}
}

func TestPreviewAssetWithoutItsBooking(t *testing.T) {
	s := shopped(t)
	s.privately()
	body := s.previewed(t, "assets", "a3")
	wantFields(t, body, fields{"transaction_id": nil, "asset_id": "a3", "receipts": []any{}, "amount_cents": 120000})
	// Links by the asset alone: a thing of the booking (not of this asset) isn't one of them
	link(t, s.World, s.CreateThing(s.admin, fields{"name": "Velo"}), "transaction", "t1")
	wantLinks(t, s.previewed(t, "assets", "a3")["links"], 0)
}

func TestCreateFromAssetWithoutItsBooking(t *testing.T) {
	s := shopped(t)
	s.privately()
	made(t, s.imported(s.admin, "asset", "a3", fields{"name": "Waschmaschine"}))
	thing := s.onlyThing(t)
	if thing.BudgetAssetID.String != "a3" || thing.BudgetTransactionID.Valid || len(thing.Attachments) != 0 {
		t.Errorf("investment %v, booking %v, %d attachments", thing.BudgetAssetID, thing.BudgetTransactionID,
			len(thing.Attachments))
	}
}

func TestAssetBookingDownFails(t *testing.T) {
	s := shopped(t)
	s.privately()
	budgetDown(s.World, "/inventory/transactions/")
	wantError(t, s.preview(s.admin, "assets", "a3"), 503, "budget_unavailable")
	r := s.imported(s.admin, "asset", "a3", fields{"name": "Waschmaschine"})
	wantError(t, r, 503, "budget_unavailable")
	s.wantNothingMade(t)
}

func TestAFailedImportLeavesNoFiles(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptPDF, receiptJPEG}
	if _, err := s.DB.Exec(`CREATE TRIGGER no_pumps BEFORE INSERT ON things WHEN NEW.name = 'Pumpe'
			BEGIN SELECT RAISE(ABORT, 'no pumps today'); END`); err != nil {
		t.Fatal(err)
	}
	logged := captureLog(t)
	r := s.imported(s.admin, "transaction", "t1", fields{"name": "Velo"}, fields{"name": "Pumpe"})
	wantStatus(t, r, http.StatusInternalServerError)
	if strings.Contains(string(r.Body), "pumps") || !strings.Contains(logged.String(), "no pumps today") {
		t.Errorf("answered %s, logged %s; want the reason in the log only", r.Body, logged)
	}
	s.wantNothingMade(t)
}

// The first thing's files are on the disk when the second one's can't be written.
func TestAnImportWhoseFilesCannotBeWrittenLeavesNothing(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptPDF, receiptJPEG}
	if err := os.WriteFile(s.DataDir+"/thumbs", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	captureLog(t)
	r := s.imported(s.admin, "transaction", "t1", fields{"name": "Velo"})
	wantStatus(t, r, http.StatusInternalServerError)
	if err := os.Remove(s.DataDir + "/thumbs"); err != nil {
		t.Fatal(err)
	}
	s.wantNothingMade(t)
}

func TestAReceiptIsProcessedOnceForAllThings(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptJPEG}
	processed := 0
	defer filestest.WhilePreparing(func() { processed++ })()
	out := made(t, s.imported(s.admin, "transaction", "t1",
		fields{"name": "Velo"}, fields{"name": "Pumpe"}, fields{"name": "Helm"}))
	if processed != 1 {
		t.Errorf("processed %d times", processed)
	}
	var first []byte
	seen := map[string]bool{}
	for _, thing := range out {
		receipts := listIn(thing, "attachments")
		if len(receipts) != 1 {
			t.Fatalf("attachments %v", receipts)
		}
		id := receipts[0]["id"].(string)
		path, err := files.Path(id)
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if seen[id] || len(content) == 0 || first != nil && !bytes.Equal(content, first) {
			t.Errorf("file %s: %d bytes, want the same content under another id", id, len(content))
		}
		seen[id], first = true, content
		wantStatus(t, s.Get("/api/attachments/"+id+"/thumbnail", s.admin), http.StatusOK)
	}
}

// Which error is answered when several things are wrong: first the budget's, then the things', then the receipts'.
func TestTheOrderOfAnImportsChecksIsPythons(t *testing.T) {
	s := shopped(t)
	s.Budget.Files["f1"] = fakebudget.File{Data: []byte("no PDF"), ContentType: "application/pdf"}
	foreign := fields{"name": "Velo"} // a child can't add the Household's
	wantError(t, s.imported(s.lena, "transaction", "t1", foreign), 403, "own_things_only")
	own := fields{"name": "Velo", "owner_id": s.lenaID}
	wantError(t, s.imported(s.lena, "transaction", "t1", own), 400, "file_unreadable")
	// Also when the budget's error comes after the others
	s.booking["attachments"] = []fields{receiptPDF, receiptJPEG}
	delete(s.Budget.Files, "f3")
	wantError(t, s.imported(s.lena, "transaction", "t1", own), 404, "budget_not_found")
	wantError(t, s.imported(s.lena, "transaction", "t1", foreign), 404, "budget_not_found")
	budgetDown(s.World, "/attachments/")
	wantError(t, s.imported(s.lena, "transaction", "t1", foreign), 503, "budget_unavailable")
	s.wantNothingMade(t)
}

// The receipts as the budget sends them can be big: the next one is only asked for when the last one is prepared.
func TestReceiptsAreTakenOneAtATime(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptJPEG, receiptPDF}
	var steps []string
	s.BudgetClient.Transport = func(ctx context.Context, url string, headers map[string]string) (int, []byte, string, error) {
		steps = append(steps, url[strings.LastIndex(url, "/")+1:])
		return s.Budget.Transport(ctx, url, headers)
	}
	defer filestest.WhilePreparing(func() { steps = append(steps, "prepared") })()
	made(t, s.imported(s.admin, "transaction", "t1", fields{"name": "Velo"}))
	if want := []string{"t1", "f3", "prepared", "f1", "prepared"}; !slices.Equal(steps, want) {
		t.Errorf("steps %v, want %v", steps, want)
	}
}

// What was allowed when the import began is checked again when it is stored.
func TestTheThingsAreCheckedAgainWhenTheReceiptsAreReady(t *testing.T) {
	s := shopped(t)
	defer filestest.WhilePreparing(func() {
		if _, err := s.DB.Exec("UPDATE users SET is_active = 0 WHERE id = ?", s.lenaID); err != nil {
			t.Error(err)
		}
	})()
	r := s.imported(s.admin, "transaction", "t1", fields{"name": "Pumpe"}, fields{"name": "Velo", "owner_id": s.lenaID})
	wantError(t, r, 400, "owner_not_found")
	s.wantNothingMade(t)
}

func TestOthersAreAnsweredWhileTheBudgetIsAsked(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptJPEG}
	bike := s.CreateThing(s.admin, fields{"name": "Velo"})
	link(t, s.World, bike, "transaction", "t1")
	asked := 0
	s.BudgetClient.Transport = func(ctx context.Context, url string, headers map[string]string) (int, []byte, string, error) {
		asked++
		wantListedMeanwhile(t, s.World, s.admin, "Velo")
		return s.Budget.Transport(ctx, url, headers)
	}
	defer filestest.WhilePreparing(func() {
		asked++
		wantListedMeanwhile(t, s.World, s.admin, "Velo")
	})()
	s.previewed(t, "transactions", "t1")
	wantBudgetLink(t, s.World, s.admin, bike, "http://budget.local.test/?booking=t1")
	made(t, s.imported(s.admin, "transaction", "t1", fields{"name": "Pumpe"}))
	if asked != 5 { // one each, and for the import the booking, the picture and its processing
		t.Errorf("looked %d times", asked)
	}
}

// importedBy is an import of two things by the Admin, whose request ends with ctx.
func (s *shopping) importedBy(ctx context.Context) *apitest.Response {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/budget/things",
		strings.NewReader(`{"source": "transaction", "id": "t1", "things": [{"name": "Velo"}, {"name": "Pumpe"}]}`))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range s.admin {
		req.Header.Set(k, v)
	}
	return s.Serve(req)
}

// filesOnDisk counts the files stored (without thumbnails).
func (s *shopping) filesOnDisk() int {
	entries, _ := os.ReadDir(s.DataDir + "/files") // no folder: none
	return len(entries)
}

// Left while the things are stored: their files are all on the disk by then, and go again.
func TestAnImportCancelledWhileStoringLeavesNothing(t *testing.T) {
	s := shopped(t)
	s.booking["attachments"] = []fields{receiptPDF, receiptJPEG}
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	stored := 0
	s.Handler = api.New(api.Deps{
		DB: s.DB, Hub: s.Client, Auth: s.Auth, Budget: s.BudgetClient, Purger: s.Purger,
		// Asked for the time a row is added: within the transaction
		Now: func() time.Time {
			if stored == 0 {
				stored = s.filesOnDisk()
				leave()
			}
			return s.Now()
		},
	})
	logged := captureLog(t)
	r := s.importedBy(ctx)
	if stored != 4 {
		t.Errorf("left with %d files on the disk, want 4", stored)
	}
	if r.Status < 400 || logged.Len() != 0 {
		t.Errorf("answered %d, logged %s", r.Status, logged)
	}
	s.wantNothingMade(t)
}

// leftOnceStored is a request's context that is over as soon as a file is stored; most is the most files seen then.
type leftOnceStored struct {
	context.Context
	s    *shopping
	most *int
}

func (c leftOnceStored) Err() error {
	stored := c.s.filesOnDisk()
	*c.most = max(*c.most, stored)
	if stored > 0 {
		return context.Canceled
	}
	return nil
}

func TestACancelledImportWritesNoMoreFiles(t *testing.T) {
	s := shopped(t)
	captureLog(t)
	most := 0
	if r := s.importedBy(leftOnceStored{context.Background(), s, &most}); r.Status < 400 || most != 1 {
		t.Errorf("answered %d with %d files stored, though the page was left after the first", r.Status, most)
	}
	s.wantNothingMade(t)
}

// A page left in the middle of an import: nothing is made, and nothing is logged as a fault.
func TestACancelledImportLeavesNothing(t *testing.T) {
	for _, when := range []string{"asking", "processing"} {
		t.Run(when, func(t *testing.T) {
			s := shopped(t)
			s.booking["attachments"] = []fields{receiptPDF, receiptJPEG}
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			if when == "processing" {
				defer filestest.WhilePreparing(leave)()
			} else {
				s.BudgetClient.Transport = func(ctx context.Context, url string, headers map[string]string) (int, []byte, string, error) {
					if strings.HasSuffix(url, "/f3") {
						leave()
						return 0, nil, "", ctx.Err()
					}
					return s.Budget.Transport(ctx, url, headers)
				}
			}
			logged := captureLog(t)
			r := s.importedBy(ctx)
			if ctx.Err() == nil {
				t.Errorf("never got to %s", when)
			}
			if r.Status < 400 || logged.Len() != 0 {
				t.Errorf("answered %d, logged %s", r.Status, logged)
			}
			s.wantNothingMade(t)
		})
	}
}

// Over real HTTP: neither the login nor what the budget said reaches the answer or the log.
func TestTheBudgetsErrorsAreNotRepeated(t *testing.T) {
	s := shopped(t)
	server := httptest.NewServer(nil)
	defer server.Close()
	t.Setenv("BUDGET_URL", server.URL)
	s.BudgetClient.Transport = nil
	logged := captureLog(t)
	for _, c := range []struct {
		status, want int
		detail       string
	}{
		{500, 503, "budget_unavailable"}, {302, 503, "budget_unavailable"}, {200, 503, "budget_unavailable"},
		{401, 404, "budget_not_found"}, {403, 404, "budget_not_found"}, {404, 404, "budget_not_found"},
	} {
		server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "/geheim")
			w.WriteHeader(c.status)
			fmt.Fprintf(w, "geheim: %s", r.Header.Get("Authorization"))
		})
		for _, r := range []*apitest.Response{
			s.preview(s.admin, "transactions", "t1"), s.imported(s.admin, "asset", "a1", fields{"name": "Velo"}),
		} {
			if got, want := strings.TrimSpace(string(r.Body)), `{"detail":"`+c.detail+`"}`; r.Status != c.want || got != want {
				t.Errorf("%d: answered %d %s, want %d %s", c.status, r.Status, got, c.want, want)
			}
		}
	}
	for _, kind := range []string{"budget unavailable: answered 500", "budget unavailable: answered 302", "budget unavailable: answer unreadable"} {
		if !strings.Contains(logged.String(), kind) {
			t.Errorf("%q isn't logged: %s", kind, logged)
		}
	}
	if strings.Contains(logged.String(), "geheim") || strings.Contains(logged.String(), server.URL) || strings.Contains(logged.String(), "tok-") {
		t.Errorf("logged %s", logged)
	}
}

func TestDotsAreNoIdOfTheBudget(t *testing.T) {
	s := shopped(t)
	for _, id := range []string{".", ".."} {
		wantError(t, s.imported(s.admin, "transaction", id, fields{"name": "Velo"}), 404, "budget_not_found")
	}
	wantStatus(t, s.imported(s.admin, "transaction", "", fields{"name": "Velo"}), http.StatusUnprocessableEntity)
	for _, id := range []string{"%2E", "%2e%2e"} {
		wantError(t, s.preview(s.admin, "transactions", id), 404, "budget_not_found")
	}
	wantBudgetNotAsked(t, s.World)
}
