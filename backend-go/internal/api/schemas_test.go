package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/opt"
	"github.com/frankandreas/family-inventory/backend/internal/store"
)

// taking is a test route whose body is a T, set up as the real ones are: send answers its status and body, and what
// the handler got (the zero T when it was refused).
func taking[T any](t *testing.T) (send func(body string) (status int, answer string, got T)) {
	t.Helper()
	mux := http.NewServeMux()
	h := humago.New(mux, newConfig())
	var taken T
	huma.Post(h, "/taking", func(_ context.Context, in *struct{ Body T }) (*struct{}, error) {
		taken = in.Body
		return nil, nil
	})
	allowUnknownProperties(h.OpenAPI().Components.Schemas)
	return func(body string) (int, string, T) {
		taken = *new(T)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/taking", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		return rec.Code, strings.TrimSpace(rec.Body.String()), taken
	}
}

const (
	taken   = http.StatusNoContent
	refused = http.StatusUnprocessableEntity
)

// Datetimes are written as FastAPI writes them: naive UTC, the microseconds only when there are some.
func TestTimeIsWrittenAsFastAPIWritesIt(t *testing.T) {
	zurich := time.FixedZone("CET", 3600)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 12, 14, 10, 16, 47, 0, time.UTC), `"2026-12-14T10:16:47"`},
		{time.Date(2026, 12, 14, 10, 16, 47, 120000000, time.UTC), `"2026-12-14T10:16:47.120000"`},
		{time.Date(2026, 12, 14, 10, 16, 47, 123456789, time.UTC), `"2026-12-14T10:16:47.123456"`},
		{time.Date(2026, 12, 14, 11, 16, 47, 0, zurich), `"2026-12-14T10:16:47"`},
	} {
		got, err := json.Marshal(Time{c.at})
		if err != nil || string(got) != c.want {
			t.Errorf("%v: %s %v, want %s", c.at, got, err, c.want)
		}
	}
}

// A PATCH changes only the keys sent: a key left out, null and a value are three things.
func TestThingPatchKeepsWhatWasSent(t *testing.T) {
	send := taking[ThingPatch](t)
	status, answer, got := send(`{}`)
	if status != taken || !reflect.DeepEqual(got, ThingPatch{}) {
		t.Errorf("{}: %d %s, %+v; want nothing set, no default filled in", status, answer, got)
	}
	status, answer, got = send(`{
		"name": " Bohrer\t", "shop": " Laden ", "notes": null, "owner_id": 7, "visibility": "ONLY_ME",
		"purchase_date": "2026-10-30", "price_cents": 0, "price_public": false, "warranty_until": null,
		"fields": [{"label": " Seriennummer ", "value": " SN-0042 ", "unknown": 1}]}`)
	want := ThingPatch{
		// The name and the labels are trimmed, the other texts are not
		Name:          opt.Of[string]{Set: true, Value: "Bohrer"},
		Shop:          opt.Of[string]{Set: true, Value: " Laden "},
		Notes:         opt.Of[string]{Set: true, Null: true},
		OwnerID:       opt.Of[int64]{Set: true, Value: 7},
		Visibility:    opt.Of[Visibility]{Set: true, Value: "ONLY_ME"},
		PurchaseDate:  opt.Of[db.Date]{Set: true, Value: day(2026, 10, 30)},
		PriceCents:    opt.Of[int64]{Set: true},
		PricePublic:   opt.Of[bool]{Set: true},
		WarrantyUntil: opt.Of[db.Date]{Set: true, Null: true},
		Fields:        opt.Of[[]FieldIn]{Set: true, Value: []FieldIn{{Label: "Seriennummer", Value: " SN-0042 "}}},
	}
	if status != taken || !reflect.DeepEqual(got, want) {
		t.Errorf("%d %s\n got %+v\nwant %+v", status, answer, got, want)
	}
}

