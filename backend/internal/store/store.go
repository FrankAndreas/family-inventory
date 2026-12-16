// Package store loads things as they are stored: a thing with its fields, attachments and owner, one thing or the
// lists the visibility rule lets a viewer see. It is also where a transaction is opened.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
)

// Thing is a stored thing with what belongs to it.
type Thing struct {
	q.Thing
	Owner       *q.User        // nil: the Household
	Fields      []q.ThingField // by position
	Attachments []q.Attachment // by created_at, then rowid; also those in the bin
}

// Get is the thing of the id, nil when there is none.
func Get(ctx context.Context, tx q.DBTX, id string) (*Thing, error) {
	queries := q.New(tx)
	row, err := queries.ThingByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	things, err := load(ctx, queries, []q.Thing{row})
	if err != nil {
		return nil, err
	}
	return things[0], nil
}

// Visible is the things the viewer sees (deleted: those in the bin that they would see if they weren't), by created_at,
// then id. The rule is the query VisibleThings; visibility.CanSee says the same for a thing at hand.
func Visible(ctx context.Context, tx q.DBTX, v auth.Viewer, deleted bool) ([]*Thing, error) {
	queries := q.New(tx)
	rows, err := queries.VisibleThings(ctx, q.VisibleThingsParams{
		Deleted:  flag(deleted),
		IsParent: flag(v.IsParent()),
		ViewerID: v.ID,
	})
	if err != nil {
		return nil, err
	}
	return load(ctx, queries, rows)
}

// OfPurchase is the things bought with the booking or the investment of the budget (empty: none), outside the bin, also
// those the viewer doesn't see: budgetimport.Lookup only counts them.
func OfPurchase(ctx context.Context, tx q.DBTX, transaction, asset string) ([]*Thing, error) {
	queries := q.New(tx)
	rows, err := queries.ThingsOfPurchase(ctx, q.ThingsOfPurchaseParams{TransactionID: transaction, AssetID: asset})
	if err != nil {
		return nil, err
	}
	return load(ctx, queries, rows)
}

// OfAttachment is the attachment of the id and its thing; nil, nil when there is none.
func OfAttachment(ctx context.Context, tx q.DBTX, id string) (*q.Attachment, *Thing, error) {
	a, err := q.New(tx).AttachmentByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	th, err := Get(ctx, tx, a.ThingID)
	if err != nil {
		return nil, nil, err
	}
	if th == nil {
		return nil, nil, fmt.Errorf("store: attachment %s belongs to the missing thing %s", a.ID, a.ThingID)
	}
	return &a, th, nil
}

// InTx runs fn in a transaction: committed when fn returns nil, rolled back when it returns an error or panics (the
// panic goes on). There is one database connection: inside fn use the tx, never the *sql.DB, which would wait for
// the connection the transaction holds. When ctx ends before the commit, the error is ctx's.
func InTx(ctx context.Context, conn *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = tx.Rollback()
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	done = true
	err = tx.Commit()
	if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		// database/sql has rolled back already because ctx ended, and says only that the transaction is over
		return ctx.Err()
	}
	return err
}

// IsReceipt tells the receipts (RECEIPT, WARRANTY) from the other kinds of file: they follow the price's rule.
func IsReceipt(a q.Attachment) bool { return a.Kind == "RECEIPT" || a.Kind == "WARRANTY" }

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// load adds fields, attachments and owners to the rows: three queries however many things there are, none for none.
func load(ctx context.Context, queries *q.Queries, rows []q.Thing) ([]*Thing, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	thingIDs := make([]string, len(rows))
	var ownerIDs []int64
	seen := map[int64]bool{}
	for i, r := range rows {
		thingIDs[i] = r.ID
		if r.OwnerID.Valid && !seen[r.OwnerID.Int64] {
			seen[r.OwnerID.Int64] = true
			ownerIDs = append(ownerIDs, r.OwnerID.Int64)
		}
	}
	fields, err := queries.FieldsOfThings(ctx, thingIDs)
	if err != nil {
		return nil, err
	}
	attachments, err := queries.AttachmentsOfThings(ctx, thingIDs)
	if err != nil {
		return nil, err
	}
	owners := map[int64]*q.User{}
	if len(ownerIDs) > 0 {
		users, err := queries.UsersByIDs(ctx, ownerIDs)
		if err != nil {
			return nil, err
		}
		for i := range users {
			owners[users[i].ID] = &users[i]
		}
	}
	byID := make(map[string]*Thing, len(rows))
	things := make([]*Thing, len(rows))
	for i, r := range rows {
		things[i] = &Thing{Thing: r}
		if r.OwnerID.Valid {
			things[i].Owner = owners[r.OwnerID.Int64]
		}
		byID[r.ID] = things[i]
	}
	for _, f := range fields {
		th := byID[f.ThingID]
		th.Fields = append(th.Fields, f)
	}
	for _, a := range attachments {
		th := byID[a.ThingID]
		th.Attachments = append(th.Attachments, a)
	}
	return things, nil
}
