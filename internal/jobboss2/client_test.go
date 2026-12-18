package jobboss2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

type refreshableTokens struct {
	calls atomic.Int32
}

func (p *refreshableTokens) AccessToken(context.Context) (string, error) {
	return fmt.Sprintf("token-%d", p.calls.Add(1)), nil
}

func (p *refreshableTokens) Invalidate(token string) bool {
	return token == "token-1"
}

type sharedTokens struct {
	mu    sync.Mutex
	token string
}

func (p *sharedTokens) AccessToken(context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.token, nil
}

func (p *sharedTokens) Invalidate(token string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.token == token {
		p.token = "fresh-token"
	}
	return true
}

func newTestClient(t *testing.T, transport *fakeTransport, tokens TokenProvider) *Client {
	t.Helper()
	return NewClient(ClientOptions{
		BaseURL:       mustURL(t, "https://api.example.com/"),
		HTTPClient:    transport.client(),
		Timeout:       5 * time.Second,
		TokenProvider: tokens,
	})
}

func operation(t *testing.T, resource, kind string) *catalog.Operation {
	t.Helper()
	op := catalog.Default.ResourceOperation(resource, kind)
	if op == nil {
		t.Fatalf("missing %s.%s", resource, kind)
	}
	return op
}

func keys(pairs ...any) *jsonvalue.Object {
	object := jsonvalue.NewObject()
	for i := 0; i < len(pairs); i += 2 {
		object.Set(pairs[i].(string), pairs[i+1])
	}
	return object
}

func TestClientEncodesPathQueryAndBearerToken(t *testing.T) {
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		return jsonResponse(200, `{"Data": {"customerCode": "A/B"}}`), nil
	}}
	client := newTestClient(t, transport, NewStaticTokenProvider("secret-token"))

	result, err := client.Do(context.Background(), Request{
		Operation:      operation(t, "customers", "get"),
		PathParameters: keys("customerCode", "A/B"),
		Query:          []QueryParameter{{Name: "fields", Value: "customerCode,customerDescription"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != 200 || string(result.Data) != `{"Data":{"customerCode":"A/B"}}` {
		t.Errorf("result = %d %s", result.Status, result.Data)
	}
	request := transport.requests[0]
	if got := request.URL.String(); got != "https://api.example.com/api/v2/customers/A%2FB?fields=customerCode%2CcustomerDescription" {
		t.Errorf("URL = %s", got)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer secret-token" {
		t.Errorf("Authorization = %q", got)
	}
	if got := request.Header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q", got)
	}
	if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "jobboss2-mcp/") {
		t.Errorf("User-Agent = %q", got)
	}
}

func TestClientRetriesOneReadAfterRefreshingCredentials(t *testing.T) {
	transport := &fakeTransport{respond: func(request *http.Request, _ string) (*http.Response, error) {
		if request.Header.Get("Authorization") == "Bearer token-1" {
			return jsonResponse(401, `{"Detail":"expired"}`), nil
		}
		return jsonResponse(200, `{"Data":[]}`), nil
	}}
	tokens := &refreshableTokens{}
	client := newTestClient(t, transport, tokens)

	result, err := client.Do(context.Background(), Request{Operation: operation(t, "customers", "list")})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != 200 || string(result.Data) != `{"Data":[]}` {
		t.Errorf("result = %d %s", result.Status, result.Data)
	}
	var authorizations []string
	for _, request := range transport.requests {
		authorizations = append(authorizations, request.Header.Get("Authorization"))
	}
	if strings.Join(authorizations, ",") != "Bearer token-1,Bearer token-2" || tokens.calls.Load() != 2 {
		t.Errorf("authorizations = %v, token calls = %d", authorizations, tokens.calls.Load())
	}
}

type closeRecorder struct {
	io.Reader
	closed atomic.Bool
}

func (c *closeRecorder) Close() error {
	c.closed.Store(true)
	return nil
}

func TestClientClosesTheDiscarded401Body(t *testing.T) {
	discarded := &closeRecorder{Reader: strings.NewReader("")}
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		if !discarded.closed.Load() && discarded.Reader != nil {
			response := jsonResponse(401, "")
			response.Body = discarded
			return response, nil
		}
		return jsonResponse(200, `{"Data":[]}`), nil
	}}
	client := newTestClient(t, transport, &refreshableTokens{})
	if _, err := client.Do(context.Background(), Request{Operation: operation(t, "customers", "list")}); err != nil {
		t.Fatal(err)
	}
	if !discarded.closed.Load() {
		t.Error("the 401 body was not closed before the retry")
	}
}

