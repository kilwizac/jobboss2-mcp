package main

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

const (
	openAPIURL       = "https://api-jb2.integrations.ecimanufacturing.com/openapi/v2.json"
	documentationURL = "https://integrations.ecimanufacturing.com/api.html?family=jb2"
	apiPrefix        = "/api/v2/"
	schemaRefPrefix  = "#/components/schemas/"
)

var (
	httpMethods            = []string{"get", "post", "patch", "delete"}
	allHTTPMethods         = []string{"get", "post", "put", "patch", "delete", "options", "head", "trace"}
	undocumentedTags       = map[string]bool{"Authentication": true, "ECI APS": true, "ShopView": true}
	omittedQueryParameters = map[string]bool{"useCompanyTime": true}
	parameterConstraints   = []string{"default", "enum", "maximum", "minimum"}
	parameterLocations     = map[string]bool{"path": true, "query": true, "header": true, "cookie": true}
	statusCode             = regexp.MustCompile(`^[0-9]{3}$`)
	camelBoundary          = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	nonAlphanumeric        = regexp.MustCompile(`[^A-Za-z0-9]+`)
	collator               = collate.New(language.Und)
)

// tagOverrides names the resource of a path whose tag already belongs to
// another resource with the same operations.
var tagOverrides = map[string]string{
	"/api/v2/ap-check-details": "AP Check Details",
}

type parameter struct {
	description string
	location    string
	name        string
	required    bool
	schema      *jsonvalue.Object
}

type operation struct {
	description *string
	parameters  []parameter
	requestBody any
	responses   *jsonvalue.Object
	summary     *string
	tags        []string
}

type entry struct {
	method    string
	path      string
	operation *operation
	tag       string
}

type summary struct {
	operations, resources, views, actions int
}

