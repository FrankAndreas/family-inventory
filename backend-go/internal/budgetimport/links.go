// Package budgetimport connects things with the family budget: which things a booking became, the way back to it, and new
// things from a booking or an investment with its receipts copied (spec "Budget connection"). The budget is read with the
// person's own hub token, so it decides what they may see. Nothing here is for a request from outside: the routes refuse
// one before they take its token.
//
// The order of the checks is the Python backend's: it decides which error is answered.
package budgetimport

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/budget"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
	"github.com/frankandreas/family-inventory/backend/internal/pytext"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/visibility"
)

func notFound(code string) error { return apierr.New(http.StatusNotFound, code, nil) }

// asAnswer is a failed call to the budget as the person's error. A 401 too is "not found": the person can't read it, and
// the answer says no more than that. Any other error (the person has left) stays as it is.
func asAnswer(err error) error {
	var refused budget.Refused
	switch {
	case errors.As(err, &refused):
		return notFound("budget_not_found")
	case errors.Is(err, budget.ErrUnavailable):
		// The client's own text: never the login, the address or what the budget answered
		slog.Warn("The family budget can't be read", "error", err)
		return apierr.New(http.StatusServiceUnavailable, "budget_unavailable", nil)
	}
	return err
}

// Lookup is the things bought with the booking or the investment (empty: none) that the viewer sees, by name, and how many
// more there are. The bin doesn't count; disposed things do.
func Lookup(
	ctx context.Context, tx q.DBTX, v auth.Viewer, transaction, asset string,
) (visible []*store.Thing, hidden int, err error) {
	found, err := store.OfPurchase(ctx, tx, transaction, asset)
	if err != nil {
		return nil, 0, err
	}
	for _, t := range found {
		if visibility.CanSee(v, t) {
			visible = append(visible, t)
		}
	}
	slices.SortFunc(visible, func(a, b *store.Thing) int {
		return cmp.Or(cmp.Compare(pytext.Casefold(a.Name), pytext.Casefold(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return visible, len(found) - len(visible), nil
}

// IsLinked is Lookup's rule for one thing at hand.
func IsLinked(t *store.Thing, transaction, asset string) bool {
	return transaction != "" && t.BudgetTransactionID.String == transaction ||
		asset != "" && t.BudgetAssetID.String == asset
}

// LinkBack is the address of the thing's booking in the budget, for parents at home: the budget confirms it with the
// viewer's own token, so a link is never shown for something they can't open there. Everything else is "not found".
func LinkBack(ctx context.Context, c *budget.Client, v auth.Viewer, t *store.Thing, token string) (string, error) {
	if !v.IsParent() || !c.Configured() {
		return "", notFound("budget_not_found")
	}
	// The booking first; if the budget refuses it, the investment may still be one the person can open
	for _, candidate := range []struct {
		id, query string
		check     func(id string) error
	}{
		{t.BudgetTransactionID.String, "?booking=", func(id string) error {
			_, err := c.Transaction(ctx, token, id)
			return err
		}},
		{t.BudgetAssetID.String, "?asset=", func(id string) error {
			_, err := c.Asset(ctx, token, id)
			return err
		}},
	} {
		if candidate.id == "" {
			continue
		}
		err := candidate.check(candidate.id)
		if err == nil {
			return c.PublicURL() + "/" + candidate.query + candidate.id, nil
		}
		if !errors.As(err, new(budget.Refused)) {
			return "", asAnswer(err)
		}
	}
	return "", notFound("budget_not_found")
}
