package sdk

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/margbug01/opendy/sdk/model"
)

const selfProfilePath = "/aweme/v1/user/profile/self/"

var authCookieNames = map[string]bool{
	"sessionid":                   true,
	"sessionid_ss":                true,
	"sid_tt":                      true,
	"sid_guard":                   true,
	"uid_tt":                      true,
	"uid_tt_ss":                   true,
	"passport_csrf_token":         true,
	"passport_csrf_token_default": true,
	"odin_tt":                     true,
	"ttwid":                       true,
	"passport_fe_beating_status":  true,
	"store-region":                true,
	"store-region-src":            true,
}

// SetSession installs sess on the client and persists it if SessionStore is configured.
func (c *Client) SetSession(sess model.Session) error {
	cp := sess.Clone()
	if cp.UpdatedAt.IsZero() && !cp.Empty() {
		cp.UpdatedAt = c.now().UTC()
	}
	c.sessionMu.Lock()
	c.session = cp
	store := c.sessionStore
	c.sessionMu.Unlock()

	if store != nil {
		return store.Save(context.Background(), &cp)
	}
	return nil
}

// Session returns a copy of the currently active session.
func (c *Client) Session() model.Session {
	c.sessionMu.RLock()
	defer c.sessionMu.RUnlock()
	return c.session.Clone()
}

// ClearSession removes the active session from memory and SessionStore if configured.
func (c *Client) ClearSession() error {
	c.sessionMu.Lock()
	c.session = model.Session{}
	store := c.sessionStore
	c.sessionMu.Unlock()

	if store != nil {
		return store.Clear(context.Background())
	}
	return nil
}

// SessionFromCookies extracts recognized Douyin authentication cookies and an
// optional X-Tt-Token into a model.Session.
func SessionFromCookies(cookies map[string]string, xTtToken string) model.Session {
	filtered := make(map[string]string)
	for k, v := range cookies {
		name := strings.TrimSpace(k)
		if name == "" || v == "" {
			continue
		}
		if authCookieNames[name] {
			filtered[name] = strings.TrimSpace(v)
		}
	}
	return model.Session{
		Cookies:   filtered,
		XTtToken:  strings.TrimSpace(xTtToken),
		UpdatedAt: time.Now().UTC(),
	}
}

// ParseCookieHeader parses a semicolon-separated Cookie header string into a map.
func ParseCookieHeader(raw string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" {
			out[k] = v
		}
	}
	return out
}

// CheckSession verifies the active session against GET /aweme/v1/user/profile/self/.
// Returns ErrNeedLogin when no valid authenticated user is returned.
func (c *Client) CheckSession(ctx context.Context) (*model.AuthorProfile, error) {
	body, err := c.signedRequest(ctx, http.MethodGet, c.apiOrigin, selfProfilePath, nil, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, selfProfilePath); err != nil {
		return nil, err
	}
	prof, err := model.DecodeAuthorProfileJSON(body)
	if err != nil {
		return nil, err
	}
	if prof == nil || (prof.UID == "" && prof.SecUID == "") {
		return nil, ErrNeedLogin
	}
	return prof, nil
}