func TestClientLetsConcurrentStaleReadsRetryWithTheRefreshedToken(t *testing.T) {
	var stale sync.WaitGroup
	stale.Add(2)
	transport := &fakeTransport{respond: func(request *http.Request, _ string) (*http.Response, error) {
		if request.Header.Get("Authorization") == "Bearer stale-token" {
			stale.Done()
			stale.Wait()
			return jsonResponse(401, `{"Detail":"expired"}`), nil
		}
		return jsonResponse(200, `{"Data":[]}`), nil
	}}
	client := newTestClient(t, transport, &sharedTokens{token: "stale-token"})
	op := operation(t, "customers", "list")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = client.Do(context.Background(), Request{Operation: op})
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Errorf("Do() = %v", err)
		}
	}
}

func TestClientDoesNotReplayWritesAfter401(t *testing.T) {
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		return jsonResponse(401, `{"Detail":"expired"}`), nil
	}}
	client := newTestClient(t, transport, &refreshableTokens{})
	_, err := client.Do(context.Background(), Request{
		Operation: operation(t, "customers", "create"),
		Body:      &Body{ContentType: "application/json", Data: []byte("{}")},
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 401 {
		t.Fatalf("error = %v, want a 401 API error", err)
	}
	if transport.count() != 1 {
		t.Errorf("requests = %d, want 1", transport.count())
	}
}

func TestClientDoesNotRetryStaticTokensOrOtherErrors(t *testing.T) {
	for _, status := range []int{401, 500} {
		transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
			return jsonResponse(status, `{"Detail":"failed"}`), nil
		}}
		client := newTestClient(t, transport, NewStaticTokenProvider("token"))
		_, err := client.Do(context.Background(), Request{Operation: operation(t, "customers", "list")})
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != status || apiErr.Message != "JobBOSS2 returned HTTP "+map[int]string{401: "401", 500: "500"}[status]+": failed" {
			t.Errorf("status %d: error = %v", status, err)
		}
		if transport.count() != 1 {
			t.Errorf("status %d: requests = %d, want 1", status, transport.count())
		}
	}
}

func TestClientRejectsBadPathParametersBeforeSending(t *testing.T) {
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		return jsonResponse(200, "{}"), nil
	}}
	client := newTestClient(t, transport, NewStaticTokenProvider("token"))
	op := operation(t, "customers", "get")

	cases := []struct {
		parameters *jsonvalue.Object
		message    string
	}{
		{nil, "Missing path parameters: customerCode"},
		{keys("customerCode", "ACME", "extra", "value", "more", 1.0), "Unknown path parameters: extra, more"},
		{keys("customerCode", ".."), "Path parameter customerCode cannot be a dot segment"},
		{keys("customerCode", "."), "Path parameter customerCode cannot be a dot segment"},
		{keys("customerCode", ""), "Path parameter customerCode cannot be empty"},
	}
	for _, c := range cases {
		_, err := client.Do(context.Background(), Request{Operation: op, PathParameters: c.parameters})
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Message != c.message {
			t.Errorf("error = %v, want %q", err, c.message)
		}
	}
	if transport.count() != 0 {
		t.Errorf("requests = %d, want 0", transport.count())
	}
}

func TestClientFormatsNumericPathParametersLikeJavaScript(t *testing.T) {
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		return jsonResponse(200, "{}"), nil
	}}
	client := newTestClient(t, transport, NewStaticTokenProvider("token"))
	for value, want := range map[float64]string{1001: "1001", 1.5: "1.5", 1.5e21: "1.5e%2B21"} {
		if _, err := client.Do(context.Background(), Request{
			Operation:      operation(t, "customers", "get"),
			PathParameters: keys("customerCode", value),
		}); err != nil {
			t.Fatal(err)
		}
		got := transport.requests[len(transport.requests)-1].URL.EscapedPath()
		if got != "/api/v2/customers/"+want {
			t.Errorf("path for %v = %s", value, got)
		}
	}
}

