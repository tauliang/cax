package api

import (
	"encoding/json"
	"errors"

	"github.com/getkin/kin-openapi/openapi3"
)

type Validator struct{ doc *openapi3.T }

func NewValidator() (*Validator, error) {
	doc, err := Load()
	if err != nil {
		return nil, err
	}
	return &Validator{doc: doc}, nil
}

func NewInternalValidator() (*Validator, error) {
	doc, err := load("internal.yaml")
	if err != nil {
		return nil, err
	}
	return &Validator{doc: doc}, nil
}

// Check enforces the canonical contract at an untrusted HTTP boundary.
// Errors deliberately omit the raw payload and schema-validation details.
func (v *Validator) Check(schema string, data []byte) error {
	if len(data) > 65536 {
		return errors.New("payload too large")
	}
	ref := v.doc.Components.Schemas[schema]
	if ref == nil {
		return errors.New("unknown contract")
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return errors.New("invalid JSON")
	}
	if err := ref.Value.VisitJSON(value); err != nil {
		return errors.New("payload violates contract")
	}
	return nil
}

func NewEventsValidator() (*Validator, error) {
	doc, err := load("events.yaml")
	if err != nil {
		return nil, err
	}
	return &Validator{doc: doc}, nil
}
