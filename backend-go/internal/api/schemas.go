package api

// The API's request and response types, under the names the OpenAPI document gives them: the frontend's types are
// generated from it (scripts/compare-api-types.sh holds the two against each other). What goes into the answers is
// decided in out.go.
//
// How a Pydantic field reads here:
//   - `X`:                     a required field: `json:"x"`
//   - `X | None` (no default): required and nullable: `json:"x" nullable:"true"` on a pointer
//   - `X | None = None`:       an opt.Of where "not sent" and null differ: `json:"x,omitzero" nullable:"true"`;
//     a pointer with the same tags where they don't
//   - `x: X = default`:        an opt.Of without the nullable tag: `json:"x,omitzero"`. withDefaults puts the default in
//     the document; whoever reads the Of applies it. Null is refused by the type's Resolve
//
// Response fields are never omitempty: what Python always sends (even null) Go always sends. A nil list is sent as []
// (emptyLists in api.go).

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/validation"

	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/opt"
)

// The limits of what is sent. Lengths count code points.
const (
	maxName         = 200 // after trimming, and at least one
	maxShortText    = 200 // manufacturer, model, shop, location
	maxNotes        = 10_000
	maxFields       = 50
	maxFieldLabel   = 60 // after trimming, and at least one
	maxFieldValue   = 500
	maxBudgetThings = 20
	maxBudgetID     = 36
)

func init() {
	// A key in other letters ("Name") is an unknown key to Huma's validation, as in Python, so the strictTypes refuse
	// it. The other types let unknown keys through, and Go's JSON then still takes such a key for the property: a
	// custom field sent with both "value" and "Value" gets the later one
	huma.ValidateStrictCasing = true
}

// Enums with a component of their own in the document (the others are written out in the field, `enum:"…"`).

type (
	UserRole       string
	Visibility     string
	AttachmentKind string
)

func (UserRole) Schema(r huma.Registry) *huma.Schema {
	return enumSchema(r, "UserRole", "PARENT", "CHILD")
}

func (Visibility) Schema(r huma.Registry) *huma.Schema {
	return enumSchema(r, "Visibility", "ALL", "PARENTS", "ONLY_ME")
}

func (AttachmentKind) Schema(r huma.Registry) *huma.Schema {
	return enumSchema(r, "AttachmentKind", "PHOTO", "MANUAL", "RECEIPT", "WARRANTY", "OTHER")
}

func enumSchema(r huma.Registry, name string, values ...string) *huma.Schema {
	if _, ok := r.Map()[name]; !ok {
		enum := make([]any, len(values))
		for i, v := range values {
			enum[i] = v
		}
		s := &huma.Schema{Type: "string", Enum: enum}
		// Huma does this for the schemas it makes, not for one put into the registry: a refusal would have no text
		s.PrecomputeMessages()
		r.Map()[name] = s
	}
	return &huma.Schema{Ref: "#/components/schemas/" + name}
}

// Time is a datetime of an answer as FastAPI writes it: naive UTC, ISO 8601, the microseconds only when there are some.
type Time struct{ time.Time }

func (t Time) MarshalJSON() ([]byte, error) {
	utc := t.UTC().Truncate(time.Microsecond)
	layout := "2006-01-02T15:04:05"
	if utc.Nanosecond() != 0 {
		layout += ".000000"
	}
	return json.Marshal(utc.Format(layout))
}

func (Time) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Format: "date-time"}
}

// withDefaults has the document say the defaults of the named properties.
func withDefaults(s *huma.Schema, defaults map[string]any) *huma.Schema {
	for name, value := range defaults {
		s.Properties[name].Default = value
	}
	return s
}

// refuseNull is the refusal of a key sent as null that can't be empty; nil when it wasn't.
func refuseNull(prefix *huma.PathBuffer, key string, null bool) []error {
	if !null {
		return nil
	}
	return []error{&huma.ErrorDetail{Location: prefix.With(key), Message: "must not be null"}}
}

// trim trims *s as Pydantic's strip_whitespace does, and refuses it when nothing is left or it is longer than max then.
// The document can't say this limit: Huma would count the spaces too.
func trim(prefix *huma.PathBuffer, key string, s *string, max int) []error {
	*s = strings.TrimSpace(*s)
	switch n := utf8.RuneCountInString(*s); {
	case n < 1:
		return []error{&huma.ErrorDetail{Location: prefix.With(key), Message: fmt.Sprintf(validation.MsgExpectedMinLength, 1)}}
	case n > max:
		return []error{&huma.ErrorDetail{Location: prefix.With(key), Message: fmt.Sprintf(validation.MsgExpectedMaxLength, max)}}
	}
	return nil
}

