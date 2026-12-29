// Package schema validates JSON values against the JSON Schema subset used by
// ECI's OpenAPI request schemas and this server's tool input schemas.
//
// Validation follows Ajv 8 in allErrors mode with OpenAPI's nullable keyword, so
// errors arrive in the order Ajv reports them and use Ajv's messages. A readOnly
// property is rejected when it is present, because the JobBOSS² API ignores or
// rejects writes to it, and a date-time must use one of the formats ECI
// documents. Unsupported keywords fail compilation instead of being
// skipped silently.
package schema

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

// Error is one validation failure.
type Error struct {
	// InstancePath is a JSON pointer to the failing value; it is empty for the root.
	InstancePath string
	Keyword      string
	Message      string
}

// String formats the error as "<path> <message>", using "/" for the root.
func (e Error) String() string {
	path := e.InstancePath
	if path == "" {
		path = "/"
	}
	return path + " " + e.Message
}

// Schema is a compiled schema.
type Schema struct {
	root *node
}

type node struct {
	always   *bool
	refOnly  bool
	ref      *node
	types    []string
	typeText string
	upfront  bool

	hasConst bool
	constant any
	enum     []any
	anyOf    []*node
	readOnly bool

	usesNumber, usesString, usesArray, usesObject bool

	maximum, minimum, exclusiveMaximum, exclusiveMinimum *float64

	maxLength, minLength *int
	pattern              *regexp.Regexp
	patternText          string
	format               string
	formatCheck          *formatCheck

	maxItems, minItems *int
	items              *node

	required      []string
	propertyNames *node
	hasAdditional bool
	additional    *node
	noAdditional  bool
	propertyOrder []string
	properties    map[string]*node
}

var ruleKeywords = map[string]bool{
	"$ref": true, "type": true, "nullable": true, "enum": true, "const": true, "anyOf": true,
	"readOnly": true, "maximum": true, "minimum": true, "exclusiveMaximum": true,
	"exclusiveMinimum": true, "maxLength": true, "minLength": true, "pattern": true,
	"format": true, "maxItems": true, "minItems": true, "items": true, "required": true,
	"propertyNames": true, "additionalProperties": true, "properties": true,
}

var annotationKeywords = map[string]bool{
	"$schema": true, "$id": true, "$comment": true, "$defs": true, "components": true,
	"contentEncoding": true, "contentMediaType": true, "default": true, "definitions": true,
	"deprecated": true, "description": true, "example": true, "examples": true,
	"externalDocs": true, "title": true, "writeOnly": true, "xml": true,
}

var groupKeywords = map[string][]string{
	"number": {"maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum", "format"},
	"string": {"maxLength", "minLength", "pattern", "format"},
	"array":  {"maxItems", "minItems", "items"},
	"object": {"required", "propertyNames", "additionalProperties", "properties"},
}

type compiler struct {
	root  any
	nodes map[string]*node
}

// Compile compiles a schema. The value must come from jsonvalue.Parse or use the
// same representation.
func Compile(root any) (*Schema, error) {
	c := &compiler{root: root, nodes: map[string]*node{}}
	compiled, err := c.compile(root, "#")
	if err != nil {
		return nil, err
	}
	return &Schema{root: compiled}, nil
}

// MustCompile is like Compile but panics on error.
func MustCompile(root any) *Schema {
	compiled, err := Compile(root)
	if err != nil {
		panic(err)
	}
	return compiled
}

func (c *compiler) compile(value any, location string) (*node, error) {
	if existing, ok := c.nodes[location]; ok {
		return existing, nil
	}
	n := &node{}
	c.nodes[location] = n
	if err := c.fill(n, value, location); err != nil {
		return nil, err
	}
	return n, nil
}

