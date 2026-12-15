package api

// The API's request and response types, under the names the OpenAPI document gives them: the frontend's types are
// generated from it.
//
// Response fields are never omitempty: what Python always sends (even null) Go always sends.

import "github.com/danielgtaylor/huma/v2"

// Enums with a component of their own in the document (the others are written out in the field, `enum:"…"`).

type UserRole string

func (UserRole) Schema(r huma.Registry) *huma.Schema {
	return enumSchema(r, "UserRole", "PARENT", "CHILD")
}

func enumSchema(r huma.Registry, name string, values ...string) *huma.Schema {
	if _, ok := r.Map()[name]; !ok {
		enum := make([]any, len(values))
		for i, v := range values {
			enum[i] = v
		}
		r.Map()[name] = &huma.Schema{Type: "string", Enum: enum}
	}
	return &huma.Schema{Ref: "#/components/schemas/" + name}
}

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