// generate builds the catalog from ECI's OpenAPI document. It fails when an
// operation does not fit the resource, view, action, or document groups.
func generate(data []byte) (*jsonvalue.Object, summary, error) {
	parsed, err := jsonvalue.Parse(data)
	if err != nil {
		return nil, summary{}, fmt.Errorf("parse OpenAPI document: %w", err)
	}
	document, err := asObject(parsed, "document")
	if err != nil {
		return nil, summary{}, err
	}
	components, err := componentSchemas(document)
	if err != nil {
		return nil, summary{}, err
	}
	info, err := field[*jsonvalue.Object](document, "info")
	if err != nil {
		return nil, summary{}, err
	}
	title, err := field[string](info, "title")
	if err != nil {
		return nil, summary{}, err
	}
	version, err := field[string](info, "version")
	if err != nil {
		return nil, summary{}, err
	}
	openapiVersion, err := field[string](document, "openapi")
	if err != nil {
		return nil, summary{}, err
	}
	paths, err := field[*jsonvalue.Object](document, "paths")
	if err != nil {
		return nil, summary{}, err
	}
	servers, err := field[[]any](document, "servers")
	if err != nil || len(servers) == 0 {
		return nil, summary{}, errors.New("document.servers must list at least one server")
	}
	var serverURL any
	for i, server := range servers {
		serverObject, err := asObject(server, fmt.Sprintf("servers[%d]", i))
		if err != nil {
			return nil, summary{}, err
		}
		url, err := field[string](serverObject, "url")
		if err != nil {
			return nil, summary{}, err
		}
		if i == 0 {
			serverURL = url
		}
	}

	var entries []entry
	for _, path := range paths.Keys() {
		value, _ := paths.Get(path)
		pathItem, err := asObject(value, path)
		if err != nil {
			return nil, summary{}, err
		}
		var unsupported []string
		for _, method := range allHTTPMethods {
			if raw, ok := pathItem.Get(method); ok && truthy(raw) && !slices.Contains(httpMethods, method) {
				unsupported = append(unsupported, method)
			}
		}
		if len(unsupported) > 0 {
			return nil, summary{}, fmt.Errorf("%s uses unsupported methods: %s", path, strings.Join(unsupported, ", "))
		}
		for _, method := range httpMethods {
			raw, ok := pathItem.Get(method)
			if !ok || !truthy(raw) {
				continue
			}
			op, err := parseOperation(raw, strings.ToUpper(method)+" "+path)
			if err != nil {
				return nil, summary{}, err
			}
			tag := op.tags[0]
			if override, ok := tagOverrides[path]; ok {
				tag = override
			}
			entries = append(entries, entry{method: method, path: path, operation: op, tag: tag})
		}
	}

	resources := jsonvalue.NewObject()
	actions := jsonvalue.NewObject()
	documents := jsonvalue.NewObject()
	issuingMaterials := jsonvalue.NewObject()
	reports := jsonvalue.NewObject()
	undocumented := jsonvalue.NewObject()
	views := jsonvalue.NewObject()

	for index, current := range entries {
		catalogOperation, err := toCatalogOperation(current, components)
		if err != nil {
			return nil, summary{}, err
		}
		method, path, tag := current.method, current.path, current.tag

		if undocumentedTags[tag] {
			name, err := internalName(method, path)
			if err != nil {
				return nil, summary{}, err
			}
			if undocumented.Has(name) {
				return nil, summary{}, fmt.Errorf("duplicate undocumented operation %s", name)
			}
			undocumented.Set(name, catalogOperation)
			continue
		}

		if tag == "Issuing Materials" {
			name := "transfer_stock_to_job"
			if method != "post" {
				segments := strings.Split(path, "/")
				name = "list_" + normalizeName(segments[len(segments)-1])
			}
			if issuingMaterials.Has(name) {
				return nil, summary{}, fmt.Errorf("duplicate issuing-material operation %s", name)
			}
			issuingMaterials.Set(name, catalogOperation)
			continue
		}

		if tag == "Reports" {
			name := "get"
			if method == "post" {
				name = "create"
			}
			if reports.Has(name) {
				return nil, summary{}, fmt.Errorf("duplicate report operation %s", name)
			}
			reports.Set(name, catalogOperation)
			continue
		}

		if tag == "Documents" {
			owner, documentOperation, err := documentOwner(path)
			if err != nil {
				return nil, summary{}, err
			}
			var name string
			switch {
			case method == "get" && documentOperation == "":
				name = "list"
			case method == "post" && documentOperation == "":
				name = "attach"
			case method == "delete" && documentOperation == "{repositoryId}":
				name = "detach"
			default:
				return nil, summary{}, fmt.Errorf("unrecognized document operation %s %s", strings.ToUpper(method), path)
			}
			group, ok := getObject(documents, owner)
			if !ok {
				group = jsonvalue.NewObject()
				documents.Set(owner, group)
			}
			if group.Has(name) {
				return nil, summary{}, fmt.Errorf("%s has multiple document %s operations", owner, name)
			}
			group.Set(name, catalogOperation)
			continue
		}

		var siblings []entry
		for siblingIndex, sibling := range entries {
			if sibling.tag == tag && siblingIndex != index {
				siblings = append(siblings, sibling)
			}
		}

		if method == "get" && isView(current.operation, path, siblings) {
			name, err := relativePath(path)
			if err != nil {
				return nil, summary{}, err
			}
			if views.Has(name) {
				return nil, summary{}, fmt.Errorf("duplicate view %s", name)
			}
			views.Set(name, catalogOperation)
			continue
		}

		if method == "post" && isRecordAction(path, siblings) {
			name, err := relativePath(path)
			if err != nil {
				return nil, summary{}, err
			}
			if actions.Has(name) {
				return nil, summary{}, fmt.Errorf("duplicate action %s", name)
			}
			actions.Set(name, catalogOperation)
			continue
		}

		kind := resourceOperation(method, path)
		resourceName := normalizeName(tag)
		title := tag
		if existing, ok := getObject(resources, resourceName); ok {
			existingOperations, _ := getObject(existing, "operations")
			if existingOperations.Has(kind) {
				pathParameters, _ := catalogOperation.Get("pathParameters")
				names, _ := pathParameters.([]any)
				if len(names) == 0 {
					return nil, summary{}, fmt.Errorf("%s has multiple %s operations", resourceName, kind)
				}
				key := names[len(names)-1].(string)
				resourceName = resourceName + "_by_" + normalizeName(key)
				title = tag + " by " + key
			}
		}
		resource, ok := getObject(resources, resourceName)
		if !ok {
			resource = jsonvalue.NewObject()
			resource.Set("operations", jsonvalue.NewObject())
			resource.Set("title", title)
			resources.Set(resourceName, resource)
		}
		resourceOperations, _ := getObject(resource, "operations")
		if resourceOperations.Has(kind) {
			return nil, summary{}, fmt.Errorf("%s has multiple %s operations", resourceName, kind)
		}
		resourceOperations.Set(kind, catalogOperation)
	}

	for _, name := range documents.Keys() {
		if !resources.Has(name) {
			return nil, summary{}, fmt.Errorf("documents belong to unknown resource %s", name)
		}
	}

	mapped := actions.Len() + issuingMaterials.Len() + reports.Len() + undocumented.Len() + views.Len()
	for _, name := range resources.Keys() {
		resource, _ := getObject(resources, name)
		resourceOperations, _ := getObject(resource, "operations")
		mapped += resourceOperations.Len()
	}
	for _, name := range documents.Keys() {
		group, _ := getObject(documents, name)
		mapped += group.Len()
	}
	if mapped != len(entries) {
		return nil, summary{}, fmt.Errorf("mapped %d of %d operations", mapped, len(entries))
	}

	api := jsonvalue.NewObject()
	api.Set("openapiVersion", openapiVersion)
	api.Set("serverUrl", serverURL)
	api.Set("title", title)
	api.Set("version", version)

	catalog := jsonvalue.NewObject()
	catalog.Set("actions", sortObject(actions))
	catalog.Set("api", api)
	catalog.Set("documentationUrl", documentationURL)
	catalog.Set("documents", sortObject(documents))
	catalog.Set("issuingMaterials", sortObject(issuingMaterials))
	catalog.Set("reports", sortObject(reports))
	catalog.Set("resources", sortObject(resources))
	catalog.Set("sourceUrl", openAPIURL)
	catalog.Set("undocumented", sortObject(undocumented))
	catalog.Set("views", sortObject(views))
	return catalog, summary{
		operations: len(entries),
		resources:  resources.Len(),
		views:      views.Len(),
		actions:    actions.Len(),
	}, nil
}