func (c *compiler) fill(n *node, value any, location string) error {
	if always, ok := value.(bool); ok {
		n.always = &always
		return nil
	}
	schema, ok := value.(*jsonvalue.Object)
	if !ok {
		return fmt.Errorf("schema: %s is not a schema", location)
	}

	hasRules := false
	for _, keyword := range schema.Keys() {
		switch {
		case ruleKeywords[keyword]:
			if keyword != "$ref" {
				hasRules = true
			}
		case annotationKeywords[keyword], strings.HasPrefix(keyword, "x-"):
		default:
			return fmt.Errorf("schema: unsupported keyword %q at %s", keyword, location)
		}
	}

	if reference, ok := schema.Get("$ref"); ok {
		text, ok := reference.(string)
		if !ok {
			return fmt.Errorf("schema: $ref at %s must be a string", location)
		}
		target, err := c.resolve(text)
		if err != nil {
			return err
		}
		compiled, err := c.compile(target, text)
		if err != nil {
			return err
		}
		n.ref = compiled
		if !hasRules {
			n.refOnly = true
			return nil
		}
	}

	if err := c.fillTypes(n, schema, location); err != nil {
		return err
	}

	if constant, ok := schema.Get("const"); ok {
		n.hasConst = true
		n.constant = constant
	}
	if enum, ok := schema.Get("enum"); ok {
		values, ok := enum.([]any)
		if !ok {
			return fmt.Errorf("schema: enum at %s must be an array", location)
		}
		n.enum = values
	}
	if anyOf, ok := schema.Get("anyOf"); ok {
		branches, ok := anyOf.([]any)
		if !ok || len(branches) == 0 {
			return fmt.Errorf("schema: anyOf at %s must be a non-empty array", location)
		}
		for i, branch := range branches {
			compiled, err := c.compile(branch, location+"/anyOf/"+strconv.Itoa(i))
			if err != nil {
				return err
			}
			n.anyOf = append(n.anyOf, compiled)
		}
	}
	if readOnly, ok := schema.Get("readOnly"); ok {
		flag, ok := readOnly.(bool)
		if !ok {
			return fmt.Errorf("schema: readOnly at %s must be a boolean", location)
		}
		n.readOnly = flag
	}

	var err error
	for _, limit := range []struct {
		keyword string
		target  **float64
	}{
		{"maximum", &n.maximum},
		{"minimum", &n.minimum},
		{"exclusiveMaximum", &n.exclusiveMaximum},
		{"exclusiveMinimum", &n.exclusiveMinimum},
	} {
		if *limit.target, err = numberKeyword(schema, limit.keyword, location); err != nil {
			return err
		}
	}
	for _, limit := range []struct {
		keyword string
		target  **int
	}{
		{"maxLength", &n.maxLength},
		{"minLength", &n.minLength},
		{"maxItems", &n.maxItems},
		{"minItems", &n.minItems},
	} {
		if *limit.target, err = countKeyword(schema, limit.keyword, location); err != nil {
			return err
		}
	}
	if pattern, ok := schema.Get("pattern"); ok {
		text, ok := pattern.(string)
		if !ok {
			return fmt.Errorf("schema: pattern at %s must be a string", location)
		}
		n.pattern, err = regexp.Compile(text)
		if err != nil {
			return fmt.Errorf("schema: pattern at %s: %w", location, err)
		}
		n.patternText = text
	}
	if format, ok := schema.Get("format"); ok {
		text, ok := format.(string)
		if !ok {
			return fmt.Errorf("schema: format at %s must be a string", location)
		}
		check, known := formats[text]
		if known && check == nil {
			return fmt.Errorf("schema: format %q at %s is not supported", text, location)
		}
		n.format = text
		n.formatCheck = check
	}
	if items, ok := schema.Get("items"); ok {
		if n.items, err = c.compile(items, location+"/items"); err != nil {
			return err
		}
	}
	if required, ok := schema.Get("required"); ok {
		names, ok := required.([]any)
		if !ok {
			return fmt.Errorf("schema: required at %s must be an array", location)
		}
		for _, name := range names {
			text, ok := name.(string)
			if !ok {
				return fmt.Errorf("schema: required at %s must list strings", location)
			}
			n.required = append(n.required, text)
		}
	}
	if propertyNames, ok := schema.Get("propertyNames"); ok {
		if n.propertyNames, err = c.compile(propertyNames, location+"/propertyNames"); err != nil {
			return err
		}
	}
	if additional, ok := schema.Get("additionalProperties"); ok {
		n.hasAdditional = true
		if allowed, ok := additional.(bool); ok {
			n.noAdditional = !allowed
		} else if n.additional, err = c.compile(additional, location+"/additionalProperties"); err != nil {
			return err
		}
	}
	if properties, ok := schema.Get("properties"); ok {
		object, ok := properties.(*jsonvalue.Object)
		if !ok {
			return fmt.Errorf("schema: properties at %s must be an object", location)
		}
		n.properties = map[string]*node{}
		for _, name := range object.Keys() {
			value, _ := object.Get(name)
			compiled, err := c.compile(value, location+"/properties/"+escapePointer(name))
			if err != nil {
				return err
			}
			n.propertyOrder = append(n.propertyOrder, name)
			n.properties[name] = compiled
		}
	}

	for group, keywords := range groupKeywords {
		used := slices.ContainsFunc(keywords, schema.Has)
		switch group {
		case "number":
			n.usesNumber = used
		case "string":
			n.usesString = used
		case "array":
			n.usesArray = used
		case "object":
			n.usesObject = used
		}
	}
	if len(n.types) > 0 {
		n.upfront = len(n.types) != 1 || !n.usesGroup(n.types[0])
	}
	return nil
}