// Users

type MeOut struct {
	ID   int64    `json:"id"`
	Name string   `json:"name"`
	Role UserRole `json:"role"`
	// The language the person sees: their own choice in the hub, or the default language
	Language string `json:"language" enum:"de,en"`
	// The person's look from the family hub (family-hub-theme); the page shows the default for one it doesn't know
	Theme string `json:"theme"`
	// Through the Cloudflare tunnel: no prices, receipts or budget links (spec); the page hides them too
	Outside bool `json:"outside"`
}

// PersonOut is what the owner picker needs of a person.
type PersonOut struct {
	ID   int64    `json:"id"`
	Name string   `json:"name"`
	Role UserRole `json:"role"`
}

type ConfigOut struct {
	HubPublicURL    string `json:"hub_public_url"`
	LogoutURL       string `json:"logout_url"`
	DefaultLanguage string `json:"default_language" enum:"de,en"`
}

// Things

// FieldIn is a custom field ("Seriennummer": "SN-0042"). Its label is trimmed and checked by the ThingPatch it is in.
type FieldIn struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func (FieldIn) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Properties["value"].MaxLength = new(maxFieldValue)
	return s
}

// ThingPatch is a change: only the keys sent change. Fields, when sent, replaces the whole list.
type ThingPatch struct {
	Name          opt.Of[string]     `json:"name,omitzero"`
	Manufacturer  opt.Of[string]     `json:"manufacturer,omitzero" nullable:"true"`
	Model         opt.Of[string]     `json:"model,omitzero" nullable:"true"`
	Shop          opt.Of[string]     `json:"shop,omitzero" nullable:"true"`
	Location      opt.Of[string]     `json:"location,omitzero" nullable:"true"`
	Notes         opt.Of[string]     `json:"notes,omitzero" nullable:"true"`
	OwnerID       opt.Of[int64]      `json:"owner_id,omitzero" nullable:"true"`
	Visibility    opt.Of[Visibility] `json:"visibility,omitzero"`
	PurchaseDate  opt.Of[db.Date]    `json:"purchase_date,omitzero" nullable:"true"`
	PriceCents    opt.Of[int64]      `json:"price_cents,omitzero" nullable:"true"`
	PricePublic   opt.Of[bool]       `json:"price_public,omitzero"`
	WarrantyUntil opt.Of[db.Date]    `json:"warranty_until,omitzero" nullable:"true"`
	DisposedOn    opt.Of[db.Date]    `json:"disposed_on,omitzero" nullable:"true"`
	// One of the thing's photos; null: no picture
	CoverID opt.Of[string]    `json:"cover_id,omitzero" nullable:"true"`
	Fields  opt.Of[[]FieldIn] `json:"fields,omitzero"`
}

func (ThingPatch) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	for _, key := range []string{"manufacturer", "model", "shop", "location"} {
		s.Properties[key].MaxLength = new(maxShortText)
	}
	s.Properties["notes"].MaxLength = new(maxNotes)
	s.Properties["price_cents"].Minimum = new(0.0)
	s.Properties["fields"].MaxItems = new(maxFields)
	return withDefaults(s, map[string]any{"visibility": "ALL", "price_public": false, "fields": []any{}})
}

// Resolve (Huma calls it for every request) does what the schema can't: it trims the name and the labels, and refuses
// null for the keys that can't be empty. ThingIn and BudgetThingIn have it from here.
func (p *ThingPatch) Resolve(_ huma.Context, prefix *huma.PathBuffer) []error {
	errs := refuseNull(prefix, "name", p.Name.Null)
	if p.Name.Set && !p.Name.Null {
		errs = append(errs, trim(prefix, "name", &p.Name.Value, maxName)...)
	}
	errs = append(errs, refuseNull(prefix, "visibility", p.Visibility.Null)...)
	errs = append(errs, refuseNull(prefix, "price_public", p.PricePublic.Null)...)
	errs = append(errs, refuseNull(prefix, "fields", p.Fields.Null)...)
	for i := range p.Fields.Value {
		key := fmt.Sprintf("fields[%d].label", i)
		errs = append(errs, trim(prefix, key, &p.Fields.Value[i].Label, maxFieldLabel)...)
	}
	return errs
}

