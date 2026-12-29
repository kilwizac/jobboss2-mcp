// Package catalog exposes the JobBOSS² API v2 operations generated from ECI's OpenAPI
// document by cmd/sync-openapi.
package catalog

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed catalog.json
var catalogJSON []byte

// QueryParameter describes one documented query parameter. Default, Enum,
// Maximum, and Minimum are nil when ECI does not document them.
type QueryParameter struct {
	Description string   `json:"description"`
	Name        string   `json:"name"`
	Required    bool     `json:"required"`
	Type        string   `json:"type"`
	Default     any      `json:"default"`
	Enum        []any    `json:"enum"`
	Maximum     *float64 `json:"maximum"`
	Minimum     *float64 `json:"minimum"`
}

// Operation describes one API operation. Its JSON form is the operation
// specification that jobboss2_describe_resource returns.
type Operation struct {
	BodyRequired       bool             `json:"bodyRequired"`
	Description        string           `json:"description"`
	Method             string           `json:"method"`
	Path               string           `json:"path"`
	PathParameters     []string         `json:"pathParameters"`
	QueryParameters    []QueryParameter `json:"queryParameters"`
	RequestContentType *string          `json:"requestContentType"`
	RequestSchema      json.RawMessage  `json:"requestSchema"`
	ResponseStatuses   []int            `json:"responseStatuses"`
	Summary            string           `json:"summary"`
}

// HasRequestSchema reports whether the operation documents a JSON request schema.
func (o *Operation) HasRequestSchema() bool {
	return len(o.RequestSchema) > 0 && string(o.RequestSchema) != "null"
}

// Key identifies the operation by method and path.
func (o *Operation) Key() string {
	return o.Method + " " + o.Path
}

// ResourceOperationNames lists resource operation kinds in the order the server
// reports them.
var ResourceOperationNames = []string{"create", "delete", "get", "list", "update"}

// ResourceOperations holds the record operations of one resource.
type ResourceOperations struct {
	Create *Operation `json:"create,omitempty"`
	Delete *Operation `json:"delete,omitempty"`
	Get    *Operation `json:"get,omitempty"`
	List   *Operation `json:"list,omitempty"`
	Update *Operation `json:"update,omitempty"`
}

// Lookup returns the operation of the given kind, or nil.
func (r *ResourceOperations) Lookup(name string) *Operation {
	switch name {
	case "create":
		return r.Create
	case "delete":
		return r.Delete
	case "get":
		return r.Get
	case "list":
		return r.List
	case "update":
		return r.Update
	default:
		return nil
	}
}

// Resource is a group of record operations that share an API tag.
type Resource struct {
	Operations ResourceOperations `json:"operations"`
	Title      string             `json:"title"`
}

// DocumentOperationNames lists document operation kinds in the order the server
// reports them.
var DocumentOperationNames = []string{"attach", "detach", "list"}

// DocumentOperations holds the document operations of one resource.
type DocumentOperations struct {
	Attach *Operation `json:"attach"`
	Detach *Operation `json:"detach"`
	List   *Operation `json:"list"`
}

// Lookup returns the operation of the given kind, or nil.
func (d *DocumentOperations) Lookup(name string) *Operation {
	switch name {
	case "attach":
		return d.Attach
	case "detach":
		return d.Detach
	case "list":
		return d.List
	default:
		return nil
	}
}

// API describes the OpenAPI document the catalog came from.
type API struct {
	OpenAPIVersion string `json:"openapiVersion"`
	ServerURL      string `json:"serverUrl"`
	Title          string `json:"title"`
	Version        string `json:"version"`
}

// Map is a JSON object that keeps the key order of the catalog file.
type Map[T any] struct {
	keys   []string
	values map[string]T
}

// Names returns the keys in catalog order. Callers must not modify the result.
func (m *Map[T]) Names() []string {
	return m.keys
}

// Get returns the value stored under name.
func (m *Map[T]) Get(name string) (T, bool) {
	value, ok := m.values[name]
	return value, ok
}

// Len returns the number of entries.
func (m *Map[T]) Len() int {
	return len(m.keys)
}

// UnmarshalJSON implements json.Unmarshaler.
func (m *Map[T]) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return fmt.Errorf("catalog: expected an object")
	}
	m.keys = nil
	m.values = map[string]T{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key := token.(string)
		var value T
		if err := decoder.Decode(&value); err != nil {
			return fmt.Errorf("catalog: %s: %w", key, err)
		}
		if _, ok := m.values[key]; ok {
			return fmt.Errorf("catalog: duplicate key %s", key)
		}
		m.keys = append(m.keys, key)
		m.values[key] = value
	}
	_, err := decoder.Token()
	return err
}