func (c *compiler) fillTypes(n *node, schema *jsonvalue.Object, location string) error {
	if value, ok := schema.Get("type"); ok {
		switch value := value.(type) {
		case string:
			n.types = []string{value}
			n.typeText = value
		case []any:
			var names []string
			for _, item := range value {
				name, ok := item.(string)
				if !ok {
					return fmt.Errorf("schema: type at %s must list strings", location)
				}
				names = append(names, name)
			}
			n.types = names
			n.typeText = strings.Join(names, ",")
		default:
			return fmt.Errorf("schema: type at %s must be a string or an array", location)
		}
		for _, name := range n.types {
			switch name {
			case "array", "boolean", "integer", "null", "number", "object", "string":
			default:
				return fmt.Errorf("schema: unknown type %q at %s", name, location)
			}
		}
	}
	nullable, ok := schema.Get("nullable")
	if !ok {
		return nil
	}
	flag, ok := nullable.(bool)
	if !ok {
		return fmt.Errorf("schema: nullable at %s must be a boolean", location)
	}
	hasNull := slices.Contains(n.types, "null")
	switch {
	case hasNull && !flag:
		return fmt.Errorf("schema: type null contradicts nullable false at %s", location)
	case !hasNull && len(n.types) == 0:
		return fmt.Errorf("schema: nullable cannot be used without type at %s", location)
	case !hasNull && flag:
		n.types = append(n.types, "null")
	}
	return nil
}

func (n *node) usesGroup(name string) bool {
	switch name {
	case "number":
		return n.usesNumber
	case "string":
		return n.usesString
	case "array":
		return n.usesArray
	case "object":
		return n.usesObject
	default:
		return false
	}
}

func (c *compiler) resolve(reference string) (any, error) {
	if !strings.HasPrefix(reference, "#") {
		return nil, fmt.Errorf("schema: only local references are supported, got %q", reference)
	}
	value := c.root
	pointer := strings.TrimPrefix(reference, "#")
	if pointer == "" {
		return value, nil
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("schema: invalid reference %q", reference)
	}
	for _, token := range strings.Split(pointer[1:], "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch current := value.(type) {
		case *jsonvalue.Object:
			next, ok := current.Get(token)
			if !ok {
				return nil, fmt.Errorf("schema: reference %q does not resolve", reference)
			}
			value = next
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(current) {
				return nil, fmt.Errorf("schema: reference %q does not resolve", reference)
			}
			value = current[index]
		default:
			return nil, fmt.Errorf("schema: reference %q does not resolve", reference)
		}
	}
	return value, nil
}

