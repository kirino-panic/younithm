package apple

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"younithm/internal/providers"
)

func TestWebLiveCatalog(t *testing.T) {
	if os.Getenv("YOUNITHM_TEST_APPLE_WEB") != "1" {
		t.Skip("set YOUNITHM_TEST_APPLE_WEB=1 to contact Apple")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	c, err := New(Config{WebTokenEnabled: func(context.Context) (bool, error) { return true, nil }})
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := c.SearchTrack(ctx, providers.TrackQuery{Artist: "Daft Punk", Title: "Get Lucky", Limit: 1})
	if err != nil || len(tracks) != 1 {
		t.Fatalf("search: %v", err)
	}
	track, err := c.GetTrack(ctx, tracks[0].ProviderID)
	if err != nil || len(track.Releases) == 0 || len(track.ISRCs) == 0 || len(track.Artists) == 0 {
		t.Fatalf("song metadata: %v", err)
	}
	if len(tracks[0].Releases) == 0 || len(tracks[0].Artists) == 0 || tracks[0].Releases[0].ProviderID == "" || tracks[0].Artists[0].ProviderID == "" {
		t.Fatal("search omitted relationships")
	}
	if found, err := c.LookupISRC(ctx, track.ISRCs[0]); err != nil || len(found) == 0 {
		t.Fatalf("ISRC: %v", err)
	}
	album, err := c.GetAlbum(ctx, track.Releases[0].ProviderID)
	if err != nil || album.UPC == "" {
		t.Fatalf("album: %v", err)
	}
	if found, err := c.LookupReleaseTracks(ctx, album.ProviderID); err != nil || len(found) == 0 {
		t.Fatalf("album tracks: %v", err)
	}
	if names, ok, err := c.NamesIn(ctx, providers.KindArtist, []string{track.Artists[0].ProviderID}, "ja"); err != nil || !ok || len(names) == 0 {
		t.Fatalf("localized names: %v", err)
	}
	if found, err := c.LookupTrackID(ctx, "1516871518"); err != nil || found.ProviderID != "1657735343" {
		t.Fatalf("retired song equivalent: %v", err)
	}
	t.Log("Live search, relationships, song, ISRC, album/UPC, tracks, localized names, and retired-song equivalent passed")
}

// Synthetic tokens exercise discovery without embedding Apple's credentials.
func fakeWebToken(now time.Time, issuer string, ttl time.Duration) string {
	h, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": "test"})
	p, _ := json.Marshal(map[string]any{"iss": issuer, "iat": now.Unix(), "exp": now.Add(ttl).Unix()})
	return b64(h) + "." + b64(p) + "." + b64(make([]byte, 64))
}

func TestWebDiscoveryConcurrentCacheRefreshAndInvalidation(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var pageCalls, bundleCalls atomic.Int32
	var current atomic.Value
	first := fakeWebToken(now, "AMPWebPlay", 24*time.Hour)
	current.Store(first)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("discovery sent credentials")
		}
		switch r.URL.Path {
		case "/us/new":
			pageCalls.Add(1)
			fmt.Fprint(w, `<script src="https://example.invalid/assets/index.js"></script><script src='/assets/index~rotating.js'></script>`)
		case "/assets/index~rotating.js":
			bundleCalls.Add(1)
			fmt.Fprintf(w, `const unrelated="%s", selected="%s"`, fakeWebToken(now, "other", time.Hour), current.Load())
		default:
			t.Errorf("unexpected discovery %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	s := newWebTokenSource(srv.Client(), func() time.Time { return now })
	s.baseURL = srv.URL
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := s.Token(context.Background())
			if err != nil || got != first {
				t.Errorf("discovery failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if pageCalls.Load() != 1 || bundleCalls.Load() != 1 {
		t.Fatal("concurrent discovery was not shared")
	}
	now = now.Add(webCacheTTL)
	second := fakeWebToken(now, "AMPWebPlay", time.Hour)
	current.Store(second)
	if got, err := s.Token(context.Background()); err != nil || got != second {
		t.Fatalf("refresh: %v", err)
	}
	s.Invalidate(first) // a late 401 from before refresh must preserve the new token
	if got, err := s.Token(context.Background()); err != nil || got != second || pageCalls.Load() != 2 {
		t.Fatalf("stale invalidation: %v", err)
	}
	now = now.Add(time.Hour - webRefreshMargin)
	third := fakeWebToken(now, "AMPWebPlay", time.Hour)
	current.Store(third)
	if got, err := s.Token(context.Background()); err != nil || got != third || pageCalls.Load() != 3 {
		t.Fatalf("expiry refresh: %v", err)
	}
}

func TestWebTokenCandidates(t *testing.T) {
	now := time.Unix(1800000000, 0)
	valid := fakeWebToken(now, "AMPWebPlay", time.Hour)
	for _, token := range []string{
		"garbage", valid + ".extra", fakeWebToken(now, "other", time.Hour),
		fakeWebToken(now, "AMPWebPlay", -time.Hour), fakeWebToken(now, "AMPWebPlay", time.Minute),
		fakeWebToken(now.Add(time.Hour), "AMPWebPlay", time.Hour), valid[:len(valid)-10],
	} {
		if _, ok := webTokenExpiry(token, now); ok {
			t.Error("accepted invalid candidate")
		}
	}
	if _, ok := webTokenExpiry(valid, now); !ok {
		t.Fatal("valid candidate rejected")
	}
}

func TestWebDiscoveryFailureBackoff(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
		retry      string
		delay      time.Duration
	}{
		{"missing bundle", "<html></html>", 200, "", webFailureBackoff},
		{"too large", strings.Repeat("x", webMaxBody+1), 200, "", webFailureBackoff},
		{"rate limited", "", 429, "120", 2 * time.Minute},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Unix(1800000000, 0)
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Retry-After", test.retry)
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			}))
			defer srv.Close()
			s := newWebTokenSource(srv.Client(), func() time.Time { return now })
			s.baseURL = srv.URL
			for i := 0; i < 2; i++ {
				_, err := s.Token(context.Background())
				var rl *providers.RateLimitedError
				if !errors.As(err, &rl) || errors.Is(err, providers.ErrNotFound) || errors.Is(err, providers.ErrNotConfigured) {
					t.Fatalf("not retryable: %v", err)
				}
			}
			if calls.Load() != 1 {
				t.Fatal("failure caused repeated discovery")
			}
			now = now.Add(test.delay)
			s.Token(context.Background())
			if calls.Load() != 2 {
				t.Fatal("discovery did not resume after backoff")
			}
		})
	}
}

