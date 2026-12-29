package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kilwizac/jobboss2-mcp/internal/config"
	"github.com/kilwizac/jobboss2-mcp/internal/jobboss2"
)

type recordedRequest struct {
	method      string
	url         string
	contentType string
	body        []byte
}

type fakeAPI struct {
	mu       sync.Mutex
	requests []recordedRequest
	respond  func(request *http.Request) *http.Response
}

func (f *fakeAPI) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		var err error
		if body, err = io.ReadAll(request.Body); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	f.requests = append(f.requests, recordedRequest{
		method:      request.Method,
		url:         request.URL.String(),
		contentType: request.Header.Get("Content-Type"),
		body:        body,
	})
	f.mu.Unlock()
	if f.respond != nil {
		if response := f.respond(request); response != nil {
			return response, nil
		}
	}
	return response(200, `{}`), nil
}

func (f *fakeAPI) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type testConfig func(*config.Config)

func allowWrites(cfg *config.Config)        { cfg.AllowWrites = true }
func enableUndocumented(cfg *config.Config) { cfg.EnableUndocumented = true }

func connect(t *testing.T, api *fakeAPI, options ...testConfig) *mcp.ClientSession {
	t.Helper()
	baseURL, _ := url.Parse("https://api.example.com/")
	cfg := &config.Config{
		Auth:           config.Auth{AccessToken: "test-token"},
		BaseURL:        baseURL,
		RequestTimeout: 5 * time.Second,
	}
	for _, option := range options {
		option(cfg)
	}
	httpClient := jobboss2.NewHTTPClient()
	httpClient.Transport = api
	server := New(cfg, Options{HTTPClient: httpClient, Logger: log.New(io.Discard, "", 0)})

	ctx := context.Background()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "jobboss2-mcp-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = serverSession.Wait()
	})
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, arguments string) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: json.RawMessage(arguments),
	})
	if err != nil {
		t.Fatalf("CallTool(%s) error: %v", name, err)
	}
	return result
}

func canonical(t *testing.T, value any) string {
	t.Helper()
	var data []byte
	switch value := value.(type) {
	case string:
		data = []byte(value)
	case []byte:
		data = value
	default:
		var err error
		if data, err = json.Marshal(value); err != nil {
			t.Fatal(err)
		}
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("invalid JSON %s: %v", data, err)
	}
	encoded, _ := json.Marshal(decoded)
	return string(encoded)
}

func text(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) != 1 {
		t.Fatalf("content = %v, want one item", result.Content)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content = %T, want text", result.Content[0])
	}
	return content.Text
}

func expectError(t *testing.T, result *mcp.CallToolResult, errorType, message string) {
	t.Helper()
	if !result.IsError {
		t.Fatalf("result is not an error: %s", text(t, result))
	}
	var payload struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(text(t, result)), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Error.Type != errorType || !strings.Contains(payload.Error.Message, message) {
		t.Errorf("error = %+v, want %s containing %q", payload.Error, errorType, message)
	}
}

func TestListsToolsAndDescribesResourcesWithoutAPIRequests(t *testing.T) {
	api := &fakeAPI{}
	session := connect(t, api)

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Name == "jobboss2_describe_resource" {
			if got := canonical(t, tool.OutputSchema); !strings.Contains(got, `"result":{"type":"object"}`) {
				t.Errorf("describe output schema = %s", got)
			}
		}
	}
	want := []string{
		"jobboss2_attach_document", "jobboss2_create", "jobboss2_create_report", "jobboss2_delete",
		"jobboss2_describe_resource", "jobboss2_detach_document", "jobboss2_get", "jobboss2_get_report",
		"jobboss2_get_view", "jobboss2_issuing_materials_lookup", "jobboss2_list", "jobboss2_list_documents",
		"jobboss2_run_action", "jobboss2_transfer_stock_to_job", "jobboss2_update",
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Errorf("tools = %v", names)
	}

	result := callTool(t, session, "jobboss2_describe_resource", `{"operation":"get","resource":"customers"}`)
	if result.IsError {
		t.Fatalf("describe failed: %s", text(t, result))
	}
	if text(t, result) != canonicalOrder(t, result.StructuredContent) {
		t.Errorf("text and structured content differ")
	}
	got := canonical(t, result.StructuredContent)
	for _, fragment := range []string{
		`"name":"customers"`, `"operation":"get"`, `"method":"GET"`,
		`"path":"/api/v2/customers/{customerCode}"`, `"pathParameters":["customerCode"]`,
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("describe result %s lacks %s", got, fragment)
		}
	}

	view := callTool(t, session, "jobboss2_describe_resource", `{"view":"orders/backlog-summary"}`)
	if got := canonical(t, view.StructuredContent); !strings.Contains(got, `"path":"/api/v2/orders/backlog-summary"`) || !strings.Contains(got, `"view":"orders/backlog-summary"`) {
		t.Errorf("view description = %s", got)
	}

	if got := canonical(t, view.StructuredContent); !strings.Contains(got, `"default":"customer"`) || !strings.Contains(got, `"enum":["customer","job",`) || !strings.Contains(got, `"maximum":100,"minimum":1`) {
		t.Errorf("view description lacks parameter constraints: %s", got)
	}

	expectError(t, callTool(t, session, "jobboss2_describe_resource", `{"resource":"quotes","view":"orders/backlog-summary"}`),
		"invalid_input", "Provide only one of resource, action, or view")
	expectError(t, callTool(t, session, "jobboss2_describe_resource", `{"resource":"nope"}`),
		"invalid_input", "/resource must be equal to one of the allowed values")
	if len(api.recorded()) != 0 {
		t.Errorf("describe made %d API requests", len(api.recorded()))
	}
}

