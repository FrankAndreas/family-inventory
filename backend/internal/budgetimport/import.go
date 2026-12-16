package budgetimport

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/frankandreas/family-inventory/backend/internal/attachments"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/budget"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/files"
	"github.com/frankandreas/family-inventory/backend/internal/ids"
	"github.com/frankandreas/family-inventory/backend/internal/pytext"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/things"
)

// sourceTransaction is the source of a purchase read as a booking; the other one is "asset".
const sourceTransaction = "transaction"

// purchase is what the budget says about a booking or an investment. Of an investment it has the booking it was bought
// with too, when there is one the person may see.
type purchase struct {
	transaction *budget.Transaction
	asset       *budget.Asset
}

// transactionID is the booking's id; empty: none.
func (p purchase) transactionID() string {
	if p.transaction == nil {
		return ""
	}
	return string(p.transaction.ID)
}

// assetID is the investment's id; empty: none.
func (p purchase) assetID() string {
	switch {
	case p.asset != nil:
		return string(p.asset.ID)
	case p.transaction != nil:
		return string(p.transaction.AssetID)
	}
	return ""
}

// items are the booking's lines. An investment is offered without: one thing per investment.
func (p purchase) items() []budget.Item {
	if p.asset != nil || p.transaction == nil {
		return nil
	}
	return p.transaction.Items
}

func (p purchase) receipts() []budget.Receipt {
	if p.transaction == nil {
		return nil
	}
	return p.transaction.Attachments
}

// copyable: pictures and PDFs only; an e-mail (message/rfc822) or anything else stays in the budget.
func copyable(contentType string) bool {
	return strings.HasPrefix(contentType, "image/") || contentType == files.PDF
}

func fetch(ctx context.Context, c *budget.Client, token, source, id string) (purchase, error) {
	if !c.Configured() {
		return purchase{}, notFound("budget_not_configured")
	}
	if source == sourceTransaction {
		transaction, err := c.Transaction(ctx, token, id)
		return purchase{transaction: &transaction}, asAnswer(err)
	}
	asset, err := c.Asset(ctx, token, id)
	if err != nil {
		return purchase{}, asAnswer(err)
	}
	p := purchase{asset: &asset}
	if asset.PurchaseTransactionID == "" {
		return p, nil
	}
	// Its receipts are on the booking it was bought with
	transaction, err := c.Transaction(ctx, token, string(asset.PurchaseTransactionID))
	switch {
	case err == nil:
		p.transaction = &transaction
	case errors.As(err, new(budget.Refused)):
		// A common investment bought from the other parent's own account: the asset alone, without its receipts
	default:
		return purchase{}, asAnswer(err)
	}
	return p, nil
}

// PreviewData is a booking or an investment of the budget, as the page offers it for new things.
type PreviewData struct {
	Source, ID             string
	TransactionID, AssetID *string
	Date                   *db.Date
	Text                   string
	AmountCents            *int64
	SuggestedOwnerID       *int64
	Items                  []PreviewItem
	Receipts               []PreviewReceipt
	// The things it already became: those the viewer sees, the others only counted
	Visible []*store.Thing
	Hidden  int
}

// PreviewItem is a line of the booking.
type PreviewItem struct {
	ID, Name    string
	AmountCents int64
	// The inventory's person the budget names for the line, if the hub still lists them here
	SuggestedOwnerID *int64
	// A discount or a deposit (zero or negative) is no thing to make
	Pickable bool
}

// PreviewReceipt is a receipt of the booking.
type PreviewReceipt struct {
	ID, Filename, ContentType string
	// false: not a picture or a PDF: listed, not copied
	Copied bool
}

// Preview reads the purchase (source: "transaction" or "asset") from the budget, without making anything.
func Preview(
	ctx context.Context, conn *sql.DB, c *budget.Client, v auth.Viewer, token, source, id string,
) (PreviewData, error) {
	p, err := fetch(ctx, c, token, source, id)
	if err != nil {
		return PreviewData{}, err
	}
	out := PreviewData{
		Source: source, ID: id, TransactionID: orNil(p.transactionID()), AssetID: orNil(p.assetID()),
	}
	var day string
	var ownerHubID *int64
	if p.asset != nil {
		out.Text, out.AmountCents, day = p.asset.Name, p.asset.PriceCents, p.asset.PurchaseDate
		// A common investment is the Household's
		if !p.asset.Common {
			ownerHubID = p.asset.OwnerHubID
		}
	} else {
		out.Text, out.AmountCents, day = p.transaction.Text, p.transaction.AmountCents, p.transaction.Date
		ownerHubID = p.transaction.MemberHubID
	}
	out.Date = dayOf(day)

	var people map[int64]int64
	if err := store.InTx(ctx, conn, func(tx *sql.Tx) error {
		var err error
		if people, err = peopleByHubID(ctx, tx); err != nil {
			return err
		}
		out.Visible, out.Hidden, err = Lookup(ctx, tx, v, p.transactionID(), p.assetID())
		return err
	}); err != nil {
		return PreviewData{}, err
	}
	suggested := func(hubID *int64) *int64 {
		if hubID == nil {
			return nil
		}
		if userID, ok := people[*hubID]; ok {
			return &userID
		}
		return nil
	}
	out.SuggestedOwnerID = suggested(ownerHubID)
	for _, item := range p.items() {
		out.Items = append(out.Items, PreviewItem{
			ID: string(item.ID), Name: item.Name, AmountCents: item.AmountCents,
			SuggestedOwnerID: suggested(item.PersonHubID), Pickable: item.AmountCents > 0,
		})
	}
	for _, r := range p.receipts() {
		out.Receipts = append(out.Receipts, PreviewReceipt{
			ID: string(r.ID), Filename: r.Filename, ContentType: r.ContentType, Copied: copyable(r.ContentType),
		})
	}
	return out, nil
}

