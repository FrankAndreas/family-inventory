package api

// The things: routes only; the rules are in the packages things, visibility and search, what goes out in out.go.

import (
	"cmp"
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/budgetimport"
	"github.com/frankandreas/family-inventory/backend/internal/config"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/opt"
	"github.com/frankandreas/family-inventory/backend/internal/search"
	"github.com/frankandreas/family-inventory/backend/internal/store"
	"github.com/frankandreas/family-inventory/backend/internal/things"
)

// recentThings is how many of the last things the start page lists.
const recentThings = 6

type thingOutput struct{ Body ThingOut }

// listThingsInput is the list's filters. One sent empty ("?owner=") deliberately counts as not sent: Python answers it
// with an empty list or a 422, but the page never sends it, and nothing hidden shows. nullable is only for the document:
// FastAPI's says it of a parameter that may be left out.
type listThingsInput struct {
	Q string `query:"q" default:""`
	// A person's id, or "household"
	Owner    string `query:"owner" nullable:"true"`
	Warranty string `query:"warranty" enum:"running" nullable:"true"`
	// What was bought with this booking or this investment of the budget, only at home
	BudgetTransaction string `query:"budget_transaction" nullable:"true"`
	BudgetAsset       string `query:"budget_asset" nullable:"true"`
	Disposed          string `query:"disposed" enum:"false,true,all" default:"false"`
}

func (s *server) registerThings() {
	tags := []string{"things"}

	loggedIn(s, huma.Operation{
		OperationID: "create_thing", Method: http.MethodPost, Path: "/api/things", Tags: tags, Summary: "Create Thing",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *struct{ Body ThingIn }) (*thingOutput, error) {
		viewer := auth.ViewerFrom(ctx)
		return s.answerThing(ctx, viewer, func(tx *sql.Tx) (string, error) {
			changes, err := things.CheckNew(ctx, tx, viewer, in.Body.changes())
			if err != nil {
				return "", err
			}
			return things.Insert(ctx, tx, viewer, changes, things.BudgetLink{}, s.now())
		})
	})

	loggedIn(s, huma.Operation{
		OperationID: "get_thing", Method: http.MethodGet, Path: "/api/things/{thing_id}", Tags: tags, Summary: "Get Thing",
	}, func(ctx context.Context, in *struct {
		ThingID string `path:"thing_id"`
	}) (*thingOutput, error) {
		viewer := auth.ViewerFrom(ctx)
		var out *thingOutput
		err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
			thing, err := things.GetVisible(ctx, tx, viewer, in.ThingID)
			if err != nil {
				return err
			}
			out = &thingOutput{thingOut(viewer, thing)}
			return nil
		})
		return out, err
	})

	loggedIn(s, huma.Operation{
		OperationID: "update_thing", Method: http.MethodPatch, Path: "/api/things/{thing_id}", Tags: tags,
		Summary: "Update Thing",
	}, func(ctx context.Context, in *struct {
		ThingID string `path:"thing_id"`
		Body    ThingPatch
	}) (*thingOutput, error) {
		viewer := auth.ViewerFrom(ctx)
		return s.answerThing(ctx, viewer, func(tx *sql.Tx) (string, error) {
			thing, err := things.GetVisible(ctx, tx, viewer, in.ThingID)
			if err != nil {
				return "", err
			}
			return thing.ID, things.Update(ctx, tx, viewer, thing, in.Body.changes(), s.now())
		})
	})

	loggedIn(s, huma.Operation{
		OperationID: "delete_thing", Method: http.MethodDelete, Path: "/api/things/{thing_id}", Tags: tags,
		Summary: "Delete Thing",
	}, func(ctx context.Context, in *struct {
		ThingID string `path:"thing_id"`
	}) (*struct{}, error) {
		viewer := auth.ViewerFrom(ctx)
		return nil, store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
			thing, err := things.GetVisible(ctx, tx, viewer, in.ThingID)
			if err != nil {
				return err
			}
			return things.Delete(ctx, tx, viewer, thing, s.now())
		})
	})

	loggedIn(s, huma.Operation{
		OperationID: "dispose_thing", Method: http.MethodPost, Path: "/api/things/{thing_id}/dispose", Tags: tags,
		Summary: "Dispose Thing",
	}, func(ctx context.Context, in *struct {
		ThingID string `path:"thing_id"`
		Body    DisposeIn
	}) (*thingOutput, error) {
		viewer := auth.ViewerFrom(ctx)
		return s.answerThing(ctx, viewer, func(tx *sql.Tx) (string, error) {
			thing, err := things.GetVisible(ctx, tx, viewer, in.ThingID)
			if err != nil {
				return "", err
			}
			return thing.ID, things.Dispose(ctx, tx, viewer, thing, in.Body.DisposedOn,
				in.Body.RemoveManualsAndPhotos.Value, s.now())
		})
	})

	loggedIn(s, huma.Operation{
		OperationID: "list_things", Method: http.MethodGet, Path: "/api/things", Tags: tags, Summary: "List Things",
	}, func(ctx context.Context, in *listThingsInput) (*struct{ Body []ThingSummary }, error) {
		byPurchase := in.BudgetTransaction != "" || in.BudgetAsset != ""
		if byPurchase && auth.ViewerFrom(ctx).Outside {
			return nil, notFromOutside()
		}
		today, err := s.today()
		if err != nil {
			return nil, err
		}
		found, err := s.visibleThings(ctx)
		if err != nil {
			return nil, err
		}
		// Filtering in Go: a family has hundreds of things, not millions
		found = slices.DeleteFunc(found, func(t *store.Thing) bool {
			return in.Disposed != "all" && t.DisposedOn.Valid != (in.Disposed == "true") ||
				in.Owner != "" && ownerFilter(t) != in.Owner ||
				in.Warranty != "" && !search.WarrantyRunning(t, today) ||
				byPurchase && !budgetimport.IsLinked(t, in.BudgetTransaction, in.BudgetAsset) ||
				!search.Matches(t, in.Q)
		})
		slices.SortStableFunc(found, func(a, b *store.Thing) int {
			return cmp.Or(cmp.Compare(search.Fold(a.Name), search.Fold(b.Name)), cmp.Compare(a.Name, b.Name))
		})
		return &struct{ Body []ThingSummary }{thingSummaries(found)}, nil
	})

	loggedIn(s, huma.Operation{
		OperationID: "home", Method: http.MethodGet, Path: "/api/home", Tags: tags, Summary: "Home",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body HomeOut }, error) {
		today, err := s.today()
		if err != nil {
			return nil, err
		}
		found, err := s.visibleThings(ctx)
		if err != nil {
			return nil, err
		}
		// Once this page has its things: the purge takes the one database connection too
		s.Purger.IfDue(ctx, s.now())
		// The last added first. store.Visible sorts by the moment, then the id: the id settles things added in the same
		// moment, so the list doesn't change between two visits
		var recent []*store.Thing
		for _, t := range slices.Backward(found) {
			if !t.DisposedOn.Valid && len(recent) < recentThings {
				recent = append(recent, t)
			}
		}
		return &struct{ Body HomeOut }{HomeOut{
			EndingSoon: thingSummaries(search.EndingSoon(found, today)),
			Recent:     thingSummaries(recent),
		}}, nil
	})
}

