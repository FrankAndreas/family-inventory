package api

import (
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

// Python ignores unknown keys, except in the models with extra="forbid" (strictTypes): those stay closed.
func TestUnknownPropertiesAreAllowedExceptInStrictTypes(t *testing.T) {
	registry := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	for _, name := range []string{"ThingIn", "Greeting"} {
		registry.Map()[name] = &huma.Schema{Type: "object", AdditionalProperties: false}
	}
	// A type with a property schema as additionalProperties (a map) is left alone as well
	registry.Map()["Labels"] = &huma.Schema{Type: "object", AdditionalProperties: &huma.Schema{Type: "string"}}

	allowUnknownProperties(registry)

	if got := registry.Map()["ThingIn"].AdditionalProperties; got != false {
		t.Errorf("ThingIn: additionalProperties = %v, want false (strict)", got)
	}
	if got := registry.Map()["Greeting"].AdditionalProperties; got != nil {
		t.Errorf("Greeting: additionalProperties = %v, want it dropped", got)
	}
	if registry.Map()["Labels"].AdditionalProperties == nil {
		t.Error("Labels: a map's value schema was dropped")
	}
}
