package jobboss2

import (
	"io"
	"net/http"
	"strings"
	"sync"
)

// fakeTransport answers HTTP requests in process so tests can use real API URLs.
type fakeTransport struct {
	mu       sync.Mutex
	requests []*http.Request
	bodies   []string
	respond  func(request *http.Request, body string) (*http.Response, error)
}

func (f *fakeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body := ""
	if request.Body != nil {
		data, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		body = string(data)
	}
	f.mu.Lock()
	f.requests = append(f.requests, request)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()
	return f.respond(request, body)
}

func (f *fakeTransport) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeTransport) client() *http.Client {
	client := NewHTTPClient()
	client.Transport = f
	return client
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
