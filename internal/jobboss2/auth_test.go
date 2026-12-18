package jobboss2

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func mustURL(t *testing.T, value string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestStaticTokenProvider(t *testing.T) {
	provider := NewStaticTokenProvider("token")
	token, err := provider.AccessToken(context.Background())
	if err != nil || token != "token" {
		t.Fatalf("AccessToken() = %q, %v", token, err)
	}
	if provider.Invalidate("token") {
		t.Error("Invalidate() = true for a static token")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.AccessToken(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("AccessToken() with a cancelled context = %v, want context.Canceled", err)
	}
}

func TestClientCredentialsUsesDocumentedFormAndCachesToken(t *testing.T) {
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		return jsonResponse(200, `{"access_token":"first-token","expires_in":3600}`), nil
	}}
	provider := NewClientCredentialsTokenProvider(ClientCredentialsOptions{
		ClientID:     "client id",
		ClientSecret: "secret/value",
		TokenURL:     mustURL(t, "https://auth.example.com/oauth2/api-user/token"),
		HTTPClient:   transport.client(),
		Timeout:      5 * time.Second,
		Now:          func() time.Time { return time.Unix(1, 0) },
	})

	var wg sync.WaitGroup
	tokens := make([]string, 2)
	for i := range tokens {
		wg.Go(func() {
			token, err := provider.AccessToken(context.Background())
			if err != nil {
				t.Error(err)
			}
			tokens[i] = token
		})
	}
	wg.Wait()
	token, err := provider.AccessToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tokens[0] != "first-token" || tokens[1] != "first-token" || token != "first-token" {
		t.Fatalf("tokens = %q, %q", tokens, token)
	}
	if transport.count() != 1 {
		t.Fatalf("token requests = %d, want 1", transport.count())
	}
	request := transport.requests[0]
	if request.Method != http.MethodPost || request.URL.String() != "https://auth.example.com/oauth2/api-user/token" {
		t.Errorf("request = %s %s", request.Method, request.URL)
	}
	if got := request.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", got)
	}
	want := "client_id=client+id&client_secret=secret%2Fvalue&grant_type=client_credentials&scope=openid"
	if transport.bodies[0] != want {
		t.Errorf("body = %q, want %q", transport.bodies[0], want)
	}
}

func TestClientCredentialsRefreshesInvalidatedAndExpiringTokens(t *testing.T) {
	calls := 0
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		calls++
		return jsonResponse(200, fmt.Sprintf(`{"access_token":"token-%d","expires_in":100}`, calls)), nil
	}}
	now := time.Unix(0, 0)
	provider := NewClientCredentialsTokenProvider(ClientCredentialsOptions{
		ClientID:     "client",
		ClientSecret: "client-secret",
		TokenURL:     mustURL(t, "https://auth.example.com/token"),
		HTTPClient:   transport.client(),
		Timeout:      5 * time.Second,
		Now:          func() time.Time { return now },
	})
	get := func() string {
		t.Helper()
		token, err := provider.AccessToken(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	if token := get(); token != "token-1" {
		t.Fatalf("first token = %q", token)
	}
	if !provider.Invalidate("different-token") {
		t.Error("Invalidate() = false")
	}
	if token := get(); token != "token-1" {
		t.Fatalf("token after invalidating another token = %q", token)
	}
	provider.Invalidate("token-1")
	if token := get(); token != "token-2" {
		t.Fatalf("token after invalidation = %q", token)
	}

	now = now.Add(89 * time.Second)
	if token := get(); token != "token-2" {
		t.Fatalf("token before the refresh window = %q", token)
	}
	now = now.Add(time.Second)
	if token := get(); token != "token-3" {
		t.Fatalf("token inside the refresh window = %q", token)
	}
}

func TestClientCredentialsRedactsTokenEndpointErrors(t *testing.T) {
	transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
		return jsonResponse(401, `{"client_secret":"secret","detail":"bad credentials for client and client-secret","echoed":"secret"}`), nil
	}}
	provider := NewClientCredentialsTokenProvider(ClientCredentialsOptions{
		ClientID:     "client",
		ClientSecret: "client-secret",
		TokenURL:     mustURL(t, "https://auth.example.com/token"),
		HTTPClient:   transport.client(),
		Timeout:      5 * time.Second,
	})

	_, err := provider.AccessToken(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v, want *APIError", err)
	}
	if apiErr.Message != "JobBOSS2 returned HTTP 401: bad credentials for [redacted] and [redacted]" {
		t.Errorf("Message = %q", apiErr.Message)
	}
	if apiErr.Status != 401 || apiErr.Method != "POST" || apiErr.Path != "/token" {
		t.Errorf("error = %+v", apiErr)
	}
	if got := string(apiErr.Response); got != `{"detail":"bad credentials for [redacted] and [redacted]"}` {
		t.Errorf("Response = %s", got)
	}
}

