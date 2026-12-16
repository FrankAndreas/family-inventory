package api

// Who is logged in, and the inventory's people. They come from the family hub: login, name, role and language are managed
// there; the inventory only reads them.

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/family-inventory/backend/internal/apierr"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/config"
	"github.com/frankandreas/family-inventory/backend/internal/db/q"
)

func (s *server) registerUsers() {
	huma.Register(s.api, huma.Operation{
		OperationID: "public_config", Method: http.MethodGet, Path: "/api/config", Tags: []string{"users"},
		Summary: "Public Config",
		Description: `What the pages need before anyone is logged in (e.g. "no access"): where the hub is (to log in), ` +
			`where logging out goes (at home the hub's logout page, which ends the login for every app; from outside ` +
			`Cloudflare Access's) and the language for browsers that speak neither German nor English.`,
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body ConfigOut }, error) {
		publicURL := s.Hub.PublicURL()
		logout := publicURL + "/logout"
		if auth.IsOutside(request(ctx)) {
			logout = "/cdn-cgi/access/logout"
		}
		return &struct{ Body ConfigOut }{ConfigOut{
			HubPublicURL:    publicURL,
			LogoutURL:       logout,
			DefaultLanguage: config.DefaultLanguage(),
		}}, nil
	})

	loggedIn(s, huma.Operation{
		OperationID: "me", Method: http.MethodGet, Path: "/api/me", Tags: []string{"users"}, Summary: "Me",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body MeOut }, error) {
		viewer := auth.ViewerFrom(ctx)
		out := MeOut{
			ID: viewer.ID, Name: viewer.Name, Role: UserRole(viewer.Role), Language: viewer.Language.String,
			Theme: viewer.Theme.String, Outside: viewer.Outside,
		}
		if out.Language == "" {
			out.Language = config.DefaultLanguage()
		}
		if out.Theme == "" {
			out.Theme = "aurora"
		}
		return &struct{ Body MeOut }{out}, nil
	})

	loggedIn(s, huma.Operation{
		OperationID: "list_users", Method: http.MethodGet, Path: "/api/users", Tags: []string{"users"},
		Summary: "List Users",
		Description: "The people the hub lists for the inventory, for the owner picker: the hub's current state, not " +
			"the one of up to a minute ago.",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body []PersonOut }, error) {
		if login, _ := auth.RequestLogin(request(ctx)); login != nil {
			if _, err := s.Auth.People.RefreshNow(ctx, *login); errors.Is(err, hub.ErrUnavailable) {
				return nil, apierr.New(http.StatusServiceUnavailable, "hub_unavailable", nil)
			} else if err != nil {
				return nil, err
			}
		}
		active, err := q.New(s.DB).ActiveUsers(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]PersonOut, 0, len(active))
		for _, u := range active {
			out = append(out, PersonOut{ID: u.ID, Name: u.Name, Role: UserRole(u.Role)})
		}
		return &struct{ Body []PersonOut }{out}, nil
	})
}
