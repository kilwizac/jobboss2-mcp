package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

const document = `{
  "openapi": "3.0.1",
  "info": {"title": "JobBOSS² Public API v2", "version": "v2"},
  "servers": [{"url": "https://api.example.com"}],
  "components": {"schemas": {
    "OrderCreate": {"type": "object", "properties": {"lines": {"type": "array", "items": {"$ref": "#/components/schemas/LineCreate"}}}, "additionalProperties": false},
    "LineCreate": {"type": "object", "properties": {"partNumber": {"type": "string"}}, "additionalProperties": false},
    "Unused": {"type": "object"}
  }},
  "paths": {
    "/api/v2/orders": {
      "get": {"tags": ["Orders"], "summary": "List orders", "parameters": [{"in": "query", "name": "fields", "schema": {"type": "string"}}, {"in": "query", "name": "useCompanyTime", "schema": {"type": "boolean"}}], "responses": {"200": {}, "default": {}}},
      "post": {"tags": ["Orders"], "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/OrderCreate"}}}}, "responses": {"201": {}, "400": {}}}
    },
    "/api/v2/orders/{orderNumber}": {
      "get": {"tags": ["Orders"], "parameters": [{"in": "path", "name": "orderNumber", "required": true}, {"in": "query", "name": "fields"}], "responses": {"200": {}}},
      "delete": {"tags": ["Orders"], "parameters": [{"in": "path", "name": "orderNumber", "required": true}], "responses": {"204": {}}}
    },
    "/api/v2/orders/{orderNumber}/copy": {
      "post": {"tags": ["Orders"], "parameters": [{"in": "path", "name": "orderNumber"}], "responses": {"200": {}}}
    },
    "/api/v2/orders/backlog-summary": {
      "get": {"tags": ["Orders"], "parameters": [{"in": "query", "name": "groupBy", "description": "Grouping", "required": true, "schema": {"type": "string"}}], "responses": {"200": {}}}
    },
    "/api/v2/orders/{orderNumber}/documents": {
      "get": {"tags": ["Documents"], "parameters": [{"in": "path", "name": "orderNumber"}], "responses": {"200": {}}},
      "post": {"tags": ["Documents"], "parameters": [{"in": "path", "name": "orderNumber"}], "requestBody": {"content": {"multipart/form-data": {"schema": {"type": "object"}}}}, "responses": {"201": {}}}
    },
    "/api/v2/orders/{orderNumber}/documents/{repositoryId}": {
      "delete": {"tags": ["Documents"], "parameters": [{"in": "path", "name": "orderNumber"}, {"in": "path", "name": "repositoryId"}], "responses": {"204": {}}}
    },
    "/api/v2/routings/{jobNumber}/{stepNumber}": {
      "patch": {"tags": ["Routings"], "parameters": [{"in": "path", "name": "jobNumber"}, {"in": "path", "name": "stepNumber"}], "responses": {"200": {}}}
    },
    "/api/v2/routings/{uniqueID}": {
      "patch": {"tags": ["Routings"], "parameters": [{"in": "path", "name": "uniqueID"}], "responses": {"200": {}}}
    },
    "/api/v2/issuing-materials/bin-locations": {
      "get": {"tags": ["Issuing Materials"], "responses": {"200": {}}}
    },
    "/api/v2/issuing-materials/transfer": {
      "post": {"tags": ["Issuing Materials"], "responses": {"200": {}}}
    },
    "/api/v2/reports": {"post": {"tags": ["Reports"], "requestBody": {"content": {"application/json": {"schema": {}}}}, "responses": {"200": {}}}},
    "/api/v2/reports/{requestId}": {"get": {"tags": ["Reports"], "parameters": [{"in": "path", "name": "requestId"}], "responses": {"200": {}}}},
    "/api/v2/shopview/filters": {"get": {"tags": ["ShopView"], "responses": {"200": {}}}}
  }
}`