func TestClientReadsResponseBodiesLikeFetch(t *testing.T) {
	cases := map[string]string{
		"":                       "null",
		"plain text":             `"plain text"`,
		"\xef\xbb\xbf{\"a\": 1}": `{"a":1}`,
		` [1, 2] `:               `[1,2]`,
		"bad \xff byte":          "\"bad \uFFFD byte\"",
	}
	for body, want := range cases {
		transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
			return jsonResponse(200, body), nil
		}}
		client := newTestClient(t, transport, NewStaticTokenProvider("token"))
		result, err := client.Do(context.Background(), Request{Operation: operation(t, "customers", "list")})
		if err != nil {
			t.Fatal(err)
		}
		if string(result.Data) != want {
			t.Errorf("body %q: data = %s, want %s", body, result.Data, want)
		}
	}
}

func TestClientExtractsAPIErrorDetails(t *testing.T) {
	cases := map[string]string{
		`{"Error":{"Detail":"Customer X was not found"}}`: "JobBOSS2 returned HTTP 404: Customer X was not found",
		`{"error":{"title":"Nope"}}`:                      "JobBOSS2 returned HTTP 404: Nope",
		`{"Error":null,"error":{"message":"m"}}`:          "JobBOSS2 returned HTTP 404: m",
		`{"Error":"text","detail":"top"}`:                 "JobBOSS2 returned HTTP 404: top",
		`{"detail":"","title":"Not Found"}`:               "JobBOSS2 returned HTTP 404: Not Found",
		`"not an object"`:                                 "JobBOSS2 returned HTTP 404",
	}
	for body, want := range cases {
		transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
			return jsonResponse(404, body), nil
		}}
		client := newTestClient(t, transport, NewStaticTokenProvider("token"))
		_, err := client.Do(context.Background(), Request{
			Operation:      operation(t, "customers", "get"),
			PathParameters: keys("customerCode", "X"),
		})
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Message != want || apiErr.Path != "/api/v2/customers/X" {
			t.Errorf("body %s: error = %#v, want %q", body, err, want)
		}
	}
}

func TestClientRefusesRedirects(t *testing.T) {
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"https://evil.example.com/"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	}}
	client := newTestClient(t, transport, NewStaticTokenProvider("token"))
	_, err := client.Do(context.Background(), Request{Operation: operation(t, "customers", "list")})
	var networkErr *NetworkError
	if !errors.As(err, &networkErr) || networkErr.Message != "JobBOSS2 request failed for GET /api/v2/customers" {
		t.Fatalf("error = %v, want a network error", err)
	}
	if transport.count() != 1 {
		t.Errorf("requests = %d, want 1", transport.count())
	}
}

func TestClientTimesOutAsANetworkError(t *testing.T) {
	transport := &fakeTransport{respond: func(request *http.Request, _ string) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	}}
	client := NewClient(ClientOptions{
		BaseURL:       mustURL(t, "https://api.example.com/"),
		HTTPClient:    transport.client(),
		Timeout:       10 * time.Millisecond,
		TokenProvider: NewStaticTokenProvider("token"),
	})
	_, err := client.Do(context.Background(), Request{Operation: operation(t, "customers", "list")})
	var networkErr *NetworkError
	if !errors.As(err, &networkErr) {
		t.Fatalf("error = %v, want a network error", err)
	}
}

func TestClientPropagatesCancellation(t *testing.T) {
	started := make(chan struct{})
	aborted := make(chan struct{})
	transport := &fakeTransport{respond: func(request *http.Request, _ string) (*http.Response, error) {
		close(started)
		<-request.Context().Done()
		close(aborted)
		return nil, request.Context().Err()
	}}
	client := newTestClient(t, transport, NewStaticTokenProvider("token"))
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := client.Do(ctx, Request{Operation: operation(t, "customers", "list")})
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("Do() = %v, want context.Canceled", err)
	}
	<-aborted
}

func TestEncodeFormMatchesURLSearchParams(t *testing.T) {
	got := encodeForm([][2]string{{"a b", "x*y-z._~!'()"}, {"filter[in]", "A|B,C/D é"}})
	want := "a+b=x*y-z._%7E%21%27%28%29&filter%5Bin%5D=A%7CB%2CC%2FD+%C3%A9"
	if got != want {
		t.Errorf("encodeForm() = %s, want %s", got, want)
	}
}

func TestEncodeURIComponentMatchesJavaScript(t *testing.T) {
	got := encodeURIComponent("A/B ?#%(it's)!*~é")
	want := "A%2FB%20%3F%23%25(it's)!*~%C3%A9"
	if got != want {
		t.Errorf("encodeURIComponent() = %s, want %s", got, want)
	}
}