// peopleByHubID: hub id -> inventory user id, of those the hub still lists here (a removed person gets nothing new).
func peopleByHubID(ctx context.Context, tx q.DBTX) (map[int64]int64, error) {
	active, err := q.New(tx).ActiveUsers(ctx)
	if err != nil {
		return nil, err
	}
	people := make(map[int64]int64, len(active))
	for _, u := range active {
		people[u.HubID] = u.ID
	}
	return people, nil
}

// dayOf is the day a date of the budget begins with; nil when it is none.
func dayOf(text string) *db.Date {
	var day db.Date
	if day.Scan(pytext.Cut(text, len("2006-01-02"))) != nil {
		return nil
	}
	return &day
}

func orNil(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

// Request is what the person wants made of a purchase.
type Request struct {
	Source, ID string
	Things     []NewThing
}

// NewThing is a thing to make. ItemID is the line of the booking it was bought as (nil: none).
type NewThing struct {
	things.Changes
	ItemID *string
}

// receipt is a file of the budget, ready to be stored.
type receipt struct {
	filename string
	prepared files.Prepared
}

// Create makes the things, each with the purchase's receipts: all or nothing. The purchase is read again from the budget:
// the page's copy of it is never trusted. The database's one connection is free while the budget is asked, pictures are
// processed and files are written; the things are checked before that, and again when they are stored.
func Create(
	ctx context.Context, conn *sql.DB, c *budget.Client, v auth.Viewer, token string, in Request, now func() db.Time,
) ([]*store.Thing, error) {
	p, err := fetch(ctx, c, token, in.Source, in.ID)
	if err != nil {
		return nil, err
	}
	// One receipt at a time, so only the prepared ones are held together. An error waits until every receipt has been read
	// from the budget: one of the budget's goes before one of the things', and that before an unreadable receipt
	wrong := store.InTx(ctx, conn, func(tx *sql.Tx) error {
		_, err := checked(ctx, tx, v, in.Things)
		return err
	})
	var receipts []receipt
	for _, r := range p.receipts() {
		if !copyable(r.ContentType) {
			continue
		}
		content, contentType, err := c.Attachment(ctx, token, string(r.ID))
		if err != nil {
			return nil, asAnswer(err)
		}
		if wrong != nil {
			continue
		}
		var prepared files.Prepared
		if prepared, wrong = files.Prepare(ctx, content, contentType); wrong == nil {
			receipts = append(receipts, receipt{r.Filename, prepared})
		}
	}
	if wrong != nil {
		return nil, wrong
	}

	// Every thing has its own copy of every receipt: fileIDs[thing][receipt]
	fileIDs := make([][]string, len(in.Things))
	stored := false
	defer func() {
		// No row, no file: nothing could ever serve or remove it
		if !stored {
			removeFiles(fileIDs)
		}
	}()
	for i := range in.Things {
		for _, r := range receipts {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			id := ids.New()
			if err := r.prepared.Write(id); err != nil {
				return nil, err
			}
			fileIDs[i] = append(fileIDs[i], id)
		}
	}
	var made []*store.Thing
	err = store.InTx(ctx, conn, func(tx *sql.Tx) error {
		changes, err := checked(ctx, tx, v, in.Things)
		if err != nil {
			return err
		}
		for i, change := range changes {
			thing, err := insert(ctx, tx, v, change, p.link(in.Things[i].ItemID), receipts, fileIDs[i], now)
			if err != nil {
				return err
			}
			made = append(made, thing)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	stored = true
	return made, nil
}

// checked says whether the viewer may add all the things; the changes it answers are the ones to insert.
func checked(ctx context.Context, tx q.DBTX, v auth.Viewer, wanted []NewThing) ([]things.Changes, error) {
	changes := make([]things.Changes, len(wanted))
	for i, w := range wanted {
		var err error
		if changes[i], err = things.CheckNew(ctx, tx, v, w.Changes); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

// link is where a thing of the purchase was bought. A line the budget no longer has (edited since the page was opened) is
// only a hint: dropped.
func (p purchase) link(itemID *string) things.BudgetLink {
	link := things.BudgetLink{TransactionID: orNil(p.transactionID()), AssetID: orNil(p.assetID())}
	for _, item := range p.items() {
		if itemID != nil && string(item.ID) == *itemID {
			link.ItemID = itemID
		}
	}
	return link
}

// insert adds a thing with its receipts, whose files are written under the ids already: the thing as it is stored then.
func insert(
	ctx context.Context, tx q.DBTX, v auth.Viewer, c things.Changes, link things.BudgetLink, receipts []receipt,
	fileIDs []string, now func() db.Time,
) (*store.Thing, error) {
	id, err := things.Insert(ctx, tx, v, c, link, now())
	if err != nil {
		return nil, err
	}
	for i, r := range receipts {
		if err := attachments.Insert(ctx, tx, v, id, "RECEIPT", r.filename, fileIDs[i], r.prepared, now()); err != nil {
			return nil, err
		}
	}
	return store.Get(ctx, tx, id)
}

func removeFiles(fileIDs [][]string) {
	for _, ofThing := range fileIDs {
		for _, id := range ofThing {
			if err := files.Remove(id); err != nil {
				slog.Error("A file without an attachment is left", "error", err)
			}
		}
	}
}