// ThingIn is a new thing: a name; everything else may be left out (then Household, visible to all).
type ThingIn struct{ ThingPatch }

func (ThingIn) TransformSchema(r huma.Registry, s *huma.Schema) *huma.Schema {
	s = ThingPatch{}.TransformSchema(r, s)
	s.Required = append(s.Required, "name")
	return s
}

type DisposeIn struct {
	DisposedOn             db.Date      `json:"disposed_on"`
	RemoveManualsAndPhotos opt.Of[bool] `json:"remove_manuals_and_photos,omitzero"`
}

func (DisposeIn) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	return withDefaults(s, map[string]any{"remove_manuals_and_photos": false})
}

func (d *DisposeIn) Resolve(_ huma.Context, prefix *huma.PathBuffer) []error {
	return refuseNull(prefix, "remove_manuals_and_photos", d.RemoveManualsAndPhotos.Null)
}

type FieldOut struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type AttachmentOut struct {
	ID   string         `json:"id"`
	Kind AttachmentKind `json:"kind"`
	// The uploaded name, only shown; the file is fetched by the id
	Filename     string `json:"filename"`
	ContentType  string `json:"content_type"`
	Size         int64  `json:"size"`
	HasThumbnail bool   `json:"has_thumbnail"`
	UploadedBy   int64  `json:"uploaded_by"`
	CreatedAt    Time   `json:"created_at"`
}

type AttachmentPatch struct {
	Kind AttachmentKind `json:"kind"`
}

// Body_add_attachment_api_things__thing_id__attachments_post is the form of the upload route (named as FastAPI names
// it). Only the document uses it.
//
//nolint:revive,staticcheck // the name is the document's
type Body_add_attachment_api_things__thing_id__attachments_post struct {
	Kind AttachmentKind `json:"kind"`
	File string         `json:"file" format:"binary"`
}

type ThingOut struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Manufacturer *string `json:"manufacturer" nullable:"true"`
	Model        *string `json:"model" nullable:"true"`
	Shop         *string `json:"shop" nullable:"true"`
	Location     *string `json:"location" nullable:"true"`
	Notes        *string `json:"notes" nullable:"true"`
	OwnerID      *int64  `json:"owner_id" nullable:"true"`
	OwnerName    *string `json:"owner_name" nullable:"true"`
	// The owner is no longer in the hub: the page shows "(entfernt)"
	OwnerRemoved bool       `json:"owner_removed"`
	Visibility   Visibility `json:"visibility"`
	PurchaseDate *db.Date   `json:"purchase_date" nullable:"true"`
	// null, null, false when PriceHidden: left out of the answer, not just hidden in the page
	PriceCents     *int64     `json:"price_cents" nullable:"true"`
	PriceEnteredBy *int64     `json:"price_entered_by" nullable:"true"`
	PricePublic    bool       `json:"price_public"`
	PriceHidden    bool       `json:"price_hidden"`
	WarrantyUntil  *db.Date   `json:"warranty_until" nullable:"true"`
	DisposedOn     *db.Date   `json:"disposed_on" nullable:"true"`
	CoverID        *string    `json:"cover_id" nullable:"true"`
	CreatedBy      int64      `json:"created_by"`
	CreatedAt      Time       `json:"created_at"`
	UpdatedAt      Time       `json:"updated_at"`
	Fields         []FieldOut `json:"fields"`
	// Only those the viewer sees (visibility.SeesAttachment): a receipt left out isn't in the answer at all
	Attachments []AttachmentOut `json:"attachments"`
	// How many receipts were left out, so the page can say "1 Beleg nur für Eltern"; from outside always 0, receipts
	// don't exist there
	ReceiptsHidden int `json:"receipts_hidden"`
	// Bought with a booking of the budget, and the viewer is at home (outside: never a budget link)
	BudgetLinked bool `json:"budget_linked"`
}

// ThingSummary is a line in a list: no price, so a list can't leak one.
type ThingSummary struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Manufacturer  *string    `json:"manufacturer" nullable:"true"`
	Model         *string    `json:"model" nullable:"true"`
	OwnerID       *int64     `json:"owner_id" nullable:"true"`
	OwnerName     *string    `json:"owner_name" nullable:"true"`
	Visibility    Visibility `json:"visibility"`
	WarrantyUntil *db.Date   `json:"warranty_until" nullable:"true"`
	DisposedOn    *db.Date   `json:"disposed_on" nullable:"true"`
	CoverID       *string    `json:"cover_id" nullable:"true"`
}