func TestWebDiscoveryRejectsOffOriginRedirect(t *testing.T) {
	var external atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { external.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) }))
	defer srv.Close()
	s := newWebTokenSource(srv.Client(), time.Now)
	s.baseURL = srv.URL
	if _, err := s.Token(context.Background()); err == nil || external.Load() != 0 {
		t.Fatal("followed off-origin redirect")
	}
}

func TestWebDiscoveryWaiterCancellation(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-release }))
	defer srv.Close()
	s := newWebTokenSource(srv.Client(), time.Now)
	s.baseURL = srv.URL
	done := make(chan struct{})
	go func() { defer close(done); s.Token(context.Background()) }()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := s.Token(ctx)
	close(release)
	<-done
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting caller ignored cancellation: %v", err)
	}
}

func TestWebClientAuthRotationAndModeChanges(t *testing.T) {
	now := time.Unix(1800000000, 0)
	first := fakeWebToken(now, "AMPWebPlay", time.Hour)
	second := fakeWebToken(now, "AMPWebPlay", 2*time.Hour)
	var bundleCalls, apiCalls atomic.Int32
	enabled := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/us/new":
			fmt.Fprint(w, `<script src="/assets/index-test.js"></script>`)
		case "/assets/index-test.js":
			if bundleCalls.Add(1) == 1 {
				fmt.Fprintf(w, `"%s"`, first)
			} else {
				fmt.Fprintf(w, `"%s"`, second)
			}
		case "/catalog/us/songs/1001":
			apiCalls.Add(1)
			if r.Header.Get("Origin") != webOrigin {
				t.Error("web request missing Origin")
			}
			if r.Header.Get("Authorization") == "Bearer "+first {
				w.WriteHeader(401)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+second {
				t.Error("unexpected token")
			}
			fmt.Fprint(w, `{"data":[`+songJSON+`]}`)
		default:
			t.Errorf("unexpected path %s", r.URL)
		}
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client(), Now: func() time.Time { return now },
		WebTokenEnabled: func(context.Context) (bool, error) { return enabled, nil }})
	if err != nil {
		t.Fatal(err)
	}
	c.web.baseURL = srv.URL
	track, err := c.GetTrack(context.Background(), "1001")
	if err != nil || track.ProviderID != "1001" || apiCalls.Load() != 2 || bundleCalls.Load() != 2 {
		t.Fatalf("rotation: %v", err)
	}
	enabled = false
	if _, err := c.GetTrack(context.Background(), "1001"); !errors.Is(err, providers.ErrNotConfigured) || apiCalls.Load() != 2 {
		t.Fatalf("disable did not take effect: %v", err)
	}
	enabled = true
	if _, err := c.GetTrack(context.Background(), "1001"); err != nil || bundleCalls.Load() != 2 {
		t.Fatalf("re-enable: %v", err)
	}
}

