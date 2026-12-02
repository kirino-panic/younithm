package social

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultPDS is where sign-in starts for accounts that don't name a server.
// It hands back the account's own PDS, which every later call goes to.
const DefaultPDS = "https://bsky.social"

// Bluesky is an app-password session with one account's PDS.
type Bluesky struct {
	HTTP       *http.Client
	Entry      string // sign-in server, DefaultPDS when ""
	Identifier string // handle or DID
	Password   string // an app password

	mu      sync.Mutex
	did     string
	handle  string
	pds     string
	access  string
	refresh string
}

// ErrAuth means the server refused the handle and app password.
var ErrAuth = errors.New("bluesky: handle or app password refused")

type xrpcError struct {
	Status  int
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (e *xrpcError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("bluesky: %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("bluesky: HTTP %d %s", e.Status, e.Code)
}

func (b *Bluesky) client() *http.Client {
	if b.HTTP != nil {
		return b.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

type session struct {
	DID        string          `json:"did"`
	Handle     string          `json:"handle"`
	AccessJwt  string          `json:"accessJwt"`
	RefreshJwt string          `json:"refreshJwt"`
	DIDDoc     json.RawMessage `json:"didDoc"`
}

// pdsFrom finds the #atproto_pds service in a DID document.
func pdsFrom(doc json.RawMessage) string {
	var d struct {
		Service []struct {
			ID              string `json:"id"`
			Type            string `json:"type"`
			ServiceEndpoint string `json:"serviceEndpoint"`
		} `json:"service"`
	}
	if json.Unmarshal(doc, &d) != nil {
		return ""
	}
	for _, s := range d.Service {
		if strings.HasSuffix(s.ID, "#atproto_pds") || s.Type == "AtprotoPersonalDataServer" {
			return strings.TrimRight(s.ServiceEndpoint, "/")
		}
	}
	return ""
}

func (b *Bluesky) adopt(s session, base string) {
	b.did, b.handle, b.access, b.refresh = s.DID, s.Handle, s.AccessJwt, s.RefreshJwt
	b.pds = base
	if p := pdsFrom(s.DIDDoc); p != "" {
		b.pds = p
	}
}

// Login opens a session. Calls log in on their own when needed.
func (b *Bluesky) Login(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.login(ctx)
}

func (b *Bluesky) login(ctx context.Context) error {
	base := strings.TrimRight(b.Entry, "/")
	if base == "" {
		base = DefaultPDS
	}
	var s session
	err := b.do(ctx, base, "", http.MethodPost, "com.atproto.server.createSession", nil,
		map[string]string{"identifier": strings.TrimPrefix(strings.TrimSpace(b.Identifier), "@"), "password": b.Password}, &s)
	var xe *xrpcError
	if errors.As(err, &xe) && (xe.Status == 401 || xe.Code == "AuthenticationRequired") {
		return ErrAuth
	}
	if err != nil {
		return err
	}
	b.adopt(s, base)
	return nil
}

func (b *Bluesky) refreshSession(ctx context.Context) error {
	var s session
	if err := b.do(ctx, b.pds, b.refresh, http.MethodPost, "com.atproto.server.refreshSession", nil, nil, &s); err != nil {
		return err
	}
	b.adopt(s, b.pds)
	return nil
}

// Handle and DID of the signed-in account.
func (b *Bluesky) Account() (handle, did string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.handle, b.did
}

// call makes an authenticated XRPC call, signing in or refreshing once when
// the token is missing or expired.
func (b *Bluesky) call(ctx context.Context, method, nsid string, q url.Values, in, out any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.access == "" {
		if err := b.login(ctx); err != nil {
			return err
		}
	}
	err := b.do(ctx, b.pds, b.access, method, nsid, q, in, out)
	var xe *xrpcError
	if errors.As(err, &xe) && (xe.Code == "ExpiredToken" || xe.Code == "InvalidToken" || xe.Status == 401) {
		if b.refreshSession(ctx) != nil {
			if err := b.login(ctx); err != nil {
				return err
			}
		}
		err = b.do(ctx, b.pds, b.access, method, nsid, q, in, out)
	}
	return err
}

// do sends one XRPC request. in is JSON, or raw bytes when it is a blob.
func (b *Bluesky) do(ctx context.Context, base, token, method, nsid string, q url.Values, in, out any) error {
	u := base + "/xrpc/" + nsid
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	ctype := ""
	switch v := in.(type) {
	case nil:
	case blob:
		body, ctype = bytes.NewReader(v.data), v.mime
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		body, ctype = bytes.NewReader(raw), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := b.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		xe := &xrpcError{Status: res.StatusCode}
		_ = json.Unmarshal(raw, xe)
		return xe
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

type blob struct {
	data []byte
	mime string
}

// BlobRef is an uploaded blob, as records embed it.
type BlobRef = json.RawMessage

// UploadBlob uploads data and returns its reference.
func (b *Bluesky) UploadBlob(ctx context.Context, data []byte, mime string) (BlobRef, error) {
	var out struct {
		Blob json.RawMessage `json:"blob"`
	}
	if err := b.call(ctx, http.MethodPost, "com.atproto.repo.uploadBlob", nil, blob{data, mime}, &out); err != nil {
		return nil, err
	}
	return out.Blob, nil
}

// Profile is the account's app.bsky.actor.profile record, every field kept
// so writing it back loses nothing.
type Profile struct {
	Value map[string]any
	CID   string // "" when the account has no profile record yet
}

// Description is the bio.
func (p Profile) Description() string { s, _ := p.Value["description"].(string); return s }

// GetProfile reads the profile record.
func (b *Bluesky) GetProfile(ctx context.Context) (Profile, error) {
	_, did := b.Account()
	if did == "" {
		if err := b.Login(ctx); err != nil {
			return Profile{}, err
		}
		_, did = b.Account()
	}
	var out struct {
		CID   string         `json:"cid"`
		Value map[string]any `json:"value"`
	}
	q := url.Values{"repo": {did}, "collection": {"app.bsky.actor.profile"}, "rkey": {"self"}}
	err := b.call(ctx, http.MethodGet, "com.atproto.repo.getRecord", q, nil, &out)
	var xe *xrpcError
	if errors.As(err, &xe) && xe.Code == "RecordNotFound" {
		return Profile{Value: map[string]any{"$type": "app.bsky.actor.profile"}}, nil
	}
	if err != nil {
		return Profile{}, err
	}
	if out.Value == nil {
		out.Value = map[string]any{"$type": "app.bsky.actor.profile"}
	}
	return Profile{Value: out.Value, CID: out.CID}, nil
}

// ErrConflict means the profile changed between reading and writing it.
var ErrConflict = errors.New("bluesky: profile changed while updating")

// PutProfile writes p back, failing with ErrConflict if it changed since
// it was read.
func (b *Bluesky) PutProfile(ctx context.Context, p Profile) error {
	_, did := b.Account()
	in := map[string]any{"repo": did, "collection": "app.bsky.actor.profile", "rkey": "self", "record": p.Value}
	if p.CID != "" {
		in["swapRecord"] = p.CID
	}
	err := b.call(ctx, http.MethodPost, "com.atproto.repo.putRecord", nil, in, nil)
	var xe *xrpcError
	if errors.As(err, &xe) && xe.Code == "InvalidSwap" {
		return ErrConflict
	}
	return err
}

// PostImage is an image attached to a post.
type PostImage struct {
	Blob   BlobRef
	Alt    string
	Width  int
	Height int
}

// Post publishes text with up to four images. A link in text becomes a
// link facet. It returns the post's at:// URI.
func (b *Bluesky) Post(ctx context.Context, text string, images []PostImage, now time.Time) (string, error) {
	_, did := b.Account()
	if did == "" {
		if err := b.Login(ctx); err != nil {
			return "", err
		}
		_, did = b.Account()
	}
	rec := map[string]any{
		"$type":     "app.bsky.feed.post",
		"text":      text,
		"createdAt": now.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if f := linkFacets(text); len(f) > 0 {
		rec["facets"] = f
	}
	if len(images) > 0 {
		var imgs []map[string]any
		for _, im := range images[:min(4, len(images))] {
			imgs = append(imgs, map[string]any{
				"image": im.Blob, "alt": im.Alt,
				"aspectRatio": map[string]int{"width": im.Width, "height": im.Height},
			})
		}
		rec["embed"] = map[string]any{"$type": "app.bsky.embed.images", "images": imgs}
	}
	var out struct {
		URI string `json:"uri"`
	}
	err := b.call(ctx, http.MethodPost, "com.atproto.repo.createRecord", nil,
		map[string]any{"repo": did, "collection": "app.bsky.feed.post", "record": rec}, &out)
	return out.URI, err
}

// linkFacets marks every http(s) URL in text as a link, by byte offsets.
func linkFacets(text string) []map[string]any {
	var out []map[string]any
	for i := 0; i < len(text); {
		j := strings.Index(text[i:], "http")
		if j < 0 {
			break
		}
		start := i + j
		rest := text[start:]
		if !strings.HasPrefix(rest, "https://") && !strings.HasPrefix(rest, "http://") {
			i = start + 4
			continue
		}
		end := start
		for end < len(text) && !strings.ContainsRune(" \t\n\r", rune(text[end])) {
			end++
		}
		for end > start && strings.ContainsRune(".,;:!?)", rune(text[end-1])) {
			end--
		}
		out = append(out, map[string]any{
			"index":    map[string]int{"byteStart": start, "byteEnd": end},
			"features": []map[string]string{{"$type": "app.bsky.richtext.facet#link", "uri": text[start:end]}},
		})
		i = end
	}
	return out
}

// PostURL is the bsky.app page for an at:// post URI.
func PostURL(uri, handle string) string {
	parts := strings.Split(strings.TrimPrefix(uri, "at://"), "/")
	if len(parts) != 3 {
		return ""
	}
	who := handle
	if who == "" {
		who = parts[0]
	}
	return "https://bsky.app/profile/" + who + "/post/" + parts[2]
}
