// Package server implements the JobBOSS² MCP tools.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/config"
	"github.com/kilwizac/jobboss2-mcp/internal/jobboss2"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
	"github.com/kilwizac/jobboss2-mcp/internal/schema"
	"github.com/kilwizac/jobboss2-mcp/internal/version"
)

const instructions = "Call jobboss2_get_view with me/capabilities once per session, and with me/calendar-context before answering about a relative period such as last week or year to date. Prefer views to paging list tools for counts, rankings, and totals. Use jobboss2_describe_resource before writes. JobBOSS2 dates are UTC; send them as yyyy-MM-ddTHH:mm:ssZ without fractional seconds. Page with skip and take while HasMore is true. Do not retry a 403; its Reason says why it was denied. Never retry stock transfers, actions, or deletes without checking the result."

// Options customizes a server.
type Options struct {
	// HTTPClient sends token and API requests. It defaults to a client that
	// refuses redirects.
	HTTPClient *http.Client
	// Logger receives unexpected errors. It defaults to the standard logger.
	Logger *log.Logger
}

type tools struct {
	allowWrites bool
	catalog     *catalog.Catalog
	client      *jobboss2.Client
	validator   *jobboss2.RequestBodyValidator
	logger      *log.Logger
}

type handler func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error)

// New returns an MCP server that exposes the JobBOSS² tools.
func New(cfg *config.Config, options Options) *mcp.Server {
	httpClient := options.HTTPClient
	if httpClient == nil {
		httpClient = jobboss2.NewHTTPClient()
	}
	logger := options.Logger
	if logger == nil {
		logger = log.Default()
	}

	var tokenProvider jobboss2.TokenProvider
	if cfg.Auth.UsesClientCredentials() {
		tokenProvider = jobboss2.NewClientCredentialsTokenProvider(jobboss2.ClientCredentialsOptions{
			ClientID:     cfg.Auth.ClientID,
			ClientSecret: cfg.Auth.ClientSecret,
			TokenURL:     cfg.Auth.TokenURL,
			HTTPClient:   httpClient,
			Timeout:      cfg.RequestTimeout,
		})
	} else {
		tokenProvider = jobboss2.NewStaticTokenProvider(cfg.Auth.AccessToken)
	}

	t := &tools{
		allowWrites: cfg.AllowWrites,
		catalog:     catalog.Default,
		client: jobboss2.NewClient(jobboss2.ClientOptions{
			BaseURL:       cfg.BaseURL,
			HTTPClient:    httpClient,
			Timeout:       cfg.RequestTimeout,
			TokenProvider: tokenProvider,
		}),
		validator: jobboss2.NewRequestBodyValidator(),
		logger:    logger,
	}

	server := mcp.NewServer(
		&mcp.Implementation{Name: "jobboss2-mcp", Version: version.Version},
		&mcp.ServerOptions{Instructions: instructions, Capabilities: &mcp.ServerCapabilities{}},
	)
	t.registerResourceTools(server)
	t.registerViewTools(server)
	t.registerDocumentTools(server)
	t.registerIssuingMaterialTools(server)
	t.registerReportTools(server)
	if cfg.EnableUndocumented {
		t.registerUndocumentedTool(server)
	}
	return server
}

func boolPointer(value bool) *bool {
	return &value
}

func readOnlyAnnotations(openWorld bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: boolPointer(openWorld), ReadOnlyHint: true}
}

func writeAnnotations(destructive bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{DestructiveHint: boolPointer(destructive), OpenWorldHint: boolPointer(true)}
}

// add registers a tool whose arguments are validated against input before run
// is called. run returns the structured result.
func (t *tools) add(server *mcp.Server, tool *mcp.Tool, input *jsonvalue.Object, run handler) {
	compiled := schema.MustCompile(input)
	tool.InputSchema = mustMarshal(input)
	server.AddTool(tool, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, err := parseArguments(request.Params.Arguments)
		if err == nil {
			err = validateArguments(compiled, args)
		}
		var result json.RawMessage
		if err == nil {
			result, err = run(ctx, args)
		}
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
				return nil, err
			}
			return t.toolError(err), nil
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(result)}},
			StructuredContent: result,
		}, nil
	})
}

func parseArguments(raw json.RawMessage) (*jsonvalue.Object, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return jsonvalue.NewObject(), nil
	}
	value, err := jsonvalue.Parse(raw)
	if err != nil {
		return nil, jobboss2.NewInputError("Invalid arguments: %v", err)
	}
	args, ok := value.(*jsonvalue.Object)
	if !ok {
		return nil, jobboss2.NewInputError("Invalid arguments: / must be object")
	}
	return args, nil
}

