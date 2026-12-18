package server

import (
	"encoding/json"

	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

const maxSafeInteger = 9007199254740991

func object(pairs ...any) *jsonvalue.Object {
	result := jsonvalue.NewObject()
	for i := 0; i < len(pairs); i += 2 {
		result.Set(pairs[i].(string), pairs[i+1])
	}
	return result
}

func list(values ...any) []any {
	return values
}

func enum(names []string) *jsonvalue.Object {
	values := make([]any, len(names))
	for i, name := range names {
		values[i] = name
	}
	return object("type", "string", "enum", values)
}

func required(names ...string) []any {
	values := make([]any, len(names))
	for i, name := range names {
		values[i] = name
	}
	return values
}

func inputSchema(properties *jsonvalue.Object, requiredNames ...string) *jsonvalue.Object {
	schema := object("type", "object", "properties", properties)
	if len(requiredNames) > 0 {
		schema.Set("required", required(requiredNames...))
	}
	return schema
}

func fieldsSchema() *jsonvalue.Object {
	return object(
		"type", "array",
		"minItems", 1.0,
		"items", object("type", "string", "minLength", 1.0, "pattern", "^[A-Za-z0-9_]+$"),
	)
}

func filterScalarSchema() *jsonvalue.Object {
	return object("type", list("string", "number", "boolean"))
}

func listOptionProperties() []any {
	return []any{
		"fields", fieldsSchema(),
		"filters", object(
			"type", "object",
			"propertyNames", object(
				"type", "string",
				"pattern", `^[A-Za-z0-9_]+(?:\[(?:eq|ne|gte|lte|gt|lt|in|notin|null|cont|ncont|sw|ew)\])?$`,
			),
			"additionalProperties", object("anyOf", list(
				filterScalarSchema(),
				object("type", "array", "minItems", 1.0, "items", filterScalarSchema()),
			)),
		),
		"includeTotalCount", object("type", "boolean"),
		"skip", object("type", "integer", "minimum", 0.0, "maximum", float64(maxSafeInteger)),
		"sort", object(
			"type", "array",
			"minItems", 1.0,
			"items", object("type", "string", "minLength", 1.0, "pattern", "^[+-]?[A-Za-z0-9_]+$"),
		),
		"take", object("type", "integer", "minimum", 1.0, "maximum", 200.0),
	}
}

func pathParametersSchema(withDefault bool) *jsonvalue.Object {
	schema := object(
		"type", "object",
		"propertyNames", object("type", "string", "minLength", 1.0),
		"additionalProperties", object("anyOf", list(
			object("type", "string", "minLength", 1.0),
			object("type", "number"),
		)),
	)
	if withDefault {
		schema.Set("default", jsonvalue.NewObject())
	}
	return schema
}

func queryParametersSchema() *jsonvalue.Object {
	return object(
		"type", "object",
		"propertyNames", object("type", "string", "minLength", 1.0),
		"additionalProperties", filterScalarSchema(),
		"default", jsonvalue.NewObject(),
	)
}

func dataSchema(withDefault bool) *jsonvalue.Object {
	schema := object("type", "object")
	if withDefault {
		schema.Set("default", jsonvalue.NewObject())
	}
	return schema
}

func positiveIntegerSchema() *jsonvalue.Object {
	return object("type", "integer", "exclusiveMinimum", 0.0, "maximum", float64(maxSafeInteger))
}

func documentFileSchema() *jsonvalue.Object {
	return object(
		"type", "object",
		"properties", object(
			"base64", object(
				"type", "string",
				"contentEncoding", "base64",
				"pattern", `^$|^(?:[0-9a-zA-Z+/]{4})*(?:(?:[0-9a-zA-Z+/]{2}==)|(?:[0-9a-zA-Z+/]{3}=))?$`,
			),
			"contentType", object("type", "string", "minLength", 1.0),
			"fileName", object("type", "string", "minLength", 1.0),
		),
		"required", required("base64", "fileName"),
	)
}

var apiResultSchema = mustMarshal(object(
	"type", "object",
	"properties", object(
		"data", object("description", "The JobBOSS2 response body"),
		"status", object("type", "integer"),
	),
	"required", required("data", "status"),
	"additionalProperties", false,
))

var catalogResultSchema = mustMarshal(object(
	"type", "object",
	"properties", object("result", object("type", "object")),
	"required", required("result"),
	"additionalProperties", false,
))

func mustMarshal(value any) json.RawMessage {
	encoded, err := jsonvalue.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}
