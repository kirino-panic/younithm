package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"younithm/internal/providers"
	"younithm/internal/providers/apple"
)

func TestAppleConnectionModes(t *testing.T) {
	// Web mode needs no developer credentials. Constructing a check client must
	// not fetch or persist a token; network access happens only during the check.
	if _, err := tryProvider(providers.AppleMusic, map[string]string{apple.WebTokenSetting: "true"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tryProvider(providers.AppleMusic, map[string]string{apple.WebTokenSetting: "false"}); err == nil {
		t.Fatal("accepted invalid flag")
	}
	if _, err := tryProvider(providers.AppleMusic, map[string]string{}); err == nil {
		t.Fatal("developer mode accepted missing credentials")
	}
	// The saved client starts unconfigured and does not discover web tokens
	// unless the flag is explicitly enabled.
	e := newAdminEnv(t)
	e.setup()
	resp, body := e.do("POST", "/api/v1/admin/connections/apple/check", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `"error_kind":"not_configured"`) {
		t.Fatalf("default: %d %s", resp.StatusCode, body)
	}
	if resp, body := e.do("POST", "/api/v1/auth/reauth", map[string]string{"password": adminPW}); resp.StatusCode != 200 {
		t.Fatalf("reauth: %d %s", resp.StatusCode, body)
	}
	for _, value := range []string{"false", "enabled", "a-bearer-token"} {
		if resp, _ := e.do("PUT", "/api/v1/admin/secrets/"+apple.WebTokenSetting, map[string]string{"value": value}); resp.StatusCode != 400 {
			t.Fatalf("accepted flag %q", value)
		}
	}
	if resp, body := e.do("PUT", "/api/v1/admin/secrets/"+apple.WebTokenSetting, map[string]string{"value": "true"}); resp.StatusCode != 200 {
		t.Fatalf("enable: %d %s", resp.StatusCode, body)
	}
	if resp, _ := e.do("DELETE", "/api/v1/admin/secrets/"+apple.WebTokenSetting, nil); resp.StatusCode != 204 {
		t.Fatalf("disable: %d", resp.StatusCode)
	}
	resp, body = e.do("POST", "/api/v1/admin/connections/apple/check", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `"error_kind":"not_configured"`) {
		t.Fatalf("after disable: %d %s", resp.StatusCode, body)
	}
	c, _ := apple.New(apple.Config{WebTokenEnabled: func(context.Context) (bool, error) { return false, nil }})
	if _, err := c.GetTrack(context.Background(), "1001"); !errors.Is(err, providers.ErrNotConfigured) {
		t.Fatalf("disabled without credentials: %v", err)
	}
}

func TestConnectionCheck(t *testing.T) {
	e := newAdminEnv(t)
	if resp, _ := e.do("POST", "/api/v1/admin/connections/spotify/check", nil); resp.StatusCode < 400 {
		t.Fatalf("anonymous check allowed: %d", resp.StatusCode)
	}
	e.setup()
	if resp, _ := e.do("POST", "/api/v1/admin/connections/nope/check", nil); resp.StatusCode != 404 {
		t.Fatalf("unknown provider: %d", resp.StatusCode)
	}
	// Nothing saved yet: the check reports that rather than calling out.
	resp, body := e.do("POST", "/api/v1/admin/connections/spotify/check", nil)
	var out struct {
		OK   bool   `json:"ok"`
		Kind string `json:"error_kind"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	if resp.StatusCode != 200 || out.OK || out.Kind != "not_configured" {
		t.Fatalf("spotify unset: %d %s", resp.StatusCode, body)
	}

	// Details given but incomplete: refused without calling out, nothing saved.
	resp, body = e.do("POST", "/api/v1/admin/connections/spotify/check", map[string]any{"values": map[string]string{"spotify.client_id": "x"}})
	out.OK, out.Kind = true, ""
	_ = json.Unmarshal([]byte(body), &out)
	if resp.StatusCode != 200 || out.OK || out.Kind != "missing" {
		t.Fatalf("spotify partial: %d %s", resp.StatusCode, body)
	}
	_, list := e.do("GET", "/api/v1/admin/secrets", nil)
	if strings.Contains(list, `"set":true`) {
		t.Fatalf("a check stored something: %s", list)
	}
}

func TestOnboardingDoneFlag(t *testing.T) {
	e := newAdminEnv(t)
	e.setup()
	if _, b := e.do("GET", "/api/v1/admin/onboarding", nil); !strings.Contains(b, `"done":false`) {
		t.Fatalf("a fresh install starts unfinished: %s", b)
	}
	if resp, _ := e.do("POST", "/api/v1/admin/onboarding/done", nil); resp.StatusCode != 200 {
		t.Fatalf("finish: %d", resp.StatusCode)
	}
	if _, b := e.do("GET", "/api/v1/admin/onboarding", nil); !strings.Contains(b, `"done":true`) {
		t.Fatalf("after finishing: %s", b)
	}
}