func componentSchemas(document *jsonvalue.Object) (*jsonvalue.Object, error) {
	components, err := field[*jsonvalue.Object](document, "components")
	if err != nil {
		return nil, err
	}
	schemas, err := field[*jsonvalue.Object](components, "schemas")
	if err != nil {
		return nil, err
	}
	for _, name := range schemas.Keys() {
		value, _ := schemas.Get(name)
		if _, err := asObject(value, "components.schemas."+name); err != nil {
			return nil, err
		}
	}
	return schemas, nil
}

func parseOperation(value any, location string) (*operation, error) {
	object, err := asObject(value, location)
	if err != nil {
		return nil, err
	}
	op := &operation{}
	if op.description, err = optionalField[string](object, "description", location); err != nil {
		return nil, err
	}
	if op.summary, err = optionalField[string](object, "summary", location); err != nil {
		return nil, err
	}
	op.requestBody, _ = object.Get("requestBody")
	if op.responses, err = field[*jsonvalue.Object](object, "responses"); err != nil {
		return nil, fmt.Errorf("%s: %w", location, err)
	}
	tags, err := field[[]any](object, "tags")
	if err != nil || len(tags) == 0 {
		return nil, fmt.Errorf("%s has no tag", location)
	}
	for _, tag := range tags {
		text, ok := tag.(string)
		if !ok {
			return nil, fmt.Errorf("%s has a tag that is not a string", location)
		}
		op.tags = append(op.tags, text)
	}
	parameters, err := optionalField[[]any](object, "parameters", location)
	if err != nil {
		return nil, err
	}
	if parameters != nil {
		for i, raw := range *parameters {
			parsed, err := parseParameter(raw, fmt.Sprintf("%s parameter %d", location, i))
			if err != nil {
				return nil, err
			}
			op.parameters = append(op.parameters, parsed)
		}
	}
	return op, nil
}