// Every key of a PATCH sent as null: refused for what can't be empty, "empty" for all the others.
func TestThingPatchTakesNullOnlyForWhatCanBeEmpty(t *testing.T) {
	registry := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	schema := registry.Schema(reflect.TypeFor[ThingPatch](), false, "")
	if len(schema.Properties) != 15 {
		t.Fatalf("ThingPatch has %d keys, want Python's 15", len(schema.Properties))
	}
	cantBeEmpty := []string{"fields", "name", "price_public", "visibility"}
	send := taking[ThingPatch](t)
	for _, key := range slices.Sorted(maps.Keys(schema.Properties)) {
		want := taken
		if slices.Contains(cantBeEmpty, key) {
			want = refused
		}
		status, answer, _ := send(fmt.Sprintf(`{%q: null}`, key))
		if status != want {
			t.Errorf("%s null: %d %s, want %d", key, status, answer, want)
		}
		if want == refused && !strings.Contains(answer, fmt.Sprintf(`"loc":["body",%q],"msg":"must not be null"`, key)) {
			t.Errorf("%s null: the answer doesn't say so: %s", key, answer)
		}
		// The document says the same
		if nullable := schema.Properties[key].Nullable; nullable != (want == taken) {
			t.Errorf("%s: nullable %v in the document", key, nullable)
		}
	}
}

func TestDisposeInRefusesNull(t *testing.T) {
	send := taking[DisposeIn](t)
	if status, answer, got := send(`{"disposed_on": "2026-10-30"}`); status != taken ||
		!reflect.DeepEqual(got, DisposeIn{DisposedOn: day(2026, 10, 30)}) {
		t.Errorf("%d %s, %+v", status, answer, got)
	}
	if status, answer, got := send(`{"disposed_on": "2026-10-30", "remove_manuals_and_photos": true}`); status != taken ||
		!got.RemoveManualsAndPhotos.Value {
		t.Errorf("%d %s, %+v", status, answer, got)
	}
	for _, body := range []string{
		`{}`, `{"disposed_on": null}`, `{"disposed_on": "30.10.2026"}`,
		`{"disposed_on": "2026-10-30", "remove_manuals_and_photos": null}`,
	} {
		if status, answer, _ := send(body); status != refused {
			t.Errorf("%s: %d %s", body, status, answer)
		}
	}
}

