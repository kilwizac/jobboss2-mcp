package jobboss2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
	"github.com/kilwizac/jobboss2-mcp/internal/version"
)

// QueryParameter is one query string entry. Entries are sent in order.
type QueryParameter struct {
	Name  string
	Value string
}

// Body is a request body.
type Body struct {
	ContentType string
	Data        []byte
}

// Request describes one API call.
type Request struct {
	Operation *catalog.Operation
	// PathParameters maps path keys to string or number values.
	PathParameters *jsonvalue.Object
	Query          []QueryParameter
	Body           *Body
}

// Result is a successful API response.
type Result struct {
	Status int
	// Data is the response body as JSON. Non-JSON text becomes a JSON string
	// and an empty body becomes null.
	Data json.RawMessage
}

// ClientOptions configures a Client.
type ClientOptions struct {
	// BaseURL is the API origin.
	BaseURL *url.URL
	// HTTPClient sends API requests. It must not follow redirects.
	HTTPClient *http.Client
	// Timeout bounds each HTTP attempt, including reading the response body.
	Timeout       time.Duration
	TokenProvider TokenProvider
}

// Client calls the JobBOSS² API.
type Client struct {
	origin     string
	httpClient *http.Client
	timeout    time.Duration
	tokens     TokenProvider
}

var errRedirect = errors.New("JobBOSS2 responded with a redirect")

// NewHTTPClient returns an HTTP client that refuses redirects, so bearer tokens
// and client secrets are only ever sent to the configured origin.
func NewHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return errRedirect },
	}
}

// NewClient returns an API client.
func NewClient(options ClientOptions) *Client {
	httpClient := options.HTTPClient
	if httpClient == nil {
		httpClient = NewHTTPClient()
	}
	return &Client{
		origin:     options.BaseURL.Scheme + "://" + options.BaseURL.Host,
		httpClient: httpClient,
		timeout:    options.Timeout,
		tokens:     options.TokenProvider,
	}
}

// Do sends the request. It retries a GET once after a 401 response when the
// token provider can refresh its token, and never retries anything else.
//
// Errors are *InputError, *NetworkError, *APIError, or the context's error when
// ctx ends.
func (c *Client) Do(ctx context.Context, request Request) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := fillPath(request.Operation, request.PathParameters)
	if err != nil {
		return nil, err
	}
	target := c.origin + path
	if len(request.Query) > 0 {
		pairs := make([][2]string, len(request.Query))
		for i, parameter := range request.Query {
			pairs[i] = [2]string{parameter.Name, parameter.Value}
		}
		target += "?" + encodeForm(pairs)
	}
	method := request.Operation.Method

	token, err := c.tokens.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	response, cancel, err := c.send(ctx, target, request, token)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusUnauthorized {
		return c.handle(ctx, response, cancel, method, path)
	}
	canRefresh := c.tokens.Invalidate(token)
	if method != http.MethodGet || !canRefresh {
		return c.handle(ctx, response, cancel, method, path)
	}

	_ = response.Body.Close()
	cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	token, err = c.tokens.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	response, cancel, err = c.send(ctx, target, request, token)
	if err != nil {
		return nil, err
	}
	return c.handle(ctx, response, cancel, method, path)
}

func (c *Client) send(ctx context.Context, target string, request Request, token string) (*http.Response, context.CancelFunc, error) {
	attemptCtx, cancel := context.WithTimeout(ctx, c.timeout)
	response, err := c.roundTrip(attemptCtx, target, request, token)
	if err == nil {
		return response, cancel, nil
	}
	cancel()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, ctxErr
	}
	operation := request.Operation
	return nil, nil, &NetworkError{
		Message: "JobBOSS2 request failed for " + operation.Method + " " + operation.Path,
		Err:     err,
	}
}

func (c *Client) roundTrip(ctx context.Context, target string, request Request, token string) (*http.Response, error) {
	var body io.Reader
	if request.Body != nil {
		body = bytes.NewReader(request.Body.Data)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, request.Operation.Method, target, body)
	if err != nil {
		return nil, err
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("Authorization", "Bearer "+token)
	httpRequest.Header.Set("User-Agent", "jobboss2-mcp/"+version.Version)
	if request.Body != nil {
		httpRequest.Header.Set("Content-Type", request.Body.ContentType)
	}
	return c.httpClient.Do(httpRequest)
}

func (c *Client) handle(ctx context.Context, response *http.Response, cancel context.CancelFunc, method, path string) (*Result, error) {
	defer cancel()
	data, err := readBody(response.Body)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, &NetworkError{Message: "Could not read the JobBOSS2 response for " + method + " " + path, Err: err}
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, newAPIError(response.StatusCode, method, path, data)
	}
	return &Result{Status: response.StatusCode, Data: data}, nil
}

var pathParameterPattern = regexp.MustCompile(`\{([^}]+)\}`)

func fillPath(operation *catalog.Operation, parameters *jsonvalue.Object) (string, error) {
	var missing, extra []string
	for _, name := range operation.PathParameters {
		if !parameters.Has(name) {
			missing = append(missing, name)
		}
	}
	for _, name := range parameters.Keys() {
		if !slices.Contains(operation.PathParameters, name) {
			extra = append(extra, name)
		}
	}
	if len(missing) > 0 {
		return "", NewInputError("Missing path parameters: %s", strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		return "", NewInputError("Unknown path parameters: %s", strings.Join(extra, ", "))
	}

	var fillErr error
	path := pathParameterPattern.ReplaceAllStringFunc(operation.Path, func(match string) string {
		if fillErr != nil {
			return ""
		}
		name := match[1 : len(match)-1]
		serialized := ""
		if value, ok := parameters.Get(name); ok {
			serialized = jsonvalue.String(value)
		}
		switch serialized {
		case "":
			fillErr = NewInputError("Path parameter %s cannot be empty", name)
		case ".", "..":
			fillErr = NewInputError("Path parameter %s cannot be a dot segment", name)
		}
		return encodeURIComponent(serialized)
	})
	if fillErr != nil {
		return "", fillErr
	}
	return path, nil
}

const upperHex = "0123456789ABCDEF"

// encodeURIComponent matches JavaScript's encodeURIComponent.
func encodeURIComponent(value string) string {
	var builder strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if isAlphanumeric(c) || strings.IndexByte("-_.!~*'()", c) >= 0 {
			builder.WriteByte(c)
			continue
		}
		builder.WriteByte('%')
		builder.WriteByte(upperHex[c>>4])
		builder.WriteByte(upperHex[c&0xf])
	}
	return builder.String()
}

// encodeForm serializes pairs as application/x-www-form-urlencoded, matching
// URLSearchParams.
func encodeForm(pairs [][2]string) string {
	var builder strings.Builder
	for i, pair := range pairs {
		if i > 0 {
			builder.WriteByte('&')
		}
		writeFormComponent(&builder, pair[0])
		builder.WriteByte('=')
		writeFormComponent(&builder, pair[1])
	}
	return builder.String()
}

func writeFormComponent(builder *strings.Builder, value string) {
	value = strings.ToValidUTF8(value, "\uFFFD")
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case isAlphanumeric(c) || c == '*' || c == '-' || c == '.' || c == '_':
			builder.WriteByte(c)
		case c == ' ':
			builder.WriteByte('+')
		default:
			builder.WriteByte('%')
			builder.WriteByte(upperHex[c>>4])
			builder.WriteByte(upperHex[c&0xf])
		}
	}
}

func isAlphanumeric(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