func parseParameter(value any, location string) (parameter, error) {
	object, err := asObject(value, location)
	if err != nil {
		return parameter{}, err
	}
	var result parameter
	if result.location, err = field[string](object, "in"); err != nil || !parameterLocations[result.location] {
		return parameter{}, fmt.Errorf("%s has an invalid location", location)
	}
	if result.name, err = field[string](object, "name"); err != nil {
		return parameter{}, fmt.Errorf("%s: %w", location, err)
	}
	description, err := optionalField[string](object, "description", location)
	if err != nil {
		return parameter{}, err
	}
	if description != nil {
		result.description = *description
	}
	required, err := optionalField[bool](object, "required", location)
	if err != nil {
		return parameter{}, err
	}
	result.required = required != nil && *required
	schema, err := optionalField[*jsonvalue.Object](object, "schema", location)
	if err != nil {
		return parameter{}, err
	}
	result.schema = jsonvalue.NewObject()
	if schema != nil {
		result.schema = *schema
	}
	return result, nil
}

func toCatalogOperation(current entry, components *jsonvalue.Object) (*jsonvalue.Object, error) {
	contentType, bodyRequired, requestSchema, err := requestSchema(current.operation.requestBody, components)
	if err != nil {
		return nil, err
	}
	pathParameters := []any{}
	queryParameters := []any{}
	for _, parameter := range current.operation.parameters {
		switch {
		case parameter.location == "path":
			pathParameters = append(pathParameters, parameter.name)
		case parameter.location == "query" && !omittedQueryParameters[parameter.name]:
			schemaType, err := field[string](parameter.schema, "type")
			if err != nil {
				schemaType = "unknown"
			}
			query := jsonvalue.NewObject()
			query.Set("description", parameter.description)
			query.Set("name", parameter.name)
			query.Set("required", parameter.required)
			query.Set("type", schemaType)
			for _, keyword := range parameterConstraints {
				if value, ok := parameter.schema.Get(keyword); ok {
					query.Set(keyword, value)
				}
			}
			queryParameters = append(queryParameters, query)
		}
	}
	var statuses []float64
	for _, key := range current.operation.responses.Keys() {
		if statusCode.MatchString(key) {
			status, err := strconv.ParseFloat(key, 64)
			if err != nil {
				return nil, err
			}
			statuses = append(statuses, status)
		}
	}
	slices.Sort(statuses)
	responseStatuses := make([]any, len(statuses))
	for i, status := range statuses {
		responseStatuses[i] = status
	}

	result := jsonvalue.NewObject()
	result.Set("bodyRequired", bodyRequired)
	result.Set("description", valueOr(current.operation.description, ""))
	result.Set("method", strings.ToUpper(current.method))
	result.Set("path", current.path)
	result.Set("pathParameters", pathParameters)
	result.Set("queryParameters", queryParameters)
	result.Set("requestContentType", contentType)
	result.Set("requestSchema", requestSchema)
	result.Set("responseStatuses", responseStatuses)
	result.Set("summary", valueOr(current.operation.summary, ""))
	return result, nil
}

