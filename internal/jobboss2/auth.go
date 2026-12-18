package jobboss2

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

// TokenProvider supplies bearer tokens for API requests.
type TokenProvider interface {
	// AccessToken returns a token, or the context's error when ctx ends first.
	AccessToken(ctx context.Context) (string, error)
	// Invalidate discards token after the API rejected it and reports whether
	// the provider can obtain a different one.
	Invalidate(token string) bool
}

// StaticTokenProvider returns a pre-issued token that it cannot refresh.
type StaticTokenProvider struct {
	token string
}

// NewStaticTokenProvider returns a provider for a pre-issued access token.
func NewStaticTokenProvider(token string) *StaticTokenProvider {
	return &StaticTokenProvider{token: token}
}

// AccessToken implements TokenProvider.
func (p *StaticTokenProvider) AccessToken(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return p.token, nil
}

// Invalidate implements TokenProvider. A static token cannot be refreshed.
func (p *StaticTokenProvider) Invalidate(string) bool {
	return false
}

// ClientCredentialsOptions configures a ClientCredentialsTokenProvider.
type ClientCredentialsOptions struct {
	ClientID     string
	ClientSecret string
	TokenURL     *url.URL
	// HTTPClient sends token requests. It must not follow redirects.
	HTTPClient *http.Client
	// Timeout bounds each token request.
	Timeout time.Duration
	// Now returns the current time. It defaults to time.Now.
	Now func() time.Time
}

// ClientCredentialsTokenProvider obtains tokens with the OAuth 2.0 client
// credentials grant, caches them, and refreshes them before they expire.
// Concurrent callers share one token request, which is cancelled when every
// caller waiting on it gives up.
type ClientCredentialsTokenProvider struct {
	options ClientCredentialsOptions

	mu      sync.Mutex
	cached  *cachedToken
	pending *pendingToken
}

type cachedToken struct {
	accessToken string
	refreshAt   time.Time
}

type pendingToken struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	token   cachedToken
	err     error
}