// canonicalOrder re-encodes structured content without reordering keys.
func canonicalOrder(t *testing.T, value any) string {
	t.Helper()
	raw, ok := value.(json.RawMessage)
	if ok {
		return string(raw)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestListSerializesFilters(t *testing.T) {
	api := &fakeAPI{respond: func(*http.Request) *http.Response {
		return response(200, `{"Data":[{"customerCode":"ACME"}]}`)
	}}
	session := connect(t, api)

	result := callTool(t, session, "jobboss2_list", `{
		"fields": ["customerCode"],
		"filters": {"customerCode[in]": ["ACME", "ECI"], "customerName[cont]": "Steel"},
		"includeTotalCount": true,
		"resource": "customers",
		"take": 25
	}`)
	if result.IsError {
		t.Fatalf("list failed: %s", text(t, result))
	}
	if got, want := text(t, result), `{"data":{"Data":[{"customerCode":"ACME"}]},"status":200}`; got != want {
		t.Errorf("text = %s, want %s", got, want)
	}
	if got, want := canonical(t, result.StructuredContent), canonical(t, `{"data":{"Data":[{"customerCode":"ACME"}]},"status":200}`); got != want {
		t.Errorf("structured content = %s", got)
	}
	requests := api.recorded()
	if len(requests) != 1 || requests[0].url != "https://api.example.com/api/v2/customers?fields=customerCode&take=25&includeTotalCount=true&customerCode%5Bin%5D=ACME%7CECI&customerName%5Bcont%5D=Steel" {
		t.Errorf("requests = %+v", requests)
	}
}

func TestBlocksWritesBeforeAPIRequests(t *testing.T) {
	api := &fakeAPI{}
	session := connect(t, api)
	calls := []struct{ name, arguments string }{
		{"jobboss2_create", `{"data":{},"resource":"customers"}`},
		{"jobboss2_update", `{"data":{},"keys":{"customerCode":"A"},"resource":"customers"}`},
		{"jobboss2_delete", `{"keys":{"orderNumber":"1001"},"resource":"orders"}`},
		{"jobboss2_run_action", `{"action":"quotes/{quoteNumber}/copy","keys":{"quoteNumber":"Q1"}}`},
		{"jobboss2_attach_document", `{"keys":{"partNumber":"P1"},"repositoryId":7,"resource":"estimates"}`},
		{"jobboss2_detach_document", `{"keys":{"partNumber":"P1","repositoryId":7},"resource":"estimates"}`},
		{"jobboss2_transfer_stock_to_job", `{"data":{}}`},
		{"jobboss2_create_report", `{}`},
	}
	for _, call := range calls {
		expectError(t, callTool(t, session, call.name, call.arguments), "invalid_input", "JOBBOSS2_ALLOW_WRITES=true")
	}
	if len(api.recorded()) != 0 {
		t.Errorf("blocked writes made %d API requests", len(api.recorded()))
	}
}

func TestDeletesAndRunsValidatedActionsWhenWritesAreEnabled(t *testing.T) {
	api := &fakeAPI{respond: func(*http.Request) *http.Response { return response(200, `{"data":null}`) }}
	session := connect(t, api, allowWrites)

	if result := callTool(t, session, "jobboss2_delete", `{"keys":{"orderNumber":"1001"},"resource":"orders"}`); result.IsError {
		t.Fatalf("delete failed: %s", text(t, result))
	}
	expectError(t, callTool(t, session, "jobboss2_run_action", `{
		"action": "quotes/{quoteNumber}/flush-discount-percent",
		"data": {"discountPercent": "ten"},
		"keys": {"quoteNumber": "Q1"}
	}`), "invalid_input", "/discountPercent must be number")
	if result := callTool(t, session, "jobboss2_run_action", `{
		"action": "quotes/{quoteNumber}/flush-discount-percent",
		"data": {"discountPercent": 10.0},
		"keys": {"quoteNumber": "Q1"}
	}`); result.IsError {
		t.Fatalf("action failed: %s", text(t, result))
	}

	requests := api.recorded()
	if len(requests) != 2 {
		t.Fatalf("requests = %+v", requests)
	}
	if requests[0].method != "DELETE" || requests[0].url != "https://api.example.com/api/v2/orders/1001" || requests[0].body != nil {
		t.Errorf("delete request = %+v", requests[0])
	}
	if requests[1].method != "POST" || requests[1].url != "https://api.example.com/api/v2/quotes/Q1/flush-discount-percent" ||
		string(requests[1].body) != `{"discountPercent":10}` || requests[1].contentType != "application/json" {
		t.Errorf("action request = %+v (%s)", requests[1], requests[1].body)
	}
}

func TestCreatesPurchaseOrders(t *testing.T) {
	api := &fakeAPI{respond: func(*http.Request) *http.Response { return response(201, `{"PONumber":"5001"}`) }}
	session := connect(t, api, allowWrites)

	expectError(t, callTool(t, session, "jobboss2_create", `{
		"data": {"vendorCode": "ACME", "dateRequired": "2026-03-02T06:00:00.000Z"},
		"resource": "purchase_orders"
	}`), "invalid_input", `/dateRequired must match format "date-time"`)
	created := callTool(t, session, "jobboss2_create", `{
		"data": {"vendorCode": "ACME", "dateRequired": "2026-03-02", "purchaseOrderLineItems": [{"partNumber": "P1", "quantityOrdered": 2}]},
		"resource": "purchase_orders"
	}`)
	if got, want := text(t, created), `{"data":{"PONumber":"5001"},"status":201}`; got != want {
		t.Errorf("created = %s, want %s", got, want)
	}
	requests := api.recorded()
	if len(requests) != 1 || requests[0].method != "POST" || requests[0].url != "https://api.example.com/api/v2/purchase-orders" ||
		string(requests[0].body) != `{"vendorCode":"ACME","dateRequired":"2026-03-02","purchaseOrderLineItems":[{"partNumber":"P1","quantityOrdered":2}]}` {
		t.Errorf("requests = %+v", requests)
	}
}

func TestGetsViewsWithDocumentedQueryParametersOnly(t *testing.T) {
	api := &fakeAPI{respond: func(*http.Request) *http.Response { return response(200, `{"data":[],"hasMore":false}`) }}
	session := connect(t, api)

	backlog := callTool(t, session, "jobboss2_get_view", `{"query":{"groupBy":"customer","take":25},"view":"orders/backlog-summary"}`)
	if got, want := canonical(t, backlog.StructuredContent), canonical(t, `{"data":{"data":[],"hasMore":false},"status":200}`); got != want {
		t.Errorf("backlog = %s", got)
	}
	if snapshot := callTool(t, session, "jobboss2_get_view", `{"keys":{"jobNumber":"J-1"},"view":"jobs/{jobNumber}/snapshot"}`); snapshot.IsError {
		t.Errorf("snapshot failed: %s", text(t, snapshot))
	}
	expectError(t, callTool(t, session, "jobboss2_get_view", `{"query":{"status[in]":"open"},"view":"jobs"}`),
		"invalid_input", "Unknown query parameters")

	var urls []string
	for _, request := range api.recorded() {
		urls = append(urls, request.url)
	}
	want := []string{
		"https://api.example.com/api/v2/orders/backlog-summary?groupBy=customer&take=25",
		"https://api.example.com/api/v2/jobs/J-1/snapshot",
	}
	if !slices.Equal(urls, want) {
		t.Errorf("urls = %v", urls)
	}
}

func TestUploadsDocumentsAsMultipartFormData(t *testing.T) {
	api := &fakeAPI{respond: func(*http.Request) *http.Response { return response(201, `{"data":{"repositoryId":42}}`) }}
	session := connect(t, api, allowWrites)

	expectError(t, callTool(t, session, "jobboss2_attach_document", `{
		"file": {"base64": "aGVsbG8=", "fileName": "note.txt"},
		"keys": {"partNumber": "P1"},
		"repositoryId": 7,
		"resource": "estimates"
	}`), "invalid_input", "Provide either file or repositoryId")
	expectError(t, callTool(t, session, "jobboss2_attach_document", `{
		"folderId": 3,
		"keys": {"partNumber": "P1"},
		"repositoryId": 7,
		"resource": "estimates"
	}`), "invalid_input", "folderId applies only to an uploaded file")

	uploaded := callTool(t, session, "jobboss2_attach_document", `{
		"file": {"base64": "aGVsbG8=", "contentType": "Text/Plain", "fileName": "note \"1\".txt"},
		"folderId": 3,
		"keys": {"partNumber": "P1"},
		"resource": "estimates"
	}`)
	if got, want := canonical(t, uploaded.StructuredContent), canonical(t, `{"data":{"data":{"repositoryId":42}},"status":201}`); got != want {
		t.Errorf("upload result = %s", got)
	}

	requests := api.recorded()
	if len(requests) != 1 {
		t.Fatalf("requests = %+v", requests)
	}
	request := requests[0]
	if request.url != "https://api.example.com/api/v2/estimates/P1/documents" {
		t.Errorf("url = %s", request.url)
	}
	mediaType, params, err := mime.ParseMediaType(request.contentType)
	if err != nil || mediaType != "multipart/form-data" {
		t.Fatalf("content type = %q", request.contentType)
	}
	reader := multipart.NewReader(strings.NewReader(string(request.body)), params["boundary"])
	var parts []string
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(part)
		parts = append(parts, part.FormName()+"|"+part.Header.Get("Content-Disposition")+"|"+part.Header.Get("Content-Type")+"|"+string(data))
	}
	want := []string{
		`file|form-data; name="file"; filename="note %221%22.txt"|text/plain|hello`,
		`folderId|form-data; name="folderId"||3`,
	}
	if !slices.Equal(parts, want) {
		t.Errorf("parts =\n%s\nwant\n%s", strings.Join(parts, "\n"), strings.Join(want, "\n"))
	}
}

func TestReportsAPIErrors(t *testing.T) {
	api := &fakeAPI{respond: func(*http.Request) *http.Response {
		return response(404, `{"Error":{"Detail":"Customer X was not found"}}`)
	}}
	session := connect(t, api)
	result := callTool(t, session, "jobboss2_get", `{"keys":{"customerCode":"X"},"resource":"customers"}`)
	if !result.IsError {
		t.Fatal("expected an error")
	}
	want := `{
  "error": {
    "type": "api_error",
    "message": "JobBOSS2 returned HTTP 404: Customer X was not found",
    "status": 404,
    "method": "GET",
    "path": "/api/v2/customers/X",
    "response": {
      "Error": {
        "Detail": "Customer X was not found"
      }
    }
  }
}`
	if got := text(t, result); got != want {
		t.Errorf("error text =\n%s\nwant\n%s", got, want)
	}
}

func TestRegistersUndocumentedOperationsOnlyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		var options []testConfig
		if enabled {
			options = append(options, enableUndocumented)
		}
		session := connect(t, &fakeAPI{}, options...)
		tools, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		found := slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "jobboss2_undocumented_request" })
		if found != enabled {
			t.Errorf("enabled=%v: undocumented tool registered = %v", enabled, found)
		}
	}

	api := &fakeAPI{}
	session := connect(t, api, enableUndocumented)
	expectError(t, callTool(t, session, "jobboss2_undocumented_request", `{"operation":"post_shopview_reset_grid_options"}`),
		"invalid_input", "JOBBOSS2_ALLOW_WRITES=true")
	if result := callTool(t, session, "jobboss2_undocumented_request", `{"operation":"get_shopview_filters"}`); result.IsError {
		t.Errorf("GET failed: %s", text(t, result))
	}
	if requests := api.recorded(); len(requests) != 1 || requests[0].url != "https://api.example.com/api/v2/shopview/filters" {
		t.Errorf("requests = %+v", requests)
	}
}

func TestPropagatesMCPCancellationToTheAPIRequest(t *testing.T) {
	started := make(chan struct{})
	aborted := make(chan struct{})
	api := &fakeAPI{respond: func(request *http.Request) *http.Response {
		close(started)
		<-request.Context().Done()
		close(aborted)
		return response(200, "{}")
	}}
	session := connect(t, api)

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "jobboss2_list",
			Arguments: json.RawMessage(`{"resource":"customers","take":1}`),
		})
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; err == nil {
		t.Error("CallTool() succeeded after cancellation")
	}
	select {
	case <-aborted:
	case <-time.After(5 * time.Second):
		t.Fatal("the API request was not cancelled")
	}
}