// Catalog is the full set of API operations.
type Catalog struct {
	Actions          Map[*Operation]          `json:"actions"`
	API              API                      `json:"api"`
	DocumentationURL string                   `json:"documentationUrl"`
	Documents        Map[*DocumentOperations] `json:"documents"`
	IssuingMaterials Map[*Operation]          `json:"issuingMaterials"`
	Reports          Map[*Operation]          `json:"reports"`
	Resources        Map[*Resource]           `json:"resources"`
	SourceURL        string                   `json:"sourceUrl"`
	Undocumented     Map[*Operation]          `json:"undocumented"`
	Views            Map[*Operation]          `json:"views"`
}

// Default is the catalog embedded in the binary.
var Default = mustParse(catalogJSON)

func mustParse(data []byte) *Catalog {
	catalog, err := Parse(data)
	if err != nil {
		panic(err)
	}
	return catalog
}

// Parse decodes and checks a catalog file.
func Parse(data []byte) (*Catalog, error) {
	var catalog Catalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if err := catalog.check(); err != nil {
		return nil, err
	}
	return &catalog, nil
}

func (c *Catalog) check() error {
	for _, url := range []string{c.API.ServerURL, c.DocumentationURL, c.SourceURL} {
		if !strings.HasPrefix(url, "https://") {
			return fmt.Errorf("catalog: %q is not an HTTPS URL", url)
		}
	}
	for _, operation := range c.Operations() {
		if operation == nil {
			return fmt.Errorf("catalog: missing operation")
		}
		switch operation.Method {
		case "GET", "POST", "PATCH", "DELETE":
		default:
			return fmt.Errorf("catalog: unsupported method %s %s", operation.Method, operation.Path)
		}
		if !strings.HasPrefix(operation.Path, "/") {
			return fmt.Errorf("catalog: path %q must start with /", operation.Path)
		}
		if operation.PathParameters == nil || operation.QueryParameters == nil || operation.ResponseStatuses == nil {
			return fmt.Errorf("catalog: %s is incomplete", operation.Key())
		}
	}
	return nil
}

// Operations returns every operation in the catalog.
func (c *Catalog) Operations() []*Operation {
	var operations []*Operation
	for _, name := range c.Resources.Names() {
		resource, _ := c.Resources.Get(name)
		for _, kind := range ResourceOperationNames {
			if operation := resource.Operations.Lookup(kind); operation != nil {
				operations = append(operations, operation)
			}
		}
	}
	for _, name := range c.Documents.Names() {
		documents, _ := c.Documents.Get(name)
		operations = append(operations, documents.Attach, documents.Detach, documents.List)
	}
	for _, group := range []*Map[*Operation]{&c.Actions, &c.IssuingMaterials, &c.Reports, &c.Undocumented, &c.Views} {
		for _, name := range group.Names() {
			operation, _ := group.Get(name)
			operations = append(operations, operation)
		}
	}
	return operations
}

// ResourceNamesWith returns the names of resources that support the operation
// kind, in catalog order. An empty kind returns every resource.
func (c *Catalog) ResourceNamesWith(kind string) []string {
	var names []string
	for _, name := range c.Resources.Names() {
		resource, _ := c.Resources.Get(name)
		if kind == "" || resource.Operations.Lookup(kind) != nil {
			names = append(names, name)
		}
	}
	return names
}

// IssuingMaterialLookupNames returns the issuing-material list operations.
func (c *Catalog) IssuingMaterialLookupNames() []string {
	var names []string
	for _, name := range c.IssuingMaterials.Names() {
		if strings.HasPrefix(name, "list_") {
			names = append(names, name)
		}
	}
	return names
}

// ResourceOperation returns a resource operation, or nil when it does not exist.
func (c *Catalog) ResourceOperation(resourceName, kind string) *Operation {
	resource, ok := c.Resources.Get(resourceName)
	if !ok {
		return nil
	}
	return resource.Operations.Lookup(kind)
}

// DocumentOperation returns a document operation, or nil when it does not exist.
func (c *Catalog) DocumentOperation(resourceName, kind string) *Operation {
	documents, ok := c.Documents.Get(resourceName)
	if !ok {
		return nil
	}
	return documents.Lookup(kind)
}