// NewClientCredentialsTokenProvider returns a provider for the given credentials.
func NewClientCredentialsTokenProvider(options ClientCredentialsOptions) *ClientCredentialsTokenProvider {
	if options.HTTPClient == nil {
		options.HTTPClient = NewHTTPClient()
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	return &ClientCredentialsTokenProvider{options: options}
}

// AccessToken implements TokenProvider.
func (p *ClientCredentialsTokenProvider) AccessToken(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p.mu.Lock()
	if p.cached != nil && p.options.Now().Before(p.cached.refreshAt) {
		token := p.cached.accessToken
		p.mu.Unlock()
		return token, nil
	}
	pending := p.pending
	if pending == nil {
		requestCtx, cancel := context.WithCancel(context.Background())
		pending = &pendingToken{done: make(chan struct{}), cancel: cancel}
		p.pending = pending
		go p.fetch(requestCtx, pending)
	}
	pending.waiters++
	p.mu.Unlock()

	select {
	case <-pending.done:
		p.mu.Lock()
		pending.waiters--
		p.mu.Unlock()
		if pending.err != nil {
			return "", pending.err
		}
		return pending.token.accessToken, nil
	case <-ctx.Done():
		p.mu.Lock()
		pending.waiters--
		if pending.waiters == 0 && p.pending == pending {
			p.pending = nil
			pending.cancel()
		}
		p.mu.Unlock()
		return "", ctx.Err()
	}
}

// Invalidate implements TokenProvider.
func (p *ClientCredentialsTokenProvider) Invalidate(token string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached != nil && p.cached.accessToken == token {
		p.cached = nil
	}
	return true
}

func (p *ClientCredentialsTokenProvider) fetch(ctx context.Context, pending *pendingToken) {
	defer pending.cancel()
	token, err := p.requestToken(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		p.cached = &token
	}
	pending.token = token
	pending.err = err
	if p.pending == pending {
		p.pending = nil
	}
	close(pending.done)
}

func (p *ClientCredentialsTokenProvider) requestToken(ctx context.Context) (cachedToken, error) {
	ctx, cancel := context.WithTimeout(ctx, p.options.Timeout)
	defer cancel()

	form := encodeForm([][2]string{
		{"client_id", p.options.ClientID},
		{"client_secret", p.options.ClientSecret},
		{"grant_type", "client_credentials"},
		{"scope", "openid"},
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.options.TokenURL.String(), strings.NewReader(form))
	if err != nil {
		return cachedToken{}, &NetworkError{Message: "Could not obtain a JobBOSS2 access token", Err: err}
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := p.options.HTTPClient.Do(request)
	if err != nil {
		return cachedToken{}, &NetworkError{Message: "Could not obtain a JobBOSS2 access token", Err: err}
	}
	body, err := readBody(response.Body)
	if err != nil {
		return cachedToken{}, &NetworkError{Message: "Could not read the JobBOSS2 token response", Err: err}
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		sanitized := sanitizeTokenError(body, []string{p.options.ClientID, p.options.ClientSecret})
		return cachedToken{}, newAPIError(response.StatusCode, http.MethodPost, tokenPath(p.options.TokenURL), sanitized)
	}

	accessToken, lifetime, ok := parseTokenResponse(body)
	if !ok {
		return cachedToken{}, &NetworkError{Message: "The JobBOSS2 token endpoint returned an invalid response"}
	}
	skew := min(60*time.Second, max(time.Second, lifetime/10))
	return cachedToken{accessToken: accessToken, refreshAt: p.options.Now().Add(lifetime - skew)}, nil
}

func tokenPath(tokenURL *url.URL) string {
	if path := tokenURL.EscapedPath(); path != "" {
		return path
	}
	return "/"
}

func parseTokenResponse(body json.RawMessage) (string, time.Duration, bool) {
	value, err := jsonvalue.Parse(body)
	if err != nil {
		return "", 0, false
	}
	object, ok := value.(*jsonvalue.Object)
	if !ok {
		return "", 0, false
	}
	rawToken, _ := object.Get("access_token")
	accessToken, ok := rawToken.(string)
	if !ok || accessToken == "" {
		return "", 0, false
	}
	if tokenType, present := object.Get("token_type"); present {
		if _, ok := tokenType.(string); !ok {
			return "", 0, false
		}
	}
	expiresIn := 3600.0
	if rawExpiresIn, present := object.Get("expires_in"); present {
		number, ok := rawExpiresIn.(float64)
		if !ok || number <= 0 || number != math.Trunc(number) || number > maxSafeInteger {
			return "", 0, false
		}
		expiresIn = number
	}
	lifetime := time.Duration(min(expiresIn, float64(math.MaxInt64/int64(time.Second)))) * time.Second
	return accessToken, lifetime, true
}

const maxSafeInteger = 1<<53 - 1

func sanitizeTokenError(body json.RawMessage, secrets []string) json.RawMessage {
	fallback := jsonvalue.NewObject()
	fallback.Set("detail", "The JobBOSS2 token endpoint rejected the request")

	sanitized := jsonvalue.NewObject()
	if value, err := jsonvalue.Parse(body); err == nil {
		if object, ok := value.(*jsonvalue.Object); ok {
			for _, key := range []string{"detail", "instance", "status", "title", "type"} {
				candidate, ok := object.Get(key)
				if !ok {
					continue
				}
				switch candidate := candidate.(type) {
				case string:
					sanitized.Set(key, redact(candidate, secrets))
				case float64, bool, nil:
					sanitized.Set(key, candidate)
				}
			}
		}
	}
	if sanitized.Len() == 0 {
		sanitized = fallback
	}
	encoded, _ := jsonvalue.Marshal(sanitized)
	return encoded
}

func redact(value string, secrets []string) string {
	var unique []string
	for _, secret := range secrets {
		if secret != "" && !slices.Contains(unique, secret) {
			unique = append(unique, secret)
		}
	}
	slices.SortStableFunc(unique, func(left, right string) int { return len(right) - len(left) })
	for _, secret := range unique {
		value = strings.ReplaceAll(value, secret, "[redacted]")
	}
	return value
}

// readBody reads a response body the way fetch's Response.text() does: it drops
// a UTF-8 byte order mark and replaces invalid UTF-8. An empty body becomes JSON
// null, valid JSON is kept, and any other text becomes a JSON string.
func readBody(body io.ReadCloser) (json.RawMessage, error) {
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	text := strings.ToValidUTF8(string(data), "\uFFFD")
	if text == "" {
		return json.RawMessage("null"), nil
	}
	if json.Valid([]byte(text)) {
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, []byte(text)); err == nil {
			return compacted.Bytes(), nil
		}
	}
	encoded, err := jsonvalue.Marshal(text)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}