func TestGenerateGroupsOperations(t *testing.T) {
	generated, counts, err := generate([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	if counts != (summary{operations: 16, resources: 3, views: 1, actions: 1}) {
		t.Errorf("summary = %+v", counts)
	}
	encoded, err := jsonvalue.Marshal(generated)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := catalog.Parse(encoded)
	if err != nil {
		t.Fatalf("generated catalog does not load: %v", err)
	}

	if got := strings.Join(parsed.Resources.Names(), ","); got != "orders,routings,routings_by_unique_id" {
		t.Errorf("resources = %s", got)
	}
	resource, _ := parsed.Resources.Get("routings_by_unique_id")
	if resource.Title != "Routings by uniqueID" || resource.Operations.Update == nil {
		t.Errorf("routings_by_unique_id = %+v", resource)
	}
	orders, _ := parsed.Resources.Get("orders")
	if orders.Operations.List == nil || orders.Operations.Get == nil || orders.Operations.Create == nil || orders.Operations.Delete == nil {
		t.Errorf("orders operations = %+v", orders.Operations)
	}
	if got := strings.Join(parsed.Views.Names(), ","); got != "orders/backlog-summary" {
		t.Errorf("views = %s", got)
	}
	if got := strings.Join(parsed.Actions.Names(), ","); got != "orders/{orderNumber}/copy" {
		t.Errorf("actions = %s", got)
	}
	if documents, ok := parsed.Documents.Get("orders"); !ok || documents.Attach == nil || documents.Detach == nil || documents.List == nil {
		t.Errorf("documents = %+v", documents)
	}
	if got := strings.Join(parsed.IssuingMaterials.Names(), ","); got != "list_bin_locations,transfer_stock_to_job" {
		t.Errorf("issuing materials = %s", got)
	}
	if got := strings.Join(parsed.Reports.Names(), ","); got != "create,get" {
		t.Errorf("reports = %s", got)
	}
	if got := strings.Join(parsed.Undocumented.Names(), ","); got != "get_shopview_filters" {
		t.Errorf("undocumented = %s", got)
	}

	list := orders.Operations.List
	if len(list.QueryParameters) != 1 || list.QueryParameters[0].Name != "fields" || list.QueryParameters[0].Type != "string" {
		t.Errorf("list query parameters = %+v", list.QueryParameters)
	}
	if list.Summary != "List orders" || len(list.ResponseStatuses) != 1 || list.ResponseStatuses[0] != 200 {
		t.Errorf("list = %+v", list)
	}
	view, _ := parsed.Views.Get("orders/backlog-summary")
	if parameter := view.QueryParameters[0]; parameter.Description != "Grouping" || !parameter.Required {
		t.Errorf("view parameter = %+v", parameter)
	}

	create := orders.Operations.Create
	if !create.BodyRequired || *create.RequestContentType != "application/json" {
		t.Errorf("create = %+v", create)
	}
	want := `{"$ref":"#/components/schemas/OrderCreate","components":{"schemas":{"LineCreate":{"type":"object","properties":{"partNumber":{"type":"string"}},"additionalProperties":false},"OrderCreate":{"type":"object","properties":{"lines":{"type":"array","items":{"$ref":"#/components/schemas/LineCreate"}}},"additionalProperties":false}}}}`
	if got := string(create.RequestSchema); got != want {
		t.Errorf("request schema =\n%s\nwant\n%s", got, want)
	}
	documents, _ := parsed.Documents.Get("orders")
	if *documents.Attach.RequestContentType != "multipart/form-data" || documents.Attach.HasRequestSchema() {
		t.Errorf("attach = %+v", documents.Attach)
	}
}

func TestGenerateRejectsOperationsThatDoNotFit(t *testing.T) {
	cases := map[string]string{
		"unsupported methods": `"/api/v2/orders": {"put": {"tags": ["Orders"], "responses": {}}}`,
		"no tag":              `"/api/v2/orders": {"get": {"tags": [], "responses": {}}}`,
		"missing component":   `"/api/v2/orders": {"post": {"tags": ["Orders"], "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Missing"}}}}, "responses": {}}}`,
		"multiple list":       `"/api/v2/orders": {"get": {"tags": ["Orders"], "parameters": [{"in": "query", "name": "fields"}], "responses": {}}}, "/api/v2/order-list": {"get": {"tags": ["Orders"], "parameters": [{"in": "query", "name": "fields"}], "responses": {}}}`,
		"unknown document":    `"/api/v2/orders/{orderNumber}/documents/{repositoryId}/extra": {"get": {"tags": ["Documents"], "responses": {}}}`,
		"orphan documents":    `"/api/v2/quotes/{quoteNumber}/documents": {"get": {"tags": ["Documents"], "responses": {}}}`,
		"outside prefix":      `"/api/v1/orders/backlog": {"get": {"tags": ["Orders"], "responses": {}}}`,
	}
	for name, paths := range cases {
		source := `{"openapi":"3.0.1","info":{"title":"t","version":"v2"},"servers":[{"url":"https://api.example.com"}],"components":{"schemas":{}},"paths":{` + paths + "}}"
		if _, _, err := generate([]byte(source)); err == nil {
			t.Errorf("%s: generate() succeeded, want an error", name)
		}
	}
}

func TestGenerateSeparatesListsThatShareATag(t *testing.T) {
	source := `{"openapi":"3.0.4","info":{"title":"t","version":"v2"},"servers":[{"url":"https://api.example.com"}],"components":{"schemas":{}},"paths":{
		"/api/v2/ap-check-details": {"get": {"tags": ["AP Checks"], "parameters": [{"in": "query", "name": "fields"}], "responses": {}}},
		"/api/v2/ap-checks": {"get": {"tags": ["AP Checks"], "parameters": [{"in": "query", "name": "fields"}], "responses": {}}},
		"/api/v2/ap-checks/{checkNumber}": {"get": {"tags": ["AP Checks"], "parameters": [{"in": "path", "name": "checkNumber"}, {"in": "query", "name": "fields"}], "responses": {}}}
	}}`
	parsed := generateCatalog(t, source)
	if got := strings.Join(parsed.Resources.Names(), ","); got != "ap_check_details,ap_checks" {
		t.Errorf("resources = %s", got)
	}
	if list := parsed.ResourceOperation("ap_checks", "list"); list == nil || list.Path != "/api/v2/ap-checks" {
		t.Errorf("ap_checks.list = %+v", list)
	}
	if parsed.ResourceOperation("ap_checks", "get") == nil {
		t.Error("ap_checks lost its get operation")
	}
	if details, _ := parsed.Resources.Get("ap_check_details"); details.Title != "AP Check Details" || details.Operations.List == nil {
		t.Errorf("ap_check_details = %+v", details)
	}
}

func TestGenerateKeepsParameterConstraints(t *testing.T) {
	source := `{"openapi":"3.0.4","info":{"title":"t","version":"v2"},"servers":[{"url":"https://api.example.com"}],"components":{"schemas":{}},"paths":{
		"/api/v2/orders/backlog-summary": {"get": {"tags": ["Orders"], "parameters": [
			{"in": "query", "name": "groupBy", "schema": {"type": "string", "enum": ["customer", "job"], "default": "customer"}},
			{"in": "query", "name": "take", "schema": {"type": "integer", "format": "int32", "minimum": 1, "maximum": 100, "default": 25}},
			{"in": "query", "name": "customerCode", "schema": {"type": "string"}}
		], "responses": {}}}
	}}`
	view, _ := generateCatalog(t, source).Views.Get("orders/backlog-summary")
	groupBy, take, customerCode := view.QueryParameters[0], view.QueryParameters[1], view.QueryParameters[2]
	if groupBy.Default != "customer" || !slices.Equal(groupBy.Enum, []any{"customer", "job"}) || groupBy.Maximum != nil || groupBy.Minimum != nil {
		t.Errorf("groupBy = %+v", groupBy)
	}
	if take.Default != 25.0 || take.Minimum == nil || *take.Minimum != 1 || take.Maximum == nil || *take.Maximum != 100 || take.Enum != nil {
		t.Errorf("take = %+v", take)
	}
	if customerCode.Default != nil || customerCode.Enum != nil {
		t.Errorf("customerCode = %+v", customerCode)
	}
}

func generateCatalog(t *testing.T, source string) *catalog.Catalog {
	t.Helper()
	generated, _, err := generate([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := jsonvalue.Marshal(generated)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := catalog.Parse(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestNormalizeName(t *testing.T) {
	for input, want := range map[string]string{
		"AP Invoices":           "ap_invoices",
		"ARInvoiceDetails":      "arinvoice_details",
		"Issuing Materials":     "issuing_materials",
		"uniqueID":              "unique_id",
		"get_shopview/kpi-jobs": "get_shopview_kpi_jobs",
		"__Quote Line Items__":  "quote_line_items",
	} {
		if got := normalizeName(input); got != want {
			t.Errorf("normalizeName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSortNamesMatchesLocaleCompare(t *testing.T) {
	names := []string{"customers/sales-summary", "customers/{customerCode}/snapshot", "ar_invoices", "ap_invoices", "B", "a", "A", "b"}
	sortNames(names)
	want := "a,A,ap_invoices,ar_invoices,b,B,customers/{customerCode}/snapshot,customers/sales-summary"
	if got := strings.Join(names, ","); got != want {
		t.Errorf("sortNames() = %s, want %s", got, want)
	}
}
