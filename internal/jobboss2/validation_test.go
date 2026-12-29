package jobboss2

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

func TestRequestBodyValidatorCompilesEveryCatalogSchema(t *testing.T) {
	validator := NewRequestBodyValidator()
	count := 0
	for _, operation := range catalog.Default.Operations() {
		if !operation.HasRequestSchema() {
			continue
		}
		count++
		err := validator.Validate(operation, jsonvalue.NewObject())
		var inputErr *InputError
		if err != nil && !errors.As(err, &inputErr) {
			t.Errorf("%s: %v", operation.Key(), err)
		}
	}
	if count != 61 {
		t.Errorf("request schemas = %d, want 61", count)
	}
}

func TestRequestBodyValidatorRejectsUndocumentedAndReadOnlyFields(t *testing.T) {
	validator := NewRequestBodyValidator()
	cases := []struct {
		resource string
		body     string
		message  string
	}{
		{"customers", `{"notAJobBoss2Field":true}`, "/ must have required property 'customerCode'; / must have required property 'customerName'; / must NOT have additional properties"},
		{"quotes", `{"user_Currency1":"USD"}`, "/ must have required property 'customerCode'; /user_Currency1 must be number; /user_Currency1 is read-only"},
	}
	for _, c := range cases {
		body, err := jsonvalue.Parse([]byte(c.body))
		if err != nil {
			t.Fatal(err)
		}
		err = validator.Validate(catalog.Default.ResourceOperation(c.resource, "create"), body)
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Message != c.message {
			t.Errorf("%s %s: error = %v, want %q", c.resource, c.body, err, c.message)
		}
	}
}

// testdata/ajv-request-bodies.json records how the TypeScript implementation's
// Ajv validator, with date-time set to the formats ECI documents, judged request
// bodies for every operation with a schema. The Go validator must report the
// same errors in the same order.
func TestRequestBodyValidatorMatchesAjv(t *testing.T) {
	data, err := os.ReadFile("testdata/ajv-request-bodies.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Body   json.RawMessage `json:"body"`
		Error  *string         `json:"error"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	operations := map[string]*catalog.Operation{}
	for _, operation := range catalog.Default.Operations() {
		operations[operation.Key()] = operation
	}
	validator := NewRequestBodyValidator()
	for _, c := range cases {
		operation := operations[c.Method+" "+c.Path]
		if operation == nil {
			t.Fatalf("unknown operation %s %s", c.Method, c.Path)
		}
		body, err := jsonvalue.Parse(c.Body)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if err := validator.Validate(operation, body); err != nil {
			got = err.Error()
		}
		want := ""
		if c.Error != nil {
			want = *c.Error
		}
		if got != want {
			t.Errorf("%s %s %s\n got: %s\nwant: %s", c.Method, c.Path, c.Body, got, want)
		}
	}
	if len(cases) < 100 {
		t.Errorf("only %d fixture cases", len(cases))
	}
}