func validateArguments(compiled *schema.Schema, args *jsonvalue.Object) error {
	violations := compiled.Validate(args)
	if len(violations) == 0 {
		return nil
	}
	messages := make([]string, len(violations))
	for i, violation := range violations {
		messages[i] = violation.String()
	}
	return jobboss2.NewInputError("Invalid arguments: %s", strings.Join(messages, "; "))
}

func (t *tools) toolError(err error) *mcp.CallToolResult {
	payload := jsonvalue.NewObject()
	var apiErr *jobboss2.APIError
	var inputErr *jobboss2.InputError
	var networkErr *jobboss2.NetworkError
	switch {
	case errors.As(err, &apiErr):
		response, parseErr := jsonvalue.Parse(apiErr.Response)
		if parseErr != nil {
			response = nil
		}
		payload.Set("type", "api_error")
		payload.Set("message", apiErr.Message)
		payload.Set("status", float64(apiErr.Status))
		payload.Set("method", apiErr.Method)
		payload.Set("path", apiErr.Path)
		payload.Set("response", response)
	case errors.As(err, &inputErr):
		payload.Set("type", "invalid_input")
		payload.Set("message", inputErr.Message)
	case errors.As(err, &networkErr):
		if networkErr.Err != nil {
			t.logger.Printf("jobboss2-mcp: %s: %v", networkErr.Message, networkErr.Err)
		}
		payload.Set("type", "network_error")
		payload.Set("message", networkErr.Message)
	default:
		t.logger.Printf("jobboss2-mcp: %v", err)
		payload.Set("type", "internal_error")
		payload.Set("message", "The JobBOSS2 MCP server failed unexpectedly.")
	}
	text, _ := jsonvalue.MarshalIndent(object("error", payload), "  ")
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}, IsError: true}
}

func (t *tools) requireWrites() error {
	if !t.allowWrites {
		return jobboss2.NewInputError("Write tools are disabled. Set JOBBOSS2_ALLOW_WRITES=true to enable them.")
	}
	return nil
}

func (t *tools) call(ctx context.Context, request jobboss2.Request) (json.RawMessage, error) {
	result, err := t.client.Do(ctx, request)
	if err != nil {
		return nil, err
	}
	output := make([]byte, 0, len(result.Data)+32)
	output = append(output, `{"data":`...)
	output = append(output, result.Data...)
	output = append(output, fmt.Sprintf(`,"status":%d}`, result.Status)...)
	return output, nil
}

func (t *tools) jsonBody(operation *catalog.Operation, value any) (*jobboss2.Body, error) {
	data, err := jsonvalue.Marshal(value)
	if err != nil {
		return nil, err
	}
	contentType := "application/json"
	if operation.RequestContentType != nil {
		contentType = *operation.RequestContentType
	}
	return &jobboss2.Body{ContentType: contentType, Data: data}, nil
}

func assertKnownQueryParameters(operation *catalog.Operation, query *jsonvalue.Object) error {
	var unknown []string
	for _, name := range query.Keys() {
		known := slices.ContainsFunc(operation.QueryParameters, func(parameter catalog.QueryParameter) bool {
			return parameter.Name == name
		})
		if !known {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return jobboss2.NewInputError("Unknown query parameters: %s", strings.Join(unknown, ", "))
	}
	return nil
}

func stringArgument(args *jsonvalue.Object, name string) string {
	value, _ := args.Get(name)
	text, _ := value.(string)
	return text
}

func stringsArgument(args *jsonvalue.Object, name string) []string {
	value, ok := args.Get(name)
	if !ok {
		return nil
	}
	items, _ := value.([]any)
	values := make([]string, len(items))
	for i, item := range items {
		values[i], _ = item.(string)
	}
	return values
}

// objectArgument returns the named object argument, or an empty object when it
// is absent.
func objectArgument(args *jsonvalue.Object, name string) *jsonvalue.Object {
	if value := objectArgumentOrNil(args, name); value != nil {
		return value
	}
	return jsonvalue.NewObject()
}

func objectArgumentOrNil(args *jsonvalue.Object, name string) *jsonvalue.Object {
	value, _ := args.Get(name)
	object, _ := value.(*jsonvalue.Object)
	return object
}