// The limits, each at its last allowed value and one over. Lengths count code points ("🔧" is one), a name's and a
// label's after trimming.
func TestLimitsOfAThing(t *testing.T) {
	send := taking[ThingIn](t)
	text := func(n int) string { return strings.Repeat("🔧", n) }
	with := func(key string, value any) string {
		body := map[string]any{"name": "Bohrer"}
		body[key] = value
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	field := func(label, value string) any { return []map[string]string{{"label": label, "value": value}} }
	fields := func(n int) any {
		return slices.Repeat([]map[string]string{{"label": "a", "value": ""}}, n)
	}
	for _, c := range []struct {
		what, key string
		value     any
		want      int
	}{
		{"1 and spaces", "name", "  a  ", taken},
		{"200 and spaces", "name", "  " + text(200) + "\n", taken},
		{"201", "name", text(201), refused},
		{"empty", "name", "", refused},
		{"only spaces", "name", " \t\n ", refused},
		{"null", "name", nil, refused},
		{"200", "manufacturer", text(200), taken},
		{"201", "manufacturer", text(201), refused},
		{"200", "model", text(200), taken},
		{"201", "model", text(201), refused},
		{"200", "shop", text(200), taken},
		{"201", "shop", text(201), refused},
		{"200", "location", text(200), taken},
		{"201", "location", text(201), refused},
		{"200 and a space, not trimmed", "location", text(200) + " ", refused},
		{"10000", "notes", text(10_000), taken},
		{"10001", "notes", text(10_001), refused},
		{"0", "price_cents", 0, taken},
		{"-1", "price_cents", -1, refused},
		{"half a cent", "price_cents", 1.5, refused},
		{"unknown", "visibility", "FAMILY", refused},
		{"label of 60 and spaces", "fields", field(" "+text(60)+" ", ""), taken},
		{"label of 61", "fields", field(text(61), ""), refused},
		{"blank label", "fields", field("  ", ""), refused},
		{"value of 500", "fields", field("a", text(500)), taken},
		{"value of 501", "fields", field("a", text(501)), refused},
		{"none", "fields", fields(0), taken},
		{"50", "fields", fields(50), taken},
		{"51", "fields", fields(51), refused},
	} {
		if status, answer, _ := send(with(c.key, c.value)); status != c.want {
			t.Errorf("%s, %s: %d %s, want %d", c.key, c.what, status, answer, c.want)
		}
	}
}

func TestANewThingNeedsAName(t *testing.T) {
	status, answer, _ := taking[ThingIn](t)(`{"shop": "Laden"}`)
	if status != refused || !strings.Contains(answer, `"loc":["body","name"]`) {
		t.Errorf("ThingIn: %d %s", status, answer)
	}
	status, answer, _ = taking[BudgetThingsIn](t)(`{"source": "asset", "id": "a1", "things": [{"name": "A"}, {}]}`)
	if status != refused || !strings.Contains(answer, `"loc":["body","things",1,"name"]`) {
		t.Errorf("BudgetThingsIn: %d %s", status, answer)
	}
}

func TestLimitsOfABudgetImport(t *testing.T) {
	send := taking[BudgetThingsIn](t)
	body := func(source, id string, things int) string {
		names := slices.Repeat([]string{`{"name": " Bohrer ", "budget_item_id": "i1"}`}, things)
		return fmt.Sprintf(`{"source": %q, "id": %q, "things": [%s]}`, source, id, strings.Join(names, ","))
	}
	for _, c := range []struct {
		source string
		id     int
		things int
		want   int
	}{
		{"transaction", 1, 1, taken},
		{"asset", 36, 20, taken},
		{"booking", 1, 1, refused},
		{"asset", 0, 1, refused},
		{"asset", 37, 1, refused},
		{"asset", 1, 0, refused},
		{"asset", 1, 21, refused},
	} {
		status, answer, got := send(body(c.source, strings.Repeat("ä", c.id), c.things))
		if status != c.want {
			t.Errorf("%+v: %d %s", c, status, answer)
		}
		if status != taken {
			continue
		}
		for _, th := range got.Things {
			if th.Name.Value != "Bohrer" || th.BudgetItemID == nil || *th.BudgetItemID != "i1" {
				t.Errorf("%+v: got %+v", c, th)
			}
		}
	}
	// The rules of a thing hold inside the list too, and the answer says where
	status, answer, _ := send(`{"source": "asset", "id": "a1", "things": [{"name": "A"}, {"name": "B", "fields": null}]}`)
	if status != refused || !strings.Contains(answer, `"loc":["body","things",1,"fields"]`) {
		t.Errorf("fields null: %d %s", status, answer)
	}
}

// extra="forbid" in Python. A key in other letters is an unknown key too, though Go's JSON would take it.
func TestUnknownKeysAreRefusedWherePythonRefusesThem(t *testing.T) {
	for what, send := range map[string]func() (int, string){
		"ThingPatch":      func() (int, string) { s, a, _ := taking[ThingPatch](t)(`{"nmae": "x"}`); return s, a },
		"ThingPatch Name": func() (int, string) { s, a, _ := taking[ThingPatch](t)(`{"Name": "x"}`); return s, a },
		"ThingIn":         func() (int, string) { s, a, _ := taking[ThingIn](t)(`{"name": "x", "colour": "x"}`); return s, a },
		"DisposeIn": func() (int, string) {
			s, a, _ := taking[DisposeIn](t)(`{"disposed_on": "2026-10-30", "why": "x"}`)
			return s, a
		},
		"AttachmentPatch": func() (int, string) {
			s, a, _ := taking[AttachmentPatch](t)(`{"kind": "PHOTO", "filename": "x"}`)
			return s, a
		},
		"BudgetThingIn": func() (int, string) {
			s, a, _ := taking[BudgetThingsIn](t)(`{"source": "asset", "id": "a", "things": [{"name": "x", "colour": "x"}]}`)
			return s, a
		},
		"BudgetThingsIn": func() (int, string) {
			s, a, _ := taking[BudgetThingsIn](t)(`{"source": "asset", "id": "a", "things": [{"name": "x"}], "colour": "x"}`)
			return s, a
		},
	} {
		if status, answer := send(); status != refused {
			t.Errorf("%s: %d %s", what, status, answer)
		}
	}
}

func TestRefusalsDontRepeatWhatWasSent(t *testing.T) {
	send := taking[ThingPatch](t)
	for _, body := range []string{
		`{"name": "` + strings.Repeat("geheim", 40) + `"}`,
		`{"shop": "` + strings.Repeat("geheim", 40) + `"}`,
		`{"visibility": "geheim"}`,
		`{"purchase_date": "geheim"}`,
		`{"price_cents": "geheim"}`,
		// Whole numbers as far as JSON goes, but none that fit
		`{"price_cents": 4711e30}`,
		`{"owner_id": 47110000000000000000000}`,
		`{"fields": [{"label": "` + strings.Repeat("geheim", 11) + `", "value": ""}]}`,
		`{"fields": "geheim"}`,
		`{"name": "geheim"`,
	} {
		status, answer, _ := send(body)
		if status != refused {
			t.Errorf("%s: %d %s", body, status, answer)
		}
		if strings.Contains(answer, "geheim") || strings.Contains(answer, "4711") {
			t.Errorf("%s: the answer repeats it: %s", body, answer)
		}
	}
}

// An enum's schema is a component of its own: its refusal has a text too, as all the others have.
func TestARefusedEnumValueSaysWhatIsAllowed(t *testing.T) {
	_, visibility, _ := taking[ThingPatch](t)(`{"visibility": "geheim"}`)
	_, kind, _ := taking[AttachmentPatch](t)(`{"kind": "geheim"}`)
	for what, c := range map[string]struct{ answer, allowed string }{
		"visibility": {visibility, "ALL, PARENTS, ONLY_ME"},
		"kind":       {kind, "PHOTO, MANUAL, RECEIPT, WARRANTY, OTHER"},
	} {
		var refusal struct {
			Detail []struct {
				Loc []string `json:"loc"`
				Msg string   `json:"msg"`
			} `json:"detail"`
		}
		if err := json.Unmarshal([]byte(c.answer), &refusal); err != nil || len(refusal.Detail) != 1 {
			t.Fatalf("%s: %v %s", what, err, c.answer)
		}
		entry := refusal.Detail[0]
		if !slices.Equal(entry.Loc, []string{"body", what}) || !strings.Contains(entry.Msg, c.allowed) {
			t.Errorf("%s: %s, want a message with %q", what, c.answer, c.allowed)
		}
	}
}

// The family of the tests: the parent Ada (1), the child Ben (2).
var (
	ada = q.User{ID: 1, Name: "Ada", Role: "PARENT", IsActive: true}
	ben = q.User{ID: 2, Name: "Ben", Role: "CHILD", IsActive: true}
)

func day(y int, m time.Month, d int) db.Date {
	return db.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC)}
}

