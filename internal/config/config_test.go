package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func lookup(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}

func TestLoadClientCredentialsWithSafeDefaults(t *testing.T) {
	cfg, err := Load(lookup(map[string]string{
		"JOBBOSS2_CLIENT_ID":     "client-id",
		"JOBBOSS2_CLIENT_SECRET": "client-secret",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowWrites || cfg.EnableUndocumented || cfg.RequestTimeout != 30*time.Second {
		t.Errorf("config = %+v", cfg)
	}
	if !cfg.Auth.UsesClientCredentials() || cfg.Auth.ClientID != "client-id" || cfg.Auth.ClientSecret != "client-secret" {
		t.Errorf("auth = %+v", cfg.Auth)
	}
	if got := cfg.BaseURL.String(); got != "https://api-jb2.integrations.ecimanufacturing.com/" {
		t.Errorf("BaseURL = %s", got)
	}
	if got := cfg.Auth.TokenURL.String(); got != DefaultTokenURL {
		t.Errorf("TokenURL = %s", got)
	}
}

func TestLoadStaticTokenAndExplicitOptions(t *testing.T) {
	cfg, err := Load(lookup(map[string]string{
		"JOBBOSS2_ACCESS_TOKEN":        "access-token",
		"JOBBOSS2_ALLOW_WRITES":        "true",
		"JOBBOSS2_BASE_URL":            "http://localhost:8787",
		"JOBBOSS2_ENABLE_UNDOCUMENTED": "true",
		"JOBBOSS2_REQUEST_TIMEOUT_MS":  "5000",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AllowWrites || !cfg.EnableUndocumented || cfg.RequestTimeout != 5*time.Second {
		t.Errorf("config = %+v", cfg)
	}
	if cfg.Auth.UsesClientCredentials() || cfg.Auth.AccessToken != "access-token" || cfg.Auth.TokenURL != nil {
		t.Errorf("auth = %+v", cfg.Auth)
	}
	if got := cfg.BaseURL.String(); got != "http://localhost:8787/" {
		t.Errorf("BaseURL = %s", got)
	}
}

func TestLoadAllowsPlainHTTPOnLoopbackOnly(t *testing.T) {
	for input, want := range map[string]string{
		"http://127.0.0.1:8787":   "http://127.0.0.1:8787/",
		"http://[::1]:8787":       "http://[::1]:8787/",
		"http://LOCALHOST:8787/":  "http://localhost:8787/",
		"https://Example.com:443": "https://example.com/",
	} {
		cfg, err := Load(lookup(map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": input}))
		if err != nil {
			t.Errorf("%s: %v", input, err)
			continue
		}
		if got := cfg.BaseURL.String(); got != want {
			t.Errorf("%s: BaseURL = %s, want %s", input, got, want)
		}
	}
}

func TestLoadTreatsEmptySecretsAsUnset(t *testing.T) {
	cfg, err := Load(lookup(map[string]string{
		"JOBBOSS2_ACCESS_TOKEN":  "token",
		"JOBBOSS2_CLIENT_ID":     "",
		"JOBBOSS2_CLIENT_SECRET": "",
	}))
	if err != nil || cfg.Auth.AccessToken != "token" {
		t.Fatalf("Load() = %+v, %v", cfg, err)
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	cases := []struct {
		environment map[string]string
		message     string
	}{
		{map[string]string{}, "Set JOBBOSS2_ACCESS_TOKEN"},
		{map[string]string{"JOBBOSS2_CLIENT_ID": "id"}, "must be set together"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_CLIENT_ID": "id", "JOBBOSS2_CLIENT_SECRET": "secret"}, "not both"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": "http://example.com"}, "must use HTTPS"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": "https://example.com/api"}, "must not contain a path"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": "https://user@example.com"}, "must not contain credentials"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": "https://example.com?x=1"}, "must not contain a query string"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": "https://example.com#top"}, "must not contain a query string or fragment"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": "not a url"}, "must be a valid URL"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_BASE_URL": ""}, "JOBBOSS2_BASE_URL must not be empty"},
		{map[string]string{"JOBBOSS2_CLIENT_ID": "id", "JOBBOSS2_CLIENT_SECRET": "secret", "JOBBOSS2_TOKEN_URL": "http://auth.example.com/token"}, "JOBBOSS2_TOKEN_URL must use HTTPS"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_ALLOW_WRITES": "yes"}, `JOBBOSS2_ALLOW_WRITES must be "true" or "false"`},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_ENABLE_UNDOCUMENTED": ""}, `JOBBOSS2_ENABLE_UNDOCUMENTED must be "true" or "false"`},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_REQUEST_TIMEOUT_MS": "99"}, "from 100 to 300000"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_REQUEST_TIMEOUT_MS": "300001"}, "from 100 to 300000"},
		{map[string]string{"JOBBOSS2_ACCESS_TOKEN": "token", "JOBBOSS2_REQUEST_TIMEOUT_MS": "1e4"}, "from 100 to 300000"},
	}
	for _, c := range cases {
		_, err := Load(lookup(c.environment))
		var configErr *Error
		if !errors.As(err, &configErr) || !strings.Contains(err.Error(), c.message) {
			t.Errorf("%v: error = %v, want %q", c.environment, err, c.message)
		}
	}
}
