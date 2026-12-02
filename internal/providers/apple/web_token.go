package apple

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"younithm/internal/providers"
)

// WebTokenSetting is an opt-in flag, not a bearer token. Its only valid stored
// value is "true"; deleting it restores developer-credential mode.
const WebTokenSetting = "apple.web_token_enabled"

const (
	webOrigin         = "https://music.apple.com"
	webMaxBody        = 6 << 20
	webCacheTTL       = 6 * time.Hour
	webRefreshMargin  = 5 * time.Minute
	webFailureBackoff = time.Minute
)

var (
	webScripts = regexp.MustCompile(`(?i)<script\b[^>]*\bsrc\s*=\s*["']([^"']+)["']`)
	webJWTs    = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
)

type webTokenSource struct {
	hc         *http.Client
	now        func() time.Time
	baseURL    string // fixed in production; test servers replace it
	mu         sync.Mutex
	inflight   chan struct{}
	token      string
	freshUntil time.Time
	retryAt    time.Time
	// A rejected token must not be repeatedly rediscovered and sent again.
	rejected string
}

func newWebTokenSource(hc *http.Client, now func() time.Time) *webTokenSource {
	return &webTokenSource{hc: hc, now: now, baseURL: webOrigin}
}

func webUnavailable() error {
	// Matching propagates RateLimitedError to the queue instead of treating an
	// unavailable experimental source as a missing song or a negative match.
	return fmt.Errorf("apple: experimental web connection unavailable: %w", &providers.RateLimitedError{Provider: providers.AppleMusic, RetryAfter: int(webFailureBackoff.Seconds())})
}

func (s *webTokenSource) Token(ctx context.Context) (string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		s.mu.Lock()
		now := s.now()
		if s.token != "" && now.Before(s.freshUntil) {
			token := s.token
			s.mu.Unlock()
			return token, nil
		}
		if now.Before(s.retryAt) {
			retry := int(s.retryAt.Sub(now).Seconds()) + 1
			s.mu.Unlock()
			return "", fmt.Errorf("apple: experimental web connection unavailable: %w", &providers.RateLimitedError{Provider: providers.AppleMusic, RetryAfter: retry})
		}
		if wait := s.inflight; wait != nil {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-wait:
				continue
			}
		}
		if !s.retryAt.IsZero() {
			// A transient 401 must not blacklist a still-published token until
			// Apple rotates it. Permit another attempt after the cooldown.
			s.rejected = ""
			s.retryAt = time.Time{}
		}
		s.inflight = make(chan struct{})
		s.mu.Unlock()

		token, expires, err := s.discover(ctx)
		s.mu.Lock()
		if err == nil && token == s.rejected {
			err = errors.New("web token still rejected")
		}
		if err == nil {
			s.token = token
			s.freshUntil = minTime(expires.Add(-webRefreshMargin), s.now().Add(webCacheTTL))
			s.retryAt = time.Time{}
		} else if ctx.Err() == nil {
			delay := webFailureBackoff
			var rl *providers.RateLimitedError
			if errors.As(err, &rl) && time.Duration(rl.RetryAfter)*time.Second > delay {
				delay = time.Duration(rl.RetryAfter) * time.Second
			}
			s.retryAt = s.now().Add(delay)
		}
		close(s.inflight)
		s.inflight = nil
		s.mu.Unlock()
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			var rl *providers.RateLimitedError
			if errors.As(err, &rl) && rl.RetryAfter > int(webFailureBackoff.Seconds()) {
				return "", fmt.Errorf("apple: experimental web connection unavailable: %w", rl)
			}
			return "", webUnavailable()
		}
		return token, nil
	}
}

func (s *webTokenSource) Invalidate(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == token {
		s.rejected, s.token = token, ""
		s.freshUntil = time.Time{}
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// fetch never sends credentials and never follows redirects off the web origin.
func (s *webTokenSource) fetch(ctx context.Context, target string) ([]byte, error) {
	base, err := url.Parse(s.baseURL)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil {
		return nil, errors.New("web asset is outside the allowed origin")
	}
	hc := *s.hc
	hc.Jar = nil
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Scheme != base.Scheme || req.URL.Host != base.Host || req.URL.User != nil {
			return errors.New("web asset redirect rejected")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retry := int(webFailureBackoff.Seconds())
		if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > retry && seconds <= 86400 {
			retry = seconds
		} else if until, err := http.ParseTime(resp.Header.Get("Retry-After")); err == nil {
			if seconds := int(until.Sub(s.now()).Seconds()) + 1; seconds > retry && seconds <= 86400 {
				retry = seconds
			}
		}
		return nil, &providers.RateLimitedError{Provider: providers.AppleMusic, RetryAfter: retry}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("web asset HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, webMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > webMaxBody {
		return nil, errors.New("web asset too large")
	}
	return body, nil
}

func (s *webTokenSource) discover(ctx context.Context) (string, time.Time, error) {
	page, err := s.fetch(ctx, s.baseURL+"/us/new")
	if err != nil {
		return "", time.Time{}, err
	}
	base, _ := url.Parse(s.baseURL)
	// Only the entry bundle is inspected. Never execute downloaded code or crawl
	// arbitrary imports, third-party assets, or URLs supplied through settings.
	for _, match := range webScripts.FindAllSubmatch(page, 32) {
		ref, err := url.Parse(html.UnescapeString(string(match[1])))
		if err != nil {
			continue
		}
		u := base.ResolveReference(ref)
		if u.Host != base.Host || u.Scheme != base.Scheme || u.User != nil ||
			!strings.HasPrefix(u.Path, "/assets/index") || !strings.HasSuffix(u.Path, ".js") ||
			strings.Contains(strings.TrimPrefix(u.Path, "/assets/"), "/") {
			continue
		}
		bundle, err := s.fetch(ctx, u.String())
		if err != nil {
			return "", time.Time{}, err
		}
		for _, candidate := range webJWTs.FindAll(bundle, 32) {
			token := string(candidate)
			if expires, ok := webTokenExpiry(token, s.now()); ok {
				return token, expires, nil
			}
		}
		return "", time.Time{}, errors.New("web token not found in entry bundle")
	}
	return "", time.Time{}, errors.New("web entry bundle not found")
}

// Claims identify candidates and schedule refresh; decoding is not signature
// verification. Actual acceptance is determined by the Apple catalogue API.
func webTokenExpiry(token string, now time.Time) (time.Time, bool) {
	if len(token) > 16<<10 {
		return time.Time{}, false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var claims struct {
		Iss string `json:"iss"`
		Exp int64  `json:"exp"`
		Iat int64  `json:"iat"`
	}
	h, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(h, &header) != nil || header.Alg != "ES256" || header.Kid == "" {
		return time.Time{}, false
	}
	p, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(p, &claims) != nil || claims.Iss != "AMPWebPlay" || claims.Iat > now.Add(webRefreshMargin).Unix() {
		return time.Time{}, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return time.Time{}, false
	}
	expires := time.Unix(claims.Exp, 0)
	return expires, expires.After(now.Add(webRefreshMargin))
}
