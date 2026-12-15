// Package things: adding and changing things, and who may (spec "Who may change what"). Who sees what is package
// visibility's; the rules here only say no, the routes in package api stay thin.
//
// The order of the checks is the Python backend's: it decides which error is answered.
package things

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/attachments"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/ids"
	"github.com/frankandreas/family-inventory/backend/internal/opt"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/visibility"
)

// Field is a custom field ("Seriennummer": "SN-0042").
type Field struct{ Label, Value string }

// Changes is what was sent of a thing, its values checked: a key left out stays Set: false. Name, Visibility, PricePublic
// and Fields are never null.
type Changes struct {
	Name          opt.Of[string]
	Manufacturer  opt.Of[string]
	Model         opt.Of[string]
	Shop          opt.Of[string]
	Location      opt.Of[string]
	Notes         opt.Of[string]
	OwnerID       opt.Of[int64] // null: the Household
	Visibility    opt.Of[string]
	PurchaseDate  opt.Of[db.Date]
	PriceCents    opt.Of[int64]
	PricePublic   opt.Of[bool]
	WarrantyUntil opt.Of[db.Date]
	DisposedOn    opt.Of[db.Date]
	CoverID       opt.Of[string]  // null: no picture
	Fields        opt.Of[[]Field] // replaces the whole list
}

// BudgetLink is where a thing was bought in the family budget; the zero BudgetLink: not there.
type BudgetLink struct{ TransactionID, ItemID, AssetID *string }

func forbidden(code string) error { return apierr.New(http.StatusForbidden, code, nil) }

func refused(code string) error { return apierr.New(http.StatusBadRequest, code, nil) }