func numberKeyword(schema *jsonvalue.Object, keyword, location string) (*float64, error) {
	value, ok := schema.Get(keyword)
	if !ok {
		return nil, nil
	}
	number, ok := value.(float64)
	if !ok {
		return nil, fmt.Errorf("schema: %s at %s must be a number", keyword, location)
	}
	return &number, nil
}

func countKeyword(schema *jsonvalue.Object, keyword, location string) (*int, error) {
	value, ok := schema.Get(keyword)
	if !ok {
		return nil, nil
	}
	number, ok := value.(float64)
	if !ok || number < 0 || number != math.Trunc(number) {
		return nil, fmt.Errorf("schema: %s at %s must be a non-negative integer", keyword, location)
	}
	count := int(number)
	return &count, nil
}

// Validate returns every validation error for value, or nil.
func (s *Schema) Validate(value any) []Error {
	v := &validation{}
	s.root.validate(v, value, "")
	return v.errors
}

type validation struct {
	errors []Error
}

func (v *validation) add(path, keyword, message string) {
	v.errors = append(v.errors, Error{InstancePath: path, Keyword: keyword, Message: message})
}

func (n *node) validate(v *validation, data any, path string) {
	if n.always != nil {
		if !*n.always {
			v.add(path, "false schema", "boolean schema is false")
		}
		return
	}
	if n.refOnly {
		n.ref.validate(v, data, path)
		return
	}
	if n.upfront && !slices.ContainsFunc(n.types, func(name string) bool { return hasType(data, name) }) {
		v.add(path, "type", "must be "+n.typeText)
	}

	if n.ref != nil {
		n.ref.validate(v, data, path)
	}
	if n.hasConst && !jsonvalue.Equal(data, n.constant) {
		v.add(path, "const", "must be equal to constant")
	}
	if n.enum != nil && !slices.ContainsFunc(n.enum, func(item any) bool { return jsonvalue.Equal(data, item) }) {
		v.add(path, "enum", "must be equal to one of the allowed values")
	}
	if n.anyOf != nil {
		var branchErrors []Error
		matched := false
		for _, branch := range n.anyOf {
			branchValidation := &validation{}
			branch.validate(branchValidation, data, path)
			if len(branchValidation.errors) == 0 {
				matched = true
				break
			}
			branchErrors = append(branchErrors, branchValidation.errors...)
		}
		if !matched {
			v.errors = append(v.errors, branchErrors...)
			v.add(path, "anyOf", "must match a schema in anyOf")
		}
	}
	if n.readOnly {
		v.add(path, "readOnly", "is read-only")
	}

	if n.usesNumber {
		if number, ok := data.(float64); ok && isFinite(number) {
			n.validateNumber(v, number, path)
		} else {
			n.reportGroupType(v, "number", path)
		}
	}
	if n.usesString {
		if text, ok := data.(string); ok {
			n.validateString(v, text, path)
		} else {
			n.reportGroupType(v, "string", path)
		}
	}
	if n.usesArray {
		if items, ok := data.([]any); ok {
			n.validateArray(v, items, path)
		} else {
			n.reportGroupType(v, "array", path)
		}
	}
	if n.usesObject {
		if object, ok := data.(*jsonvalue.Object); ok {
			n.validateObject(v, object, path)
		} else {
			n.reportGroupType(v, "object", path)
		}
	}
}

func (n *node) reportGroupType(v *validation, group, path string) {
	if !n.upfront && len(n.types) == 1 && n.types[0] == group {
		v.add(path, "type", "must be "+n.typeText)
	}
}