// requestSchema returns the request content type, whether a body is required,
// and the JSON request schema with the components it references.
func requestSchema(requestBody any, components *jsonvalue.Object) (any, bool, any, error) {
	body, ok := requestBody.(*jsonvalue.Object)
	if !ok {
		return nil, false, nil, nil
	}
	content, ok := getObject(body, "content")
	if !ok {
		return nil, false, nil, nil
	}
	for _, contentType := range content.Keys() {
		mediaType, ok := getObject(content, contentType)
		if !ok {
			return nil, false, nil, nil
		}
		if schema, present := mediaType.Get("schema"); present {
			if _, ok := schema.(*jsonvalue.Object); !ok {
				return nil, false, nil, nil
			}
		}
	}
	required := false
	if value, present := body.Get("required"); present {
		flag, ok := value.(bool)
		if !ok {
			return nil, false, nil, nil
		}
		required = flag
	}

	var contentType any
	if content.Has("application/json") {
		contentType = "application/json"
	} else if content.Len() > 0 {
		contentType = content.Keys()[0]
	}
	if contentType != "application/json" {
		return contentType, required, nil, nil
	}
	mediaType, _ := getObject(content, "application/json")
	schema, ok := getObject(mediaType, "schema")
	if !ok {
		return contentType, required, nil, nil
	}
	withComponents, err := addReferencedSchemas(schema, components)
	if err != nil {
		return nil, false, nil, err
	}
	return contentType, required, withComponents, nil
}

func addReferencedSchemas(schema *jsonvalue.Object, components *jsonvalue.Object) (*jsonvalue.Object, error) {
	var references []string
	collectReferences(schema, &references)
	var processed []string
	for len(references) > len(processed) {
		for _, name := range references {
			if slices.Contains(processed, name) {
				continue
			}
			component, ok := components.Get(name)
			if !ok {
				return nil, fmt.Errorf("request schema references missing component %s", name)
			}
			processed = append(processed, name)
			collectReferences(component, &references)
		}
	}
	if len(processed) == 0 {
		return schema, nil
	}

	sortNames(processed)
	schemas := jsonvalue.NewObject()
	for _, name := range processed {
		component, _ := components.Get(name)
		schemas.Set(name, component)
	}
	componentsObject := jsonvalue.NewObject()
	componentsObject.Set("schemas", schemas)
	result := jsonvalue.NewObject()
	for _, key := range schema.Keys() {
		value, _ := schema.Get(key)
		result.Set(key, value)
	}
	result.Set("components", componentsObject)
	return result, nil
}

func collectReferences(value any, references *[]string) {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			collectReferences(item, references)
		}
	case *jsonvalue.Object:
		if reference, ok := value.Get("$ref"); ok {
			if text, ok := reference.(string); ok && strings.HasPrefix(text, schemaRefPrefix) {
				name := strings.TrimPrefix(text, schemaRefPrefix)
				if !slices.Contains(*references, name) {
					*references = append(*references, name)
				}
			}
		}
		for _, key := range value.Keys() {
			item, _ := value.Get(key)
			collectReferences(item, references)
		}
	}
}

func isParameterSegment(segment string) bool {
	return strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}")
}

func relativePath(path string) (string, error) {
	if !strings.HasPrefix(path, apiPrefix) {
		return "", fmt.Errorf("%s is outside %s", path, apiPrefix)
	}
	return strings.TrimPrefix(path, apiPrefix), nil
}

func hasQueryParameter(op *operation, name string) bool {
	return slices.ContainsFunc(op.parameters, func(parameter parameter) bool {
		return parameter.location == "query" && strings.ToLower(parameter.name) == name
	})
}

func resourceOperation(method, path string) string {
	switch method {
	case "delete":
		return "delete"
	case "patch":
		return "update"
	case "post":
		return "create"
	}
	if slices.ContainsFunc(strings.Split(path, "/"), isParameterSegment) {
		return "get"
	}
	return "list"
}

