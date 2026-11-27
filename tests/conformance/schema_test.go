package conformance

import (
	"context"
	"encoding/json"
	"github.com/getkin/kin-openapi/openapi3"
	"os"
	"testing"
)

func TestLanguageNeutralHostContract(t *testing.T) {
	loader := openapi3.NewLoader()
	doc, e := loader.LoadFromFile("contract.yaml")
	if e != nil {
		t.Fatal(e)
	}
	if e = doc.Validate(context.Background()); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile("config.schema.json")
	if e != nil || !json.Valid(b) {
		t.Fatal("invalid config schema")
	}
	schema := doc.Components.Schemas["Control"].Value
	if schema.VisitJSON(map[string]any{"operation": "restore", "extra": "private"}) == nil {
		t.Fatal("unknown control field accepted")
	}
}
