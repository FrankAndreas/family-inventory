// Package visibility holds who sees which thing and its price (spec "Who sees what"). Every rule about seeing lives
// here, once in Go (for one thing at hand) and once in SQL (the query VisibleThings, for lists); a test keeps the two
// the same.
//
//   - ALL: everyone; PARENTS: the parents and the owner; ONLY_ME: the owner only (a child may hide from the parents).
//   - The price: parents, whoever entered it (or added the thing, while nobody entered one), or everyone who sees the
//     thing when the switch price_public is on; never from outside (through the Cloudflare tunnel), whatever the
//     switch says.
//   - Attachments: whoever sees the thing sees its photos, manuals and others; the receipts (RECEIPT, WARRANTY) follow
//     the price's rule, except that they go to whoever uploaded them (not whoever entered the price).
//   - Things and attachments in the bin are seen only through the bin.
package visibility

import (
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/store"
)

func owns(v auth.Viewer, t *store.Thing) bool { return t.OwnerID.Valid && t.OwnerID.Int64 == v.ID }

// CanSee: the thing is not in the bin and its visibility lets the viewer see it.
func CanSee(v auth.Viewer, t *store.Thing) bool {
	if t.DeletedAt.Valid {
		return false
	}
	switch t.Visibility {
	case "ALL":
		return true
	case "PARENTS":
		return v.IsParent() || owns(v, t)
	default: // ONLY_ME
		return owns(v, t)
	}
}

// CanChange: parents change everything they see; a child their own things, also those a parent added for them.
func CanChange(v auth.Viewer, t *store.Thing) bool {
	return CanSee(v, t) && (v.IsParent() || owns(v, t))
}

// SeesPrice: also whoever added the thing while nobody else entered its price: a child can add the price of their own
// thing later, and clearing it doesn't lock them out; a parent's price (a gift) stays hidden.
func SeesPrice(v auth.Viewer, t *store.Thing) bool {
	enteredByViewer := t.PriceEnteredBy.Valid && t.PriceEnteredBy.Int64 == v.ID
	addedByViewer := t.CreatedBy == v.ID && !t.PriceEnteredBy.Valid
	return !v.Outside && CanSee(v, t) && (v.IsParent() || t.PricePublic || enteredByViewer || addedByViewer)
}

// SeesReceipt is the receipts' rule apart from deletion, so the bin can ask whether someone could see one if it
// weren't in it.
func SeesReceipt(v auth.Viewer, t *store.Thing, a q.Attachment) bool {
	return !v.Outside && (v.IsParent() || t.PricePublic || a.UploadedBy == v.ID)
}

// SeesAttachment: seeing the thing is not enough for a receipt: parents, whoever uploaded it, or the family with the
// switch on; never from outside, whatever the switch says. An attachment of another thing is never seen.
func SeesAttachment(v auth.Viewer, t *store.Thing, a q.Attachment) bool {
	if a.ThingID != t.ID || a.DeletedAt.Valid || !CanSee(v, t) {
		return false
	}
	if !store.IsReceipt(a) {
		return true
	}
	return SeesReceipt(v, t, a)
}