func isView(op *operation, path string, siblings []entry) bool {
	if hasQueryParameter(op, "fields") {
		return false
	}
	segments := strings.Split(path, "/")
	if !isParameterSegment(segments[len(segments)-1]) {
		return true
	}
	parent := strings.Join(segments[:len(segments)-1], "/")
	return !slices.ContainsFunc(siblings, func(sibling entry) bool {
		return sibling.method == "get" && sibling.path == parent && hasQueryParameter(sibling.operation, "fields")
	})
}

func isRecordAction(path string, siblings []entry) bool {
	segments := strings.Split(path, "/")
	last := segments[len(segments)-1]
	parent := ""
	if len(segments) > 1 {
		parent = segments[len(segments)-2]
	}
	if isParameterSegment(last) || !isParameterSegment(parent) {
		return false
	}
	return !slices.ContainsFunc(siblings, func(sibling entry) bool {
		return slices.Contains(strings.Split(sibling.path, "/"), last)
	})
}

func documentOwner(path string) (string, string, error) {
	relative, err := relativePath(path)
	if err != nil {
		return "", "", err
	}
	segments := strings.Split(relative, "/")
	index := -1
	for i, segment := range segments {
		if segment == "documents" {
			index = i
		}
	}
	owner := ""
	if index > 0 {
		for _, segment := range segments[:index] {
			if !isParameterSegment(segment) {
				owner = segment
			}
		}
	}
	if index < 1 || owner == "" {
		return "", "", fmt.Errorf("cannot find the record that owns %s", path)
	}
	return normalizeName(owner), strings.Join(segments[index+1:], "/"), nil
}

func internalName(method, path string) (string, error) {
	relative, err := relativePath(path)
	if err != nil {
		return "", err
	}
	return normalizeName(method + "_" + relative), nil
}

func normalizeName(value string) string {
	value = camelBoundary.ReplaceAllString(value, "${1}_${2}")
	value = nonAlphanumeric.ReplaceAllString(value, "_")
	return strings.ToLower(strings.Trim(value, "_"))
}

// sortNames sorts like JavaScript's localeCompare, which the TypeScript
// generator used, so regenerated catalogs keep their order.
func sortNames(names []string) {
	sort.SliceStable(names, func(i, j int) bool { return collator.CompareString(names[i], names[j]) < 0 })
}

func sortObject(object *jsonvalue.Object) *jsonvalue.Object {
	names := slices.Clone(object.Keys())
	sortNames(names)
	sorted := jsonvalue.NewObject()
	for _, name := range names {
		value, _ := object.Get(name)
		sorted.Set(name, value)
	}
	return sorted
}

func asObject(value any, location string) (*jsonvalue.Object, error) {
	object, ok := value.(*jsonvalue.Object)
	if !ok {
		return nil, fmt.Errorf("%s must be an object", location)
	}
	return object, nil
}

func getObject(object *jsonvalue.Object, key string) (*jsonvalue.Object, bool) {
	value, _ := object.Get(key)
	result, ok := value.(*jsonvalue.Object)
	return result, ok
}

func field[T any](object *jsonvalue.Object, key string) (T, error) {
	var zero T
	value, ok := object.Get(key)
	if !ok {
		return zero, fmt.Errorf("missing %s", key)
	}
	typed, ok := value.(T)
	if !ok {
		return zero, fmt.Errorf("%s has the wrong type", key)
	}
	return typed, nil
}

func optionalField[T any](object *jsonvalue.Object, key, location string) (*T, error) {
	value, ok := object.Get(key)
	if !ok {
		return nil, nil
	}
	typed, ok := value.(T)
	if !ok {
		return nil, fmt.Errorf("%s: %s has the wrong type", location, key)
	}
	return &typed, nil
}

func valueOr(value *string, fallback string) string {
	if value == nil {
		return fallback
	}
	return *value
}

func truthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case float64:
		return value != 0 && !math.IsNaN(value)
	case string:
		return value != ""
	default:
		return true
	}
}