// answerThing runs a change in a transaction and answers the thing it is about (the id that change returns) as it is
// stored after it.
func (s *server) answerThing(
	ctx context.Context, viewer auth.Viewer, change func(tx *sql.Tx) (string, error),
) (*thingOutput, error) {
	var out *thingOutput
	err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
		id, err := change(tx)
		if err != nil {
			return err
		}
		thing, err := store.Get(ctx, tx, id)
		if err != nil {
			return err
		}
		out = &thingOutput{thingOut(viewer, thing)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// visibleThings is what the viewer of the request sees outside the bin, by the moment added, then the id.
func (s *server) visibleThings(ctx context.Context) ([]*store.Thing, error) {
	var found []*store.Thing
	err := store.InTx(ctx, s.DB, func(tx *sql.Tx) error {
		var err error
		found, err = store.Visible(ctx, tx, auth.ViewerFrom(ctx), false)
		return err
	})
	return found, err
}

func thingSummaries(ts []*store.Thing) []ThingSummary {
	out := make([]ThingSummary, 0, len(ts))
	for _, t := range ts {
		out = append(out, thingSummary(t))
	}
	return out
}

// ownerFilter is whose the thing is, as the list's owner parameter says it.
func ownerFilter(t *store.Thing) string {
	if !t.OwnerID.Valid {
		return "household"
	}
	return strconv.FormatInt(t.OwnerID.Int64, 10)
}

// now is the moment as the database holds it.
func (s *server) now() db.Time { return db.Time{Time: s.Now()} }

// today is the day at home (TZ), which decides what is due or over.
func (s *server) today() (db.Date, error) {
	home, err := time.LoadLocation(config.TZ())
	if err != nil {
		return db.Date{}, err
	}
	y, m, d := s.Now().In(home).Date()
	return db.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC)}, nil
}

// changes is what was sent, for the rules. ThingIn and BudgetThingIn have it from here.
func (p ThingPatch) changes() things.Changes {
	fields := opt.Of[[]things.Field]{Set: p.Fields.Set}
	for _, f := range p.Fields.Value {
		fields.Value = append(fields.Value, things.Field{Label: f.Label, Value: f.Value})
	}
	return things.Changes{
		Name:          p.Name,
		Manufacturer:  p.Manufacturer,
		Model:         p.Model,
		Shop:          p.Shop,
		Location:      p.Location,
		Notes:         p.Notes,
		OwnerID:       p.OwnerID,
		Visibility:    opt.Of[string]{Set: p.Visibility.Set, Value: string(p.Visibility.Value)},
		PurchaseDate:  p.PurchaseDate,
		PriceCents:    p.PriceCents,
		PricePublic:   p.PricePublic,
		WarrantyUntil: p.WarrantyUntil,
		DisposedOn:    p.DisposedOn,
		CoverID:       p.CoverID,
		Fields:        fields,
	}
}