func TestRejectedWebTokenDoesNotLoopOrFallBack(t *testing.T) {
	now := time.Unix(1800000000, 0)
	token := fakeWebToken(now, "AMPWebPlay", time.Hour)
	var apiCalls, bundleCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/us/new":
			fmt.Fprint(w, `<script src="/assets/index-test.js"></script>`)
		case "/assets/index-test.js":
			bundleCalls.Add(1)
			fmt.Fprintf(w, `"%s"`, token)
		default:
			apiCalls.Add(1)
			w.WriteHeader(401)
		}
	}))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client(), Now: func() time.Time { return now },
		WebTokenEnabled: func(context.Context) (bool, error) { return true, nil },
		Credentials: func(context.Context) (string, string, string, error) {
			t.Error("fell back to developer credentials")
			return "", "", "", providers.ErrNotConfigured
		}})
	c.web.baseURL = srv.URL
	for i := 0; i < 3; i++ {
		_, err := c.GetTrack(context.Background(), "1001")
		var rl *providers.RateLimitedError
		if !errors.As(err, &rl) || strings.Contains(err.Error(), token) {
			t.Fatalf("rejection: %v", err)
		}
	}
	if apiCalls.Load() != 1 || bundleCalls.Load() != 2 {
		t.Fatalf("repeated rejected token: API %d, discovery %d", apiCalls.Load(), bundleCalls.Load())
	}
	now = now.Add(webFailureBackoff)
	c.GetTrack(context.Background(), "1001")
	if apiCalls.Load() != 2 {
		t.Fatal("did not retry the published token after cooldown")
	}
}

func TestWebCatalogRateLimitKeepsCachedToken(t *testing.T) {
	now := time.Unix(1800000000, 0)
	token := fakeWebToken(now, "AMPWebPlay", time.Hour)
	var bundles atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/us/new":
			fmt.Fprint(w, `<script src="/assets/index-test.js"></script>`)
		case "/assets/index-test.js":
			bundles.Add(1)
			fmt.Fprintf(w, `"%s"`, token)
		default:
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(429)
		}
	}))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client(), Now: func() time.Time { return now },
		WebTokenEnabled: func(context.Context) (bool, error) { return true, nil }})
	c.web.baseURL = srv.URL
	for i := 0; i < 2; i++ {
		_, err := c.GetTrack(context.Background(), "1001")
		var rl *providers.RateLimitedError
		if !errors.As(err, &rl) || rl.RetryAfter != 120 {
			t.Fatalf("rate limit: %v", err)
		}
	}
	if bundles.Load() != 1 {
		t.Fatal("catalog rate limit caused token rediscovery")
	}
}
