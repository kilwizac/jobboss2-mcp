package schema

import (
	"strings"
	"testing"

	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

func compile(t *testing.T, source string) *Schema {
	t.Helper()
	parsed, err := jsonvalue.Parse([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := Compile(parsed)
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

func check(t *testing.T, compiled *Schema, instance, want string) {
	t.Helper()
	parsed, err := jsonvalue.Parse([]byte(instance))
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, violation := range compiled.Validate(parsed) {
		messages = append(messages, violation.String())
	}
	if got := strings.Join(messages, "; "); got != want {
		t.Errorf("Validate(%s)\n got: %s\nwant: %s", instance, got, want)
	}
}

func TestToolArgumentKeywords(t *testing.T) {
	compiled := compile(t, `{
		"type": "object",
		"properties": {
			"resource": {"type": "string", "enum": ["customers", "orders"]},
			"take": {"type": "integer", "minimum": 1, "maximum": 200},
			"id": {"type": "integer", "exclusiveMinimum": 0},
			"fields": {"type": "array", "minItems": 1, "items": {"type": "string", "minLength": 1, "pattern": "^[A-Za-z0-9_]+$"}},
			"keys": {
				"type": "object",
				"propertyNames": {"type": "string", "minLength": 1},
				"additionalProperties": {"anyOf": [{"type": "string", "minLength": 1}, {"type": "number"}]}
			},
			"filters": {"type": "object", "propertyNames": {"pattern": "^[a-z]+(?:\\[eq\\])?$"}}
		},
		"required": ["resource"]
	}`)

	check(t, compiled, `{"resource":"customers","take":200,"id":1,"fields":["a_1"],"keys":{"a":"x","b":2},"filters":{"name[eq]":1}}`, "")
	check(t, compiled, `{}`, "/ must have required property 'resource'")
	check(t, compiled, `{"resource":"jobs"}`, "/resource must be equal to one of the allowed values")
	check(t, compiled, `{"resource":"orders","take":0}`, "/take must be >= 1")
	check(t, compiled, `{"resource":"orders","take":201}`, "/take must be <= 200")
	check(t, compiled, `{"resource":"orders","take":1.5}`, "/take must be integer")
	check(t, compiled, `{"resource":"orders","take":"5"}`, "/take must be integer")
	check(t, compiled, `{"resource":"orders","id":0}`, "/id must be > 0")
	check(t, compiled, `{"resource":"orders","fields":[]}`, "/fields must NOT have fewer than 1 items")
	check(t, compiled, `{"resource":"orders","fields":["a b",""]}`, `/fields/0 must match pattern "^[A-Za-z0-9_]+$"; /fields/1 must NOT have fewer than 1 characters; /fields/1 must match pattern "^[A-Za-z0-9_]+$"`)
	check(t, compiled, `{"resource":"orders","keys":{"a":true}}`, "/keys/a must be string; /keys/a must be number; /keys/a must match a schema in anyOf")
	check(t, compiled, `{"resource":"orders","keys":{"":1}}`, "/keys property name '' must NOT have fewer than 1 characters")
	check(t, compiled, `{"resource":"orders","filters":{"Name[gt]":1}}`, `/filters property name 'Name[gt]' must match pattern "^[a-z]+(?:\[eq\])?$"`)
	check(t, compiled, `[]`, "/ must be object")
}

func TestOpenAPIKeywords(t *testing.T) {
	compiled := compile(t, `{
		"$ref": "#/components/schemas/Order",
		"components": {"schemas": {
			"Order": {
				"type": "object",
				"properties": {
					"orderDate": {"type": "string", "format": "date-time", "nullable": true},
					"quantity": {"type": "integer", "format": "int32"},
					"total": {"type": "number", "format": "double", "nullable": true, "readOnly": true},
					"kind": {"type": "string", "enum": ["CUST", "VEND"]},
					"lines": {"type": "array", "items": {"$ref": "#/components/schemas/Line"}, "nullable": true}
				},
				"additionalProperties": false,
				"required": ["kind"]
			},
			"Line": {"type": "object", "properties": {"partNumber": {"type": "string"}}, "additionalProperties": false}
		}}
	}`)

	check(t, compiled, `{"kind":"CUST","orderDate":null,"quantity":2147483647,"lines":[{"partNumber":"P1"}]}`, "")
	check(t, compiled, `{"kind":"CUST","orderDate":"2026-01-01T10:00:00Z"}`, "")
	check(t, compiled, `{"kind":"CUST","orderDate":"2026-01-01"}`, "")
	check(t, compiled, `{"kind":"CUST","orderDate":"2026-01-01T10:00:00.000Z"}`, `/orderDate must match format "date-time"`)
	check(t, compiled, `{"kind":"CUST","orderDate":"2026-02-30T10:00:00Z"}`, `/orderDate must match format "date-time"`)
	check(t, compiled, `{"kind":"CUST","quantity":2147483648}`, `/quantity must match format "int32"`)
	check(t, compiled, `{"kind":"CUST","quantity":1.5}`, `/quantity must be integer; /quantity must match format "int32"`)
	check(t, compiled, `{"kind":"CUST","total":5}`, "/total is read-only")
	check(t, compiled, `{"kind":"CUST","total":"5"}`, "/total must be number; /total is read-only")
	check(t, compiled, `{"kind":"Customer","extra":1,"lines":[{"partNumber":1,"x":2}]}`, "/ must NOT have additional properties; /kind must be equal to one of the allowed values; /lines/0 must NOT have additional properties; /lines/0/partNumber must be string")
	check(t, compiled, `null`, "/ must be object")
}

func TestDateTimeFormat(t *testing.T) {
	for value, want := range map[string]bool{
		"2026-01-01":                true,
		"2026-01-01T10:00:00Z":      true,
		"2026-01-01T10:00:00":       true,
		"2026-01-01T10:00:00+02:00": true,
		"2026-01-01 10:00:00":       true,
		"2026-01-01 10:00:00Z":      true,
		"2024-02-29T00:00:00Z":      true,
		"2023-02-29T00:00:00Z":      false,
		"2023-02-29":                false,
		"2026-01-01T10:00:00.123Z":  false,
		"2026-01-01T10:00:00+0530":  false,
		"2026-01-01 10:00:00+05:00": false,
		"2026-01-01t10:00:00z":      false,
		"2026-01-01TT10:00:00Z":     false,
		"2026-01-01T24:00:00Z":      false,
		"2026-01-01T10:00:00+24:00": false,
		"2026-13-01T10:00:00Z":      false,
		"2026-06-30T23:59:60Z":      false,
		"2026-01-01T10:00":          false,
		"":                          false,
	} {
		if got := isDateTime(value); got != want {
			t.Errorf("isDateTime(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestCompileRejectsSchemasItCannotEnforce(t *testing.T) {
	for _, source := range []string{
		`{"type": "string", "maxProperties": 2}`,
		`{"oneOf": [{"type": "string"}]}`,
		`{"nullable": true}`,
		`{"type": "string", "format": "email"}`,
		`{"$ref": "https://example.com/schema.json"}`,
		`{"$ref": "#/components/schemas/Missing"}`,
		`{"type": "decimal"}`,
	} {
		parsed, err := jsonvalue.Parse([]byte(source))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Compile(parsed); err == nil {
			t.Errorf("Compile(%s) succeeded, want an error", source)
		}
	}
}

func TestCompileIgnoresAnnotationsAndUnknownFormats(t *testing.T) {
	compiled := compile(t, `{"type": "string", "description": "d", "example": "e", "x-ms-enum": {}, "format": "decimal"}`)
	check(t, compiled, `"anything"`, "")
}