// GetVisible is the thing, if the viewer may see it. A hidden thing is "not found" like an absent one, never
// "forbidden": that would confirm it exists.
func GetVisible(ctx context.Context, tx q.DBTX, v auth.Viewer, id string) (*store.Thing, error) {
	t, err := store.Get(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if t == nil || !visibility.CanSee(v, t) {
		return nil, apierr.New(http.StatusNotFound, "thing_not_found", nil)
	}
	return t, nil
}

// CheckNew says whether the viewer may add the thing, without adding it. The changes it answers are the ones to
// insert: without a child's price switch that changes nothing.
func CheckNew(ctx context.Context, tx q.DBTX, v auth.Viewer, c Changes) (Changes, error) {
	owner := nullInt(c.OwnerID)
	if !v.IsParent() && (!owner.Valid || owner.Int64 != v.ID) {
		// A child adds only their own things (also Household is the parents')
		return c, forbidden("own_things_only")
	}
	// The one who adds the thing may enter its price, a child on their own thing too
	c, err := checkPrice(v, c, true, false)
	if err != nil {
		return c, err
	}
	if err := checkNewOwner(ctx, tx, owner); err != nil {
		return c, err
	}
	if err := checkPrivate(ctx, tx, owner, c.Visibility.Value); err != nil {
		return c, err
	}
	return c, checkCover(v, nil, c)
}

// Insert adds the thing as CheckNew left it; what wasn't sent gets its default: visible to all, the price's switch
// off, everything else empty.
func Insert(ctx context.Context, tx q.DBTX, v auth.Viewer, c Changes, link BudgetLink, now db.Time) (string, error) {
	row := q.Thing{
		ID: ids.New(), Visibility: "ALL", CreatedBy: v.ID, CreatedAt: now, UpdatedAt: now,
		BudgetTransactionID: nullText(link.TransactionID), BudgetItemID: nullText(link.ItemID),
		BudgetAssetID: nullText(link.AssetID),
	}
	apply(&row, v, c)
	if err := q.New(tx).InsertThing(ctx, q.InsertThingParams(row)); err != nil {
		return "", err
	}
	return row.ID, insertFields(ctx, tx, row.ID, c.Fields.Value)
}

// Update changes only what was sent. Whether the viewer sees the price is judged on the thing before the change.
// t stays as it was loaded.
func Update(ctx context.Context, tx q.DBTX, v auth.Viewer, t *store.Thing, c Changes, now db.Time) error {
	if !visibility.CanChange(v, t) {
		return forbidden("parents_only")
	}
	c, err := checkPrice(v, c, visibility.SeesPrice(v, t), t.PricePublic)
	if err != nil {
		return err
	}
	owner := t.OwnerID
	if c.OwnerID.Set && nullInt(c.OwnerID) != owner {
		if !v.IsParent() {
			return forbidden("parents_only")
		}
		owner = nullInt(c.OwnerID)
		if err := checkNewOwner(ctx, tx, owner); err != nil {
			return err
		}
	}
	seenBy := t.Visibility
	if c.Visibility.Set {
		seenBy = c.Visibility.Value
	}
	if err := checkPrivate(ctx, tx, owner, seenBy); err != nil {
		return err
	}
	if err := checkCover(v, t, c); err != nil {
		return err
	}

	row := t.Thing
	apply(&row, v, c)
	queries := q.New(tx)
	// Also when only the custom fields changed: the thing did
	if err := queries.UpdateThing(ctx, q.UpdateThingParams{
		Name: row.Name, Manufacturer: row.Manufacturer, Model: row.Model, Shop: row.Shop, Location: row.Location,
		Notes: row.Notes, OwnerID: row.OwnerID, Visibility: row.Visibility, PurchaseDate: row.PurchaseDate,
		PriceCents: row.PriceCents, PriceEnteredBy: row.PriceEnteredBy, PricePublic: row.PricePublic,
		WarrantyUntil: row.WarrantyUntil, DisposedOn: row.DisposedOn, CoverID: row.CoverID, UpdatedAt: now, ID: t.ID,
	}); err != nil {
		return err
	}
	if !c.Fields.Set {
		return nil
	}
	if err := queries.DeleteFieldsOfThing(ctx, t.ID); err != nil {
		return err
	}
	return insertFields(ctx, tx, t.ID, c.Fields.Value)
}

// Delete puts the thing into the bin; its files go with it (a deleted thing hides them, visibility.SeesAttachment).
func Delete(ctx context.Context, tx q.DBTX, v auth.Viewer, t *store.Thing, now db.Time) error {
	if !visibility.CanChange(v, t) {
		return forbidden("parents_only")
	}
	return q.New(tx).ThingToBin(ctx, q.ThingToBinParams{
		DeletedAt: db.NullTime{V: now, Valid: true}, UpdatedAt: now, ID: t.ID,
	})
}

// Dispose: gone from the household on a day; with removeFiles its photos and manuals go to the bin (receipts stay: they
// are the proof of purchase). Undone by a change of DisposedOn to null, which doesn't bring the files back.
// Each file gets a moment of its own, so the bin, the last deleted first, lists them in a fixed order.
func Dispose(
	ctx context.Context, tx q.DBTX, v auth.Viewer, t *store.Thing, on db.Date, removeFiles bool,
	now func() db.Time,
) error {
	if !visibility.CanChange(v, t) {
		return forbidden("parents_only")
	}
	for _, a := range t.Attachments {
		if !removeFiles || a.DeletedAt.Valid || a.Kind != "PHOTO" && a.Kind != "MANUAL" {
			continue
		}
		if err := attachments.ToBin(ctx, tx, a, t, now()); err != nil {
			return err
		}
	}
	return q.New(tx).DisposeThing(ctx, q.DisposeThingParams{
		DisposedOn: db.NullDate{V: on, Valid: true}, UpdatedAt: now(), ID: t.ID,
	})
}

// checkPrice: from outside never a price (spec); the switch is the parents'; and who doesn't see the price can't
// overwrite it, so a partial change by a child on a gift leaves price and who entered it as they were. publicNow is the
// switch as stored (a new thing: off). A child sending the switch as it is changes nothing, so that is no reason to
// refuse (the page's form sends the whole thing): it is taken out of the changes. From outside not even that: there the
// answer would tell the stored switch, which outside answers hide (issue #3), and the page never sends it from outside.
func checkPrice(v auth.Viewer, c Changes, sees, publicNow bool) (Changes, error) {
	if !v.IsParent() && !v.Outside && c.PricePublic.Value == publicNow {
		c.PricePublic = opt.Of[bool]{}
	}
	switch {
	case !c.PriceCents.Set && !c.PricePublic.Set:
		return c, nil
	case v.Outside:
		return c, forbidden("not_from_outside")
	case c.PricePublic.Set && !v.IsParent(), !sees:
		return c, forbidden("parents_only")
	}
	return c, nil
}

// person is the inventory's row of the id, nil when there is none.
func person(ctx context.Context, tx q.DBTX, id int64) (*q.User, error) {
	u, err := q.New(tx).UserByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// checkNewOwner: a thing goes to someone the hub lists (a removed person keeps what they own, but gets nothing new).
func checkNewOwner(ctx context.Context, tx q.DBTX, owner sql.NullInt64) error {
	if !owner.Valid {
		return nil
	}
	u, err := person(ctx, tx, owner.Int64)
	if err != nil {
		return err
	}
	if u == nil || !u.IsActive {
		return refused("owner_not_found")
	}
	return nil
}

func checkPrivate(ctx context.Context, tx q.DBTX, owner sql.NullInt64, seenBy string) error {
	if seenBy != "ONLY_ME" {
		return nil
	}
	if !owner.Valid {
		// Nobody would be left to see a Household thing that is only the owner's
		return refused("household_not_private")
	}
	u, err := person(ctx, tx, owner.Int64)
	if err != nil {
		return err
	}
	if u != nil && !u.IsActive {
		// A removed person's Only me things became Parents so nothing stays invisible for ever (package people);
		// setting one back would hide it from everyone until the person returns
		return refused("owner_removed")
	}
	return nil
}

// checkCover: the cover is one of the thing's own photos (a picture: with a thumbnail) the viewer sees; null takes it
// away. A new thing has no attachments yet (t nil), so nothing can be its cover.
func checkCover(v auth.Viewer, t *store.Thing, c Changes) error {
	if !c.CoverID.Set || c.CoverID.Null {
		return nil
	}
	if t != nil && slices.ContainsFunc(t.Attachments, func(a q.Attachment) bool {
		return a.ID == c.CoverID.Value && a.Kind == "PHOTO" && a.HasThumbnail && visibility.SeesAttachment(v, t, a)
	}) {
		return nil
	}
	return refused("cover_not_a_photo")
}

// apply puts what was sent into the thing's row; the custom fields have rows of their own.
func apply(row *q.Thing, v auth.Viewer, c Changes) {
	if c.Name.Set {
		row.Name = c.Name.Value
	}
	setText(&row.Manufacturer, c.Manufacturer)
	setText(&row.Model, c.Model)
	setText(&row.Shop, c.Shop)
	setText(&row.Location, c.Location)
	setText(&row.Notes, c.Notes)
	setText(&row.CoverID, c.CoverID)
	setDate(&row.PurchaseDate, c.PurchaseDate)
	setDate(&row.WarrantyUntil, c.WarrantyUntil)
	setDate(&row.DisposedOn, c.DisposedOn)
	if c.OwnerID.Set {
		row.OwnerID = nullInt(c.OwnerID)
	}
	if c.Visibility.Set {
		row.Visibility = c.Visibility.Value
	}
	if c.PriceCents.Set {
		row.PriceCents = nullInt(c.PriceCents)
		// Whoever entered the price always sees it (spec)
		row.PriceEnteredBy = sql.NullInt64{}
		if row.PriceCents.Valid {
			row.PriceEnteredBy = sql.NullInt64{Int64: v.ID, Valid: true}
		}
	}
	if c.PricePublic.Set {
		row.PricePublic = c.PricePublic.Value
	}
}

func setText(column *sql.NullString, sent opt.Of[string]) {
	if sent.Set {
		*column = sql.NullString{String: sent.Value, Valid: !sent.Null}
	}
}

func setDate(column *db.NullDate, sent opt.Of[db.Date]) {
	if sent.Set {
		*column = db.NullDate{V: sent.Value, Valid: !sent.Null}
	}
}

func insertFields(ctx context.Context, tx q.DBTX, thingID string, fields []Field) error {
	queries := q.New(tx)
	for i, f := range fields {
		if err := queries.InsertThingField(ctx, q.InsertThingFieldParams{
			ThingID: thingID, Position: int64(i), Label: f.Label, Value: f.Value,
		}); err != nil {
			return err
		}
	}
	return nil
}

// nullInt is NULL for what wasn't sent, or sent as null.
func nullInt(sent opt.Of[int64]) sql.NullInt64 {
	return sql.NullInt64{Int64: sent.Value, Valid: sent.Set && !sent.Null}
}

func nullText(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}
