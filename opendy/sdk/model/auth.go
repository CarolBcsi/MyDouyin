package model

import (
	"maps"
	"sort"
	"strings"
	"time"
)

// Profile holds the locally generated identifiers and server-assigned
// device/install IDs for an anonymous Douyin App installation.
type Profile struct {
	CDID           string    `json:"cdid"`
	OpenUDID       string    `json:"openudid"`
	ClientUDID     string    `json:"clientudid"`
	OAID           string    `json:"oaid"`
	ReqID          string    `json:"req_id"`
	DeviceID       string    `json:"device_id,omitempty"`
	InstallID      string    `json:"install_id,omitempty"`
	DeviceToken    string    `json:"device_token,omitempty"`
	KlinkEGDI      string    `json:"klink_egdi,omitempty"`
	TTReq          string    `json:"ttreq,omitempty"`
	StoreRegion    string    `json:"store_region,omitempty"`
	StoreRegionSrc string    `json:"store_region_src,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	Device         *Device   `json:"device,omitempty"`
}

// Registered reports whether this profile has valid server-assigned IDs.
func (p *Profile) Registered() bool {
	return p != nil &&
		p.DeviceID != "" && p.DeviceID != "0" &&
		p.InstallID != "" && p.InstallID != "0"
}

// Clone returns a deep copy of p.
func (p *Profile) Clone() *Profile {
	if p == nil {
		return nil
	}
	cp := *p
	if p.Device != nil {
		d := *p.Device
		cp.Device = &d
	}
	return &cp
}

// Session carries optional authenticated user credentials attached to App API calls.
type Session struct {
	Cookies   map[string]string `json:"cookies,omitempty"`
	XTtToken  string            `json:"x_tt_token,omitempty"`
	UID       string            `json:"uid,omitempty"`
	SecUID    string            `json:"sec_uid,omitempty"`
	UpdatedAt time.Time         `json:"updated_at,omitempty"`
}

// Empty reports whether the session holds neither cookies nor an X-Tt-Token.
func (s Session) Empty() bool {
	return len(s.Cookies) == 0 && strings.TrimSpace(s.XTtToken) == ""
}

// Clone returns a deep copy of s.
func (s Session) Clone() Session {
	cp := s
	if s.Cookies != nil {
		cp.Cookies = maps.Clone(s.Cookies)
	}
	return cp
}

// CookieHeader encodes the session cookies in deterministic key order.
func (s Session) CookieHeader() string {
	if len(s.Cookies) == 0 {
		return ""
	}
	keys := make([]string, 0, len(s.Cookies))
	for k := range s.Cookies {
		if k != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+s.Cookies[k])
	}
	return strings.Join(parts, "; ")
}