func TestClientCredentialsRejectsMalformedTokenResponses(t *testing.T) {
	for _, body := range []string{
		`{"expires_in":3600}`,
		`{"access_token":""}`,
		`{"access_token":"t","expires_in":0}`,
		`{"access_token":"t","expires_in":1.5}`,
		`{"access_token":"t","expires_in":null}`,
		`{"access_token":"t","token_type":5}`,
		`"token"`,
		`not json`,
	} {
		transport := &fakeTransport{respond: func(*http.Request, string) (*http.Response, error) {
			return jsonResponse(200, body), nil
		}}
		provider := NewClientCredentialsTokenProvider(ClientCredentialsOptions{
			ClientID:     "id",
			ClientSecret: "secret",
			TokenURL:     mustURL(t, "https://auth.example.com/token"),
			HTTPClient:   transport.client(),
			Timeout:      5 * time.Second,
		})
		_, err := provider.AccessToken(context.Background())
		var networkErr *NetworkError
		if !errors.As(err, &networkErr) || !strings.Contains(networkErr.Message, "invalid response") {
			t.Errorf("body %s: error = %v, want an invalid response error", body, err)
		}
	}
}

func TestClientCredentialsAbortsAnUnsharedRequestWhenItsCallerCancels(t *testing.T) {
	started := make(chan struct{})
	aborted := make(chan struct{})
	transport := &fakeTransport{respond: func(request *http.Request, _ string) (*http.Response, error) {
		close(started)
		<-request.Context().Done()
		close(aborted)
		return nil, request.Context().Err()
	}}
	provider := NewClientCredentialsTokenProvider(ClientCredentialsOptions{
		ClientID:     "id",
		ClientSecret: "secret",
		TokenURL:     mustURL(t, "https://auth.example.com/token"),
		HTTPClient:   transport.client(),
		Timeout:      5 * time.Second,
	})

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := provider.AccessToken(ctx)
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("AccessToken() = %v, want context.Canceled", err)
	}
	select {
	case <-aborted:
	case <-time.After(5 * time.Second):
		t.Fatal("the token request was not aborted")
	}
}

func TestClientCredentialsKeepsASharedRequestWhenOneCallerCancels(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	transport := &fakeTransport{respond: func(request *http.Request, _ string) (*http.Response, error) {
		started <- struct{}{}
		select {
		case <-release:
			return jsonResponse(200, `{"access_token":"shared"}`), nil
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
	}}
	provider := NewClientCredentialsTokenProvider(ClientCredentialsOptions{
		ClientID:     "id",
		ClientSecret: "secret",
		TokenURL:     mustURL(t, "https://auth.example.com/token"),
		HTTPClient:   transport.client(),
		Timeout:      5 * time.Second,
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancelled := make(chan error, 1)
	go func() {
		_, err := provider.AccessToken(ctx)
		cancelled <- err
	}()
	<-started
	kept := make(chan string, 1)
	go func() {
		token, _ := provider.AccessToken(context.Background())
		kept <- token
	}()
	for {
		provider.mu.Lock()
		waiters := provider.pending.waiters
		provider.mu.Unlock()
		if waiters == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller got %v", err)
	}
	close(release)
	if token := <-kept; token != "shared" {
		t.Fatalf("remaining caller got %q, want shared", token)
	}
	if transport.count() != 1 {
		t.Fatalf("token requests = %d, want 1", transport.count())
	}
}