type HomeOut struct {
	EndingSoon []ThingSummary `json:"ending_soon"`
	Recent     []ThingSummary `json:"recent"`
}

// The bin

type BinThing struct {
	ThingSummary
	DeletedAt Time `json:"deleted_at"`
	PurgeOn   Time `json:"purge_on"`
}

type BinAttachment struct {
	AttachmentOut
	ThingID   string `json:"thing_id"`
	ThingName string `json:"thing_name"`
	DeletedAt Time   `json:"deleted_at"`
	PurgeOn   Time   `json:"purge_on"`
}

type BinOut struct {
	Things      []BinThing      `json:"things"`
	Attachments []BinAttachment `json:"attachments"`
}

// The budget

type BudgetLinkThing struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// BudgetLinkOut says where a thing's booking is in the budget (the browser's address).
type BudgetLinkOut struct {
	URL string `json:"url"`
}

// BudgetLinksOut is the things a booking became, as far as the viewer sees them; the others are only counted.
type BudgetLinksOut struct {
	Visible []BudgetLinkThing `json:"visible"`
	Hidden  int               `json:"hidden"`
}

// BudgetPreviewItem is a line of the booking's receipt.
type BudgetPreviewItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	AmountCents int64  `json:"amount_cents"`
	// The inventory's person the budget names for the line, if the hub still lists them here
	SuggestedOwnerID *int64 `json:"suggested_owner_id" nullable:"true"`
	// A discount or a deposit (zero or negative) is no thing to make
	Pickable bool `json:"pickable"`
}

type BudgetReceipt struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	// false: not a picture or a PDF (an e-mail): listed, not copied
	Copied bool `json:"copied"`
}

// BudgetPreview is a booking or an investment of the budget, as the page offers it for new things.
type BudgetPreview struct {
	Source           string              `json:"source" enum:"transaction,asset"`
	ID               string              `json:"id"`
	TransactionID    *string             `json:"transaction_id" nullable:"true"`
	AssetID          *string             `json:"asset_id" nullable:"true"`
	Date             *db.Date            `json:"date" nullable:"true"`
	Text             string              `json:"text"`
	AmountCents      *int64              `json:"amount_cents" nullable:"true"`
	SuggestedOwnerID *int64              `json:"suggested_owner_id" nullable:"true"`
	Items            []BudgetPreviewItem `json:"items"`
	Receipts         []BudgetReceipt     `json:"receipts"`
	// The things it already became: those the viewer sees, the others only counted
	Links BudgetLinksOut `json:"links"`
}

type BudgetThingIn struct {
	ThingIn
	// The line of the booking it was bought as; one that isn't (any more) on the booking is ignored
	BudgetItemID *string `json:"budget_item_id,omitzero" nullable:"true"`
}

type BudgetThingsIn struct {
	Source string          `json:"source" enum:"transaction,asset"`
	ID     string          `json:"id"`
	Things []BudgetThingIn `json:"things"`
}

func (BudgetThingsIn) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Properties["id"].MinLength, s.Properties["id"].MaxLength = new(1), new(maxBudgetID)
	s.Properties["things"].MinItems, s.Properties["things"].MaxItems = new(1), new(maxBudgetThings)
	return s
}

type BudgetThingsOut struct {
	Things []ThingOut `json:"things"`
}

// documented lists the types whose routes are not here yet (with those inside them), so the whole API's types can be held
// against the frontend's. A type leaves the list with its route.
var documented = []reflect.Type{
	reflect.TypeFor[AttachmentPatch](),
	reflect.TypeFor[Body_add_attachment_api_things__thing_id__attachments_post](), reflect.TypeFor[BinOut](),
	reflect.TypeFor[BudgetLinkOut](), reflect.TypeFor[BudgetPreview](), reflect.TypeFor[BudgetThingsIn](),
	reflect.TypeFor[BudgetThingsOut](),
}

// registerSchemas brings the documented types into the document. Huma leaves out a schema that nothing in the document
// refers to, so an extension refers to them.
func registerSchemas(doc *huma.OpenAPI) {
	refs := make([]*huma.Schema, len(documented))
	for i, t := range documented {
		refs[i] = doc.Components.Schemas.Schema(t, true, "")
	}
	if doc.Extensions == nil {
		doc.Extensions = map[string]any{}
	}
	doc.Extensions["x-types-without-route"] = refs
}