func at(hour int) db.Time { return db.Time{Time: time.Date(2026, 12, 14, hour, 0, 0, 0, time.UTC)} }

func text(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

func number(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }

// gift is Ben's drill, a present from Ada with its price, receipt and booking; a second receipt and a photo are in
// the bin.
func gift() *store.Thing {
	owner := ben
	attachment := func(id, kind string, deleted bool) q.Attachment {
		a := q.Attachment{
			ID: id, ThingID: "t1", Kind: kind, Filename: id + ".pdf", ContentType: "application/pdf", Size: 5,
			UploadedBy: ada.ID, CreatedAt: at(9),
		}
		if deleted {
			a.DeletedAt = db.NullTime{V: at(10), Valid: true}
		}
		return a
	}
	return &store.Thing{
		Thing: q.Thing{
			ID: "t1", Name: "Bohrer", Manufacturer: text("Beispiel AG"), Notes: text(""), OwnerID: number(ben.ID),
			Visibility: "ALL", PurchaseDate: db.NullDate{V: day(2026, 10, 30), Valid: true},
			PriceCents: number(12900), PriceEnteredBy: number(ada.ID), CoverID: text("photo"),
			CreatedBy: ada.ID, CreatedAt: at(8), UpdatedAt: at(9), BudgetTransactionID: text("b1"),
		},
		Owner:  &owner,
		Fields: []q.ThingField{{ID: 1, ThingID: "t1", Label: "Seriennummer", Value: "SN-0042"}},
		Attachments: []q.Attachment{
			attachment("photo", "PHOTO", false), attachment("receipt", "RECEIPT", false),
			attachment("old-receipt", "RECEIPT", true), attachment("old-photo", "PHOTO", true),
		},
	}
}

func TestThingOutSendsTheThingToAParentAtHome(t *testing.T) {
	raw, err := json.Marshal(thingOut(auth.Viewer{User: ada}, gift()))
	if err != nil {
		t.Fatal(err)
	}
	file := func(id, kind string) string {
		return `{"id":"` + id + `","kind":"` + kind + `","filename":"` + id + `.pdf","content_type":"application/pdf",` +
			`"size":5,"has_thumbnail":false,"uploaded_by":1,"created_at":"2026-12-14T09:00:00"}`
	}
	want := `{"id":"t1","name":"Bohrer","manufacturer":"Beispiel AG","model":null,"shop":null,"location":null,` +
		`"notes":"","owner_id":2,"owner_name":"Ben","owner_removed":false,"visibility":"ALL",` +
		`"purchase_date":"2026-10-30","price_cents":12900,"price_entered_by":1,"price_public":false,` +
		`"price_hidden":false,"warranty_until":null,"disposed_on":null,"cover_id":"photo","created_by":1,` +
		`"created_at":"2026-12-14T08:00:00","updated_at":"2026-12-14T09:00:00",` +
		`"fields":[{"label":"Seriennummer","value":"SN-0042"}],` +
		`"attachments":[` + file("photo", "PHOTO") + `,` + file("receipt", "RECEIPT") + `],` +
		`"receipts_hidden":0,"budget_linked":true}`
	if string(raw) != want {
		t.Errorf("got  %s\nwant %s", raw, want)
	}
}

func TestThingOutLeavesOutWhatTheViewerMustNotSee(t *testing.T) {
	public := gift()
	public.PricePublic = true
	for _, c := range []struct {
		what           string
		viewer         auth.Viewer
		thing          *store.Thing
		receiptsHidden int
		budgetLinked   bool
	}{
		{"the child whose gift it is", auth.Viewer{User: ben}, gift(), 1, true},
		// From outside receipts don't exist: not even their number is told, and the switch changes nothing
		{"the child from outside", auth.Viewer{User: ben, Outside: true}, gift(), 0, false},
		{"the parent from outside", auth.Viewer{User: ada, Outside: true}, gift(), 0, false},
		{"the parent from outside, price public", auth.Viewer{User: ada, Outside: true}, public, 0, false},
	} {
		out := thingOut(c.viewer, c.thing)
		if out.PriceCents != nil || out.PriceEnteredBy != nil || out.PricePublic || !out.PriceHidden {
			t.Errorf("%s: price %v by %v, public %v, hidden %v", c.what, out.PriceCents, out.PriceEnteredBy,
				out.PricePublic, out.PriceHidden)
		}
		if len(out.Attachments) != 1 || out.Attachments[0].ID != "photo" {
			t.Errorf("%s: attachments %+v, want only the photo", c.what, out.Attachments)
		}
		if out.ReceiptsHidden != c.receiptsHidden {
			t.Errorf("%s: receipts_hidden %d, want %d", c.what, out.ReceiptsHidden, c.receiptsHidden)
		}
		if out.BudgetLinked != c.budgetLinked {
			t.Errorf("%s: budget_linked %v, want %v", c.what, out.BudgetLinked, c.budgetLinked)
		}
	}
}

func TestThingOutKnowsEveryBudgetLink(t *testing.T) {
	for name, link := range map[string]func(*store.Thing){
		"transaction": func(th *store.Thing) { th.BudgetTransactionID = text("b1") },
		"item":        func(th *store.Thing) { th.BudgetItemID = text("b1") },
		"asset":       func(th *store.Thing) { th.BudgetAssetID = text("b1") },
		"":            func(*store.Thing) {},
	} {
		th := gift()
		th.BudgetTransactionID = sql.NullString{}
		link(th)
		if got := thingOut(auth.Viewer{User: ada}, th).BudgetLinked; got != (name != "") {
			t.Errorf("linked by %q: budget_linked %v", name, got)
		}
	}
}

func TestThingOutSaysWhoseItIs(t *testing.T) {
	removed := gift()
	removed.Owner.IsActive = false
	if out := thingOut(auth.Viewer{User: ada}, removed); !out.OwnerRemoved || out.OwnerName == nil || *out.OwnerName != "Ben" {
		t.Errorf("an owner no longer in the hub: %v, removed %v", out.OwnerName, out.OwnerRemoved)
	}
	household := gift()
	household.Owner, household.OwnerID = nil, sql.NullInt64{}
	if out := thingOut(auth.Viewer{User: ada}, household); out.OwnerRemoved || out.OwnerName != nil || out.OwnerID != nil {
		t.Errorf("the Household's: %v %v, removed %v", out.OwnerID, out.OwnerName, out.OwnerRemoved)
	}
}

func TestThingSummaryHasNoPrice(t *testing.T) {
	raw, err := json.Marshal(thingSummary(gift()))
	want := `{"id":"t1","name":"Bohrer","manufacturer":"Beispiel AG","model":null,"owner_id":2,"owner_name":"Ben",` +
		`"visibility":"ALL","warranty_until":null,"disposed_on":null,"cover_id":"photo"}`
	if err != nil || string(raw) != want {
		t.Errorf("got  %s, %v\nwant %s", raw, err, want)
	}
}

// A list Python answers as [] is never null, however the route left it.
func TestEmptyListsAreNotNull(t *testing.T) {
	mux := http.NewServeMux()
	h := humago.New(mux, newConfig())
	plain := gift()
	plain.Fields, plain.Attachments = nil, nil
	for path, c := range map[string]struct {
		body any
		want []string
	}{
		"/thing":   {thingOut(auth.Viewer{User: ada}, plain), []string{`"fields":[]`, `"attachments":[]`}},
		"/home":    {HomeOut{}, []string{`{"ending_soon":[],"recent":[]}`}},
		"/bin":     {BinOut{}, []string{`{"things":[],"attachments":[]}`}},
		"/links":   {BudgetLinksOut{}, []string{`{"visible":[],"hidden":0}`}},
		"/preview": {BudgetPreview{}, []string{`"items":[]`, `"receipts":[]`, `"visible":[]`, `"date":null`}},
		"/import":  {BudgetThingsOut{}, []string{`{"things":[]}`}},
	} {
		huma.Register(h, huma.Operation{OperationID: path, Method: http.MethodGet, Path: path},
			func(context.Context, *struct{}) (*struct{ Body any }, error) { return &struct{ Body any }{c.body}, nil })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		for _, want := range c.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s lacks %s: %s", path, want, rec.Body)
			}
		}
	}
}

// What is in the bin is the thing's line (or the file) with two more keys beside it, not inside a key of its own.
func TestBinEntriesAreFlat(t *testing.T) {
	raw, err := json.Marshal(BinOut{
		Things: []BinThing{{ThingSummary: thingSummary(gift()), DeletedAt: Time(at(10)), PurgeOn: Time(at(11))}},
		Attachments: []BinAttachment{{
			AttachmentOut: attachmentOut(gift().Attachments[0]), ThingID: "t1", ThingName: "Bohrer",
			DeletedAt: Time(at(10)), PurgeOn: Time(at(11)),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"things":[{"id":"t1",`, `"cover_id":"photo","deleted_at":"2026-12-14T10:00:00","purge_on":"2026-12-14T11:00:00"}`,
		`"attachments":[{"id":"photo",`, `"created_at":"2026-12-14T09:00:00","thing_id":"t1","thing_name":"Bohrer",`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("lacks %s: %s", want, raw)
		}
	}
}
