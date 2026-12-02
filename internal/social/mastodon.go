package social

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Mastodon is an access token for one account on a server that speaks the
// Mastodon API (Mastodon, GoToSocial, Akkoma, Pleroma …).
type Mastodon struct {
	HTTP     *http.Client
	Instance string // "https://mastodon.social"
	Token    string
}

// Field is a profile metadata field.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Account is what the profile updater needs from verify_credentials.
type Account struct {
	Acct     string
	URL      string
	Note     string  // the bio as the owner typed it (source.note), not rendered HTML
	Fields   []Field // as the owner typed them (source.fields), not rendered HTML
	MaxField int     // how many fields the server allows; 4 when it doesn't say
}

// ErrToken means the server refused the token.
var ErrToken = errors.New("fediverse: access token refused")

// NormalizeInstance turns "mastodon.social" or a profile URL into
// "https://mastodon.social".
func NormalizeInstance(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("server address is empty")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("%q is not a server address", s)
	}
	return u.Scheme + "://" + u.Host, nil
}

func (m *Mastodon) client() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (m *Mastodon) do(ctx context.Context, method, path string, form url.Values, out any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(m.Instance, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.Token)
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := m.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return ErrToken
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error != "" {
			return fmt.Errorf("fediverse: %s", e.Error)
		}
		return fmt.Errorf("fediverse: HTTP %d", res.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

type accountJSON struct {
	Acct   string  `json:"acct"`
	URL    string  `json:"url"`
	Fields []Field `json:"fields"`
	Source struct {
		Note   string  `json:"note"`
		Fields []Field `json:"fields"`
	} `json:"source"`
}

func (a accountJSON) account() Account {
	out := Account{Acct: a.Acct, URL: a.URL, Note: a.Source.Note, Fields: a.Source.Fields, MaxField: 4}
	if out.Fields == nil {
		out.Fields = []Field{}
	}
	return out
}

// Verify reads the signed-in account, with how many profile fields the
// server allows.
func (m *Mastodon) Verify(ctx context.Context) (Account, error) {
	var a accountJSON
	if err := m.do(ctx, http.MethodGet, "/api/v1/accounts/verify_credentials", nil, &a); err != nil {
		return Account{}, err
	}
	out := a.account()
	var inst struct {
		Configuration struct {
			Accounts struct {
				MaxProfileFields int `json:"max_profile_fields"`
			} `json:"accounts"`
		} `json:"configuration"`
	}
	if m.do(ctx, http.MethodGet, "/api/v2/instance", nil, &inst) == nil && inst.Configuration.Accounts.MaxProfileFields > 0 {
		out.MaxField = inst.Configuration.Accounts.MaxProfileFields
	}
	return out, nil
}

// SetFields replaces the profile's fields with fields. before is how many
// there were, so emptied slots are sent and the server drops them.
func (m *Mastodon) SetFields(ctx context.Context, fields []Field, before int) error {
	form := url.Values{}
	n := max(len(fields), before)
	for i := 0; i < n; i++ {
		var f Field
		if i < len(fields) {
			f = fields[i]
		}
		k := "fields_attributes[" + strconv.Itoa(i) + "]"
		form.Set(k+"[name]", f.Name)
		form.Set(k+"[value]", f.Value)
	}
	if n == 0 {
		return nil
	}
	return m.do(ctx, http.MethodPatch, "/api/v1/accounts/update_credentials", form, nil)
}

// SetNote replaces the bio.
func (m *Mastodon) SetNote(ctx context.Context, note string) error {
	return m.do(ctx, http.MethodPatch, "/api/v1/accounts/update_credentials", url.Values{"note": {note}}, nil)
}