func (n *node) validateNumber(v *validation, number float64, path string) {
	if n.maximum != nil && number > *n.maximum {
		v.add(path, "maximum", "must be <= "+jsonvalue.FormatNumber(*n.maximum))
	}
	if n.minimum != nil && number < *n.minimum {
		v.add(path, "minimum", "must be >= "+jsonvalue.FormatNumber(*n.minimum))
	}
	if n.exclusiveMaximum != nil && number >= *n.exclusiveMaximum {
		v.add(path, "exclusiveMaximum", "must be < "+jsonvalue.FormatNumber(*n.exclusiveMaximum))
	}
	if n.exclusiveMinimum != nil && number <= *n.exclusiveMinimum {
		v.add(path, "exclusiveMinimum", "must be > "+jsonvalue.FormatNumber(*n.exclusiveMinimum))
	}
	if n.formatCheck != nil && n.formatCheck.number != nil && !n.formatCheck.number(number) {
		v.add(path, "format", "must match format \""+n.format+"\"")
	}
}

func (n *node) validateString(v *validation, text string, path string) {
	length := utf8.RuneCountInString(text)
	if n.maxLength != nil && length > *n.maxLength {
		v.add(path, "maxLength", "must NOT have more than "+strconv.Itoa(*n.maxLength)+" characters")
	}
	if n.minLength != nil && length < *n.minLength {
		v.add(path, "minLength", "must NOT have fewer than "+strconv.Itoa(*n.minLength)+" characters")
	}
	if n.pattern != nil && !n.pattern.MatchString(text) {
		v.add(path, "pattern", "must match pattern \""+n.patternText+"\"")
	}
	if n.formatCheck != nil && n.formatCheck.text != nil && !n.formatCheck.text(text) {
		v.add(path, "format", "must match format \""+n.format+"\"")
	}
}

func (n *node) validateArray(v *validation, items []any, path string) {
	if n.maxItems != nil && len(items) > *n.maxItems {
		v.add(path, "maxItems", "must NOT have more than "+strconv.Itoa(*n.maxItems)+" items")
	}
	if n.minItems != nil && len(items) < *n.minItems {
		v.add(path, "minItems", "must NOT have fewer than "+strconv.Itoa(*n.minItems)+" items")
	}
	if n.items != nil {
		for i, item := range items {
			n.items.validate(v, item, path+"/"+strconv.Itoa(i))
		}
	}
}

func (n *node) validateObject(v *validation, object *jsonvalue.Object, path string) {
	for _, name := range n.required {
		if !object.Has(name) {
			v.add(path, "required", "must have required property '"+name+"'")
		}
	}
	if n.propertyNames != nil {
		for _, key := range object.Keys() {
			nameValidation := &validation{}
			n.propertyNames.validate(nameValidation, key, "")
			for _, nameError := range nameValidation.errors {
				v.add(path, "propertyNames", "property name '"+key+"' "+nameError.Message)
			}
		}
	}
	if n.hasAdditional {
		for _, key := range object.Keys() {
			if _, declared := n.properties[key]; declared {
				continue
			}
			if n.noAdditional {
				v.add(path, "additionalProperties", "must NOT have additional properties")
			} else if n.additional != nil {
				value, _ := object.Get(key)
				n.additional.validate(v, value, path+"/"+escapePointer(key))
			}
		}
	}
	for _, name := range n.propertyOrder {
		if value, ok := object.Get(name); ok {
			n.properties[name].validate(v, value, path+"/"+escapePointer(name))
		}
	}
}

func hasType(data any, name string) bool {
	switch name {
	case "null":
		return data == nil
	case "boolean":
		_, ok := data.(bool)
		return ok
	case "string":
		_, ok := data.(string)
		return ok
	case "array":
		_, ok := data.([]any)
		return ok
	case "object":
		_, ok := data.(*jsonvalue.Object)
		return ok
	case "number":
		number, ok := data.(float64)
		return ok && isFinite(number)
	case "integer":
		number, ok := data.(float64)
		return ok && isFinite(number) && number == math.Trunc(number)
	default:
		return false
	}
}

func isFinite(number float64) bool {
	return !math.IsNaN(number) && !math.IsInf(number, 0)
}

func escapePointer(token string) string {
	return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1")
}
