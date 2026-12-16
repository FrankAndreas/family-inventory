package api

// The budget's questions to the inventory, and new things from the budget: routes only; the rules are in package
// budgetimport.

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/budgetimport"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/things"
)

type budgetPreviewOutput struct{ Body BudgetPreview }

func (s *server) registerBudget() {
	tags := []string{"budget"}

	loggedIn(s, huma.Operation{
		OperationID: "budget_links_of", Method: http.MethodGet, Path: "/api/budget-links", Tags: tags,
		Summary: "Budget Links Of",
	}, func(ctx context.Context, in *struct {
		Transaction string `query:"transaction" nullable:"true"`
		Asset       string `query:"asset" nullable:"true"`
	}) (*struct{ Body BudgetLinksOut }, error) {
		viewer := auth.ViewerFrom(ctx)
		if viewer.Outside {
			return nil, notFromOutside()
		}
		if in.Transaction == "" && in.Asset == "" {
			return nil, apierr.New(http.StatusUnprocessableEntity, "booking_required", nil)
		}
		var out *struct{ Body BudgetLinksOut }
		err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
			visible, hidden, err := budgetimport.Lookup(ctx, tx, viewer, in.Transaction, in.Asset)
			if err != nil {
				return err
			}
			out = &struct{ Body BudgetLinksOut }{budgetLinksOut(visible, hidden)}
			return nil
		})
		return out, err
	})

	loggedIn(s, huma.Operation{
		OperationID: "preview_transaction", Method: http.MethodGet, Path: "/api/budget/transactions/{transaction_id}",
		Tags: tags, Summary: "Preview Transaction",
	}, func(ctx context.Context, in *struct {
		TransactionID string `path:"transaction_id"`
	}) (*budgetPreviewOutput, error) {
		return s.budgetPreview(ctx, "transaction", in.TransactionID)
	})

	loggedIn(s, huma.Operation{
		OperationID: "preview_asset", Method: http.MethodGet, Path: "/api/budget/assets/{asset_id}", Tags: tags,
		Summary: "Preview Asset",
	}, func(ctx context.Context, in *struct {
		AssetID string `path:"asset_id"`
	}) (*budgetPreviewOutput, error) {
		return s.budgetPreview(ctx, "asset", in.AssetID)
	})

	loggedIn(s, huma.Operation{
		OperationID: "things_from_budget", Method: http.MethodPost, Path: "/api/budget/things", Tags: tags,
		Summary: "Things From Budget", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *struct{ Body BudgetThingsIn }) (*struct{ Body BudgetThingsOut }, error) {
		token, err := budgetToken(ctx)
		if err != nil {
			return nil, err
		}
		viewer := auth.ViewerFrom(ctx)
		wanted := budgetimport.Request{Source: in.Body.Source, ID: in.Body.ID}
		for _, thing := range in.Body.Things {
			wanted.Things = append(wanted.Things, budgetimport.NewThing{Changes: thing.changes(), ItemID: thing.BudgetItemID})
		}
		made, err := budgetimport.Create(ctx, s.DB, s.Budget, viewer, token, wanted, s.now)
		if err != nil {
			return nil, err
		}
		out := &struct{ Body BudgetThingsOut }{}
		for _, thing := range made {
			out.Body.Things = append(out.Body.Things, thingOut(viewer, thing))
		}
		return out, nil
	})

	loggedIn(s, huma.Operation{
		OperationID: "budget_link", Method: http.MethodGet, Path: "/api/things/{thing_id}/budget-link", Tags: tags,
		Summary: "Budget Link",
	}, func(ctx context.Context, in *struct {
		ThingID string `path:"thing_id"`
	}) (*struct{ Body BudgetLinkOut }, error) {
		viewer := auth.ViewerFrom(ctx)
		var thing *store.Thing
		if err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
			var err error
			thing, err = things.GetVisible(ctx, tx, viewer, in.ThingID)
			return err
		}); err != nil {
			return nil, err
		}
		token, err := budgetToken(ctx)
		if err != nil {
			return nil, err
		}
		url, err := budgetimport.LinkBack(ctx, s.Budget, viewer, thing, token)
		if err != nil {
			return nil, err
		}
		return &struct{ Body BudgetLinkOut }{BudgetLinkOut{URL: url}}, nil
	})
}

func notFromOutside() error { return apierr.New(http.StatusForbidden, "not_from_outside", nil) }

// budgetToken is the person's own hub token, for the budget: never a call to it for a request from outside.
func budgetToken(ctx context.Context) (string, error) {
	if auth.ViewerFrom(ctx).Outside {
		return "", notFromOutside()
	}
	token, _ := auth.RequestToken(request(ctx))
	if token == "" {
		return "", apierr.New(http.StatusUnauthorized, "not_logged_in", nil)
	}
	return token, nil
}

func (s *server) budgetPreview(ctx context.Context, source, id string) (*budgetPreviewOutput, error) {
	token, err := budgetToken(ctx)
	if err != nil {
		return nil, err
	}
	preview, err := budgetimport.Preview(ctx, s.DB, s.Budget, auth.ViewerFrom(ctx), token, source, id)
	if err != nil {
		return nil, err
	}
	return &budgetPreviewOutput{budgetPreviewOut(preview)}, nil
}
