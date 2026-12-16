package api_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/frankandreas/family-inventory/backend/internal/api"
)

// The frontend's types are generated from frontend/openapi.json: a changed type or route needs a new snapshot
func TestTheFrontendsSnapshotIsTheAPI(t *testing.T) {
	snapshot, err := os.ReadFile("../../../frontend/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := api.Document()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(snapshot), bytes.TrimSpace(doc)) {
		t.Error("frontend/openapi.json is out of date: run scripts/api-types.sh")
	}
}
