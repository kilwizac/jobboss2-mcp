// Package config loads the server configuration from environment variables.
package config

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
)

// DefaultTokenURL is ECI's OAuth 2.0 token endpoint for Integration Engine API users.
const DefaultTokenURL = "https://api-user.integrations.ecimanufacturing.com/oauth2/api-user/token"

const defaultTimeout = 30 * time.Second

// Error reports invalid configuration.
type Error struct {
	Message string
}

func (e *Error) Error() string { return e.Message }

// Auth holds API credentials. Exactly one of AccessToken or the client
// credentials is set.
type Auth struct {
	AccessToken  string
	ClientID     string
	ClientSecret string
	TokenURL     *url.URL
}

// UsesClientCredentials reports whether the server obtains its own tokens.
func (a Auth) UsesClientCredentials() bool {
	return a.AccessToken == ""
}

// Config is the server configuration.
type Config struct {
	AllowWrites        bool
	Auth               Auth
	BaseURL            *url.URL
	EnableUndocumented bool
	RequestTimeout     time.Duration
}

// Load reads the configuration through lookup, which has the signature of
// os.LookupEnv.
func Load(lookup func(string) (string, bool)) (*Config, error) {
	var problems []string
	allowWrites := parseBool(lookup, "JOBBOSS2_ALLOW_WRITES", &problems)
	enableUndocumented := parseBool(lookup, "JOBBOSS2_ENABLE_UNDOCUMENTED", &problems)
	timeout := parseTimeout(lookup, &problems)
	baseURLText := parseText(lookup, "JOBBOSS2_BASE_URL", catalog.Default.API.ServerURL, &problems)
	tokenURLText := parseText(lookup, "JOBBOSS2_TOKEN_URL", DefaultTokenURL, &problems)
	if len(problems) > 0 {
		return nil, &Error{Message: strings.Join(problems, "; ")}
	}

	accessToken := secret(lookup, "JOBBOSS2_ACCESS_TOKEN")
	clientID := secret(lookup, "JOBBOSS2_CLIENT_ID")
	clientSecret := secret(lookup, "JOBBOSS2_CLIENT_SECRET")
	if accessToken != "" && (clientID != "" || clientSecret != "") {
		return nil, &Error{Message: "Set JOBBOSS2_ACCESS_TOKEN or JOBBOSS2_CLIENT_ID and JOBBOSS2_CLIENT_SECRET, not both"}
	}

	var auth Auth
	switch {
	case accessToken != "":
		auth = Auth{AccessToken: accessToken}
	case clientID != "" && clientSecret != "":
		tokenURL, err := parseURL(tokenURLText, "JOBBOSS2_TOKEN_URL")
		if err != nil {
			return nil, err
		}
		auth = Auth{ClientID: clientID, ClientSecret: clientSecret, TokenURL: tokenURL}
	case clientID != "" || clientSecret != "":
		return nil, &Error{Message: "JOBBOSS2_CLIENT_ID and JOBBOSS2_CLIENT_SECRET must be set together"}
	default:
		return nil, &Error{Message: "Set JOBBOSS2_ACCESS_TOKEN or JOBBOSS2_CLIENT_ID and JOBBOSS2_CLIENT_SECRET"}
	}

	baseURL, err := parseURL(baseURLText, "JOBBOSS2_BASE_URL")
	if err != nil {
		return nil, err
	}
	if baseURL.Path != "/" {
		return nil, &Error{Message: "JOBBOSS2_BASE_URL must not contain a path"}
	}

	return &Config{
		AllowWrites:        allowWrites,
		Auth:               auth,
		BaseURL:            baseURL,
		EnableUndocumented: enableUndocumented,
		RequestTimeout:     timeout,
	}, nil
}

func secret(lookup func(string) (string, bool), name string) string {
	value, _ := lookup(name)
	return value
}

func parseBool(lookup func(string) (string, bool), name string, problems *[]string) bool {
	value, ok := lookup(name)
	if !ok {
		return false
	}
	switch value {
	case "true":
		return true
	case "false":
		return false
	default:
		*problems = append(*problems, name+` must be "true" or "false"`)
		return false
	}
}

var digits = regexp.MustCompile(`^[0-9]+$`)

func parseTimeout(lookup func(string) (string, bool), problems *[]string) time.Duration {
	value, ok := lookup("JOBBOSS2_REQUEST_TIMEOUT_MS")
	if !ok {
		return defaultTimeout
	}
	milliseconds, err := strconv.ParseInt(value, 10, 64)
	if !digits.MatchString(value) || err != nil || milliseconds < 100 || milliseconds > 300_000 {
		*problems = append(*problems, "JOBBOSS2_REQUEST_TIMEOUT_MS must be an integer from 100 to 300000")
		return 0
	}
	return time.Duration(milliseconds) * time.Millisecond
}

func parseText(lookup func(string) (string, bool), name, fallback string, problems *[]string) string {
	value, ok := lookup(name)
	if !ok {
		return fallback
	}
	if value == "" {
		*problems = append(*problems, name+" must not be empty")
	}
	return value
}

var defaultPorts = map[string]string{"http": "80", "https": "443"}

func parseURL(value, name string) (*url.URL, error) {
	trimmed := strings.TrimFunc(value, func(r rune) bool { return r <= ' ' })
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Opaque != "" {
		return nil, &Error{Message: name + " must be a valid URL"}
	}
	parsed.Host = strings.ToLower(parsed.Host)
	if parsed.Port() == defaultPorts[parsed.Scheme] {
		parsed.Host = strings.TrimSuffix(parsed.Host, ":"+parsed.Port())
	}
	if parsed.Path == "" {
		parsed.Path = "/"
		parsed.RawPath = ""
	}

	hostname := parsed.Hostname()
	loopback := hostname == "127.0.0.1" || hostname == "::1" || hostname == "localhost"
	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !loopback) {
		return nil, &Error{Message: name + " must use HTTPS unless it targets localhost"}
	}
	if parsed.User != nil {
		return nil, &Error{Message: name + " must not contain credentials"}
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Contains(trimmed, "#") {
		return nil, &Error{Message: name + " must not contain a query string or fragment"}
	}
	return parsed, nil
}
