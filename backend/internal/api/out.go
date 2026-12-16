package api

// What goes out of the stored things.

import (
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/bin"
	"github.com/frankandreas/family-inventory/backend/internal/budgetimport"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/visibility"
)

// orNull is a nullable column's value as the answer has it: nil for NULL.
func orNull[T any](value T, valid bool) *T {
	if !valid {
		return nil
	}
	return &value
}

// thingOut is the thing as the viewer may see it: the only place that decides what goes out.
func thingOut(v auth.Viewer, t *store.Thing) ThingOut {
	out := ThingOut{
		ID:            t.ID,
		Name:          t.Name,
		Manufacturer:  orNull(t.Manufacturer.String, t.Manufacturer.Valid),
		Model:         orNull(t.Model.String, t.Model.Valid),
		Shop:          orNull(t.Shop.String, t.Shop.Valid),
		Location:      orNull(t.Location.String, t.Location.Valid),
		Notes:         orNull(t.Notes.String, t.Notes.Valid),
		OwnerID:       orNull(t.OwnerID.Int64, t.OwnerID.Valid),
		OwnerName:     ownerName(t),
		OwnerRemoved:  t.Owner != nil && !t.Owner.IsActive,
		Visibility:    Visibility(t.Visibility),
		PurchaseDate:  orNull(t.PurchaseDate.V, t.PurchaseDate.Valid),
		PriceHidden:   !visibility.SeesPrice(v, t),
		WarrantyUntil: orNull(t.WarrantyUntil.V, t.WarrantyUntil.Valid),
		DisposedOn:    orNull(t.DisposedOn.V, t.DisposedOn.Valid),
		CoverID:       orNull(t.CoverID.String, t.CoverID.Valid),
		CreatedBy:     t.CreatedBy,
		CreatedAt:     Time(t.CreatedAt),
		UpdatedAt:     Time(t.UpdatedAt),
	}
	if !out.PriceHidden {
		out.PriceCents = orNull(t.PriceCents.Int64, t.PriceCents.Valid)
		out.PriceEnteredBy = orNull(t.PriceEnteredBy.Int64, t.PriceEnteredBy.Valid)
		out.PricePublic = t.PricePublic
	}
	for _, f := range t.Fields {
		out.Fields = append(out.Fields, FieldOut{Label: f.Label, Value: f.Value})
	}
	for _, a := range t.Attachments {
		switch {
		case a.DeletedAt.Valid: // in the bin
		case visibility.SeesAttachment(v, t, a):
			out.Attachments = append(out.Attachments, attachmentOut(a))
		case !v.Outside:
			out.ReceiptsHidden++
		}
	}
	if !v.Outside {
		out.BudgetLinked = t.BudgetTransactionID.String != "" || t.BudgetItemID.String != "" || t.BudgetAssetID.String != ""
	}
	return out
}

func thingSummary(t *store.Thing) ThingSummary {
	return ThingSummary{
		ID:            t.ID,
		Name:          t.Name,
		Manufacturer:  orNull(t.Manufacturer.String, t.Manufacturer.Valid),
		Model:         orNull(t.Model.String, t.Model.Valid),
		OwnerID:       orNull(t.OwnerID.Int64, t.OwnerID.Valid),
		OwnerName:     ownerName(t),
		Visibility:    Visibility(t.Visibility),
		WarrantyUntil: orNull(t.WarrantyUntil.V, t.WarrantyUntil.Valid),
		DisposedOn:    orNull(t.DisposedOn.V, t.DisposedOn.Valid),
		CoverID:       orNull(t.CoverID.String, t.CoverID.Valid),
	}
}

func ownerName(t *store.Thing) *string {
	if t.Owner == nil {
		return nil
	}
	return &t.Owner.Name
}

func attachmentOut(a q.Attachment) AttachmentOut {
	return AttachmentOut{
		ID:           a.ID,
		Kind:         AttachmentKind(a.Kind),
		Filename:     a.Filename,
		ContentType:  a.ContentType,
		Size:         a.Size,
		HasThumbnail: a.HasThumbnail,
		UploadedBy:   a.UploadedBy,
		CreatedAt:    Time(a.CreatedAt),
	}
}

func binOut(things []*store.Thing, attachments []bin.Binned) BinOut {
	var out BinOut
	for _, t := range things {
		out.Things = append(out.Things, BinThing{
			ThingSummary: thingSummary(t), DeletedAt: Time(t.DeletedAt.V), PurgeOn: Time(bin.PurgeOn(t.DeletedAt.V)),
		})
	}
	for _, a := range attachments {
		out.Attachments = append(out.Attachments, BinAttachment{
			AttachmentOut: attachmentOut(a.Attachment), ThingID: a.ThingID, ThingName: a.ThingName,
			DeletedAt: Time(a.DeletedAt.V), PurgeOn: Time(bin.PurgeOn(a.DeletedAt.V)),
		})
	}
	return out
}

func budgetLinksOut(visible []*store.Thing, hidden int) BudgetLinksOut {
	out := BudgetLinksOut{Hidden: hidden}
	for _, t := range visible {
		out.Visible = append(out.Visible, BudgetLinkThing{ID: t.ID, Name: t.Name})
	}
	return out
}

func budgetPreviewOut(p budgetimport.PreviewData) BudgetPreview {
	out := BudgetPreview{
		Source: p.Source, ID: p.ID, TransactionID: p.TransactionID, AssetID: p.AssetID, Date: p.Date, Text: p.Text,
		AmountCents: p.AmountCents, SuggestedOwnerID: p.SuggestedOwnerID, Links: budgetLinksOut(p.Visible, p.Hidden),
	}
	for _, item := range p.Items {
		out.Items = append(out.Items, BudgetPreviewItem(item))
	}
	for _, receipt := range p.Receipts {
		out.Receipts = append(out.Receipts, BudgetReceipt(receipt))
	}
	return out
}
