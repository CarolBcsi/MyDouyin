package plugin

import (
	"net/url"
	"slices"
	"strings"
)

// AuthSpec declares plugin-owned authentication behavior in manifest.json so
// plugins can enable built-in web sign-in, prefer embedded WebView QR login,
// configure warmup URLs, choose which cookies to clear or ignore as volatile,
// and allowlist OAuth popup hosts without editing Go host code. CookieDomains
// are the other sites its web sign-in may end on: 小红书 sends an account of
// the international edition to rednote.com (#1563).
type AuthSpec struct {
	WebSign         bool     `json:"webSign,omitempty"`
	PreferWebQR     bool     `json:"preferWebQR,omitempty"`
	LoginURL        string   `json:"loginUrl,omitempty"`
	WarmupURL       string   `json:"warmupUrl,omitempty"`
	CookieDomains   []string `json:"cookieDomains,omitempty"`
	ClearCookies    []string `json:"clearCookies,omitempty"`
	VolatileCookies []string `json:"volatileCookies,omitempty"`
	PopupHosts      []string `json:"popupHosts,omitempty"`
}

// EffectiveLoginURL returns Auth.LoginURL when set, falling back to Network.LoginURL.
func (m Manifest) EffectiveLoginURL() string {
	if m.Auth != nil {
		if u := strings.TrimSpace(m.Auth.LoginURL); u != "" {
			return u
		}
	}
	return strings.TrimSpace(m.Network.LoginURL)
}

// WebSignEnabled reports whether the plugin opts into built-in WebView sign-in
// cookie harvesting. When Auth is nil, preserves legacy fallback for synthetic
// "ins" manifests constructed without manifest.json.
func (m Manifest) WebSignEnabled() bool {
	if m.Auth != nil {
		return m.Auth.WebSign
	}
	return strings.EqualFold(strings.TrimSpace(m.ID), "ins")
}

// PreferWebQROnly reports whether a QR-capable plugin should default to and
// show only embedded WebView sign-in plus cookie import when WebView is
// available. When Auth is nil, preserves legacy fallback for LayoutFeed.
func (m Manifest) PreferWebQROnly() bool {
	if m.Auth != nil {
		return m.Auth.PreferWebQR
	}
	return strings.EqualFold(strings.TrimSpace(m.Layout), LayoutFeed)
}

// WebQRWarmupURL returns an optional warmup URL to load before navigating to
// the login URL in embedded WebView sign-in. When Auth is nil, preserves legacy
// fallback for zhihu.com / "zhihu" manifests.
func (m Manifest) WebQRWarmupURL(domain string) string {
	if m.Auth != nil {
		raw := strings.TrimSpace(m.Auth.WarmupURL)
		if raw == "" {
			return ""
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return ""
		}
		return raw
	}
	d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if d == "zhihu.com" || strings.EqualFold(strings.TrimSpace(m.ID), "zhihu") {
		login := strings.ToLower(m.EffectiveLoginURL())
		if login == "" || strings.Contains(login, "/signin") {
			return "https://www.zhihu.com/explore"
		}
	}
	return ""
}

// ShouldClearWebQRCookie reports whether a browser cookie should be deleted
// when clearing auth state on logout/relogin. When Auth is present and
// ClearCookies is non-empty, only listed cookies on the target domain are
// cleared; when ClearCookies is empty, all cookies on the target domain are
// cleared. When Auth is nil, preserves legacy zhihu device-trust preservation.
func (m Manifest) ShouldClearWebQRCookie(domain, cookieName, cookieDomain string) bool {
	domain = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
	host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cookieDomain)), ".")
	if domain != "" && host != "" && host != domain && !strings.HasSuffix(host, "."+domain) {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(cookieName))
	if m.Auth != nil {
		if len(m.Auth.ClearCookies) == 0 {
			return true
		}
		if name == "" {
			return false
		}
		return slices.ContainsFunc(m.Auth.ClearCookies, func(c string) bool {
			return strings.ToLower(strings.TrimSpace(c)) == name
		})
	}
	if domain == "zhihu.com" || strings.EqualFold(strings.TrimSpace(m.ID), "zhihu") {
		switch name {
		case "z_c0", "q_c1", "unlock_ticket", "gt_captcha_session":
			return true
		default:
			return false
		}
	}
	return true
}

// IsVolatileAuthCookie reports whether cookie name changes frequently without
// indicating a sign-in state change and should be excluded from WebSign cookie
// fingerprints. When Auth is nil, defaults to wd, dpr, rur.
func (m Manifest) IsVolatileAuthCookie(name string) bool {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return false
	}
	if m.Auth != nil {
		return slices.ContainsFunc(m.Auth.VolatileCookies, func(c string) bool {
			return strings.ToLower(strings.TrimSpace(c)) == want
		})
	}
	switch want {
	case "wd", "dpr", "rur":
		return true
	default:
		return false
	}
}

// ExtraPopupHosts returns normalized third-party OAuth popup host suffixes
// permitted during built-in WebSign. When Auth is nil, preserves the default
// OAuth provider hosts.
func (m Manifest) ExtraPopupHosts() []string {
	if m.Auth != nil {
		if len(m.Auth.PopupHosts) == 0 {
			return nil
		}
		out := make([]string, 0, len(m.Auth.PopupHosts))
		for _, h := range m.Auth.PopupHosts {
			h = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(h)), ".")
			if h != "" {
				out = append(out, h)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return []string{
		"facebook.com",
		"google.com",
		"googleusercontent.com",
		"apple.com",
	}
}
