package model

import (
	"fmt"
	"strings"
)

// Device describes the Android handset emulated for anonymous device registration
// and subsequent App API requests.
type Device struct {
	Brand      string `json:"brand"`
	Model      string `json:"model"`
	OSVersion  string `json:"os_version"`
	OSAPI      int    `json:"os_api"`
	Build      string `json:"build"`
	Resolution string `json:"resolution"`
	DPI        int    `json:"dpi"`
	Channel    string `json:"channel"`
}

// DefaultDevice is a Xiaomi 14 running Android 14 (API 34) on the Douyin
// wandoujia_1128_64 distribution channel.
var DefaultDevice = Device{
	Brand:      "Xiaomi",
	Model:      "23127PN0CC",
	OSVersion:  "14",
	OSAPI:      34,
	Build:      "UKQ1.230804.001",
	Resolution: "1200*2670",
	DPI:        460,
	Channel:    "wandoujia_1128_64",
}

// OrDefault returns d with any zero-valued fields populated from DefaultDevice.
func (d Device) OrDefault() Device {
	def := DefaultDevice
	if d.Brand == "" {
		d.Brand = def.Brand
	}
	if d.Model == "" {
		d.Model = def.Model
	}
	if d.OSVersion == "" {
		d.OSVersion = def.OSVersion
	}
	if d.OSAPI == 0 {
		d.OSAPI = def.OSAPI
	}
	if d.Build == "" {
		d.Build = def.Build
	}
	if d.Resolution == "" {
		d.Resolution = def.Resolution
	}
	if d.DPI == 0 {
		d.DPI = def.DPI
	}
	if d.Channel == "" {
		d.Channel = def.Channel
	}
	return d
}

// Validate rejects values that would corrupt User-Agent headers or query strings.
func (d Device) Validate() error {
	for name, v := range map[string]string{
		"brand":      d.Brand,
		"model":      d.Model,
		"os_version": d.OSVersion,
		"build":      d.Build,
		"resolution": d.Resolution,
		"channel":    d.Channel,
	} {
		if len(v) > 64 || strings.ContainsAny(v, ";()\r\n\t") {
			return fmt.Errorf("device %s %q is not usable", name, v)
		}
	}
	if d.OSAPI < 0 || d.DPI < 0 {
		return fmt.Errorf("device os_api and dpi must be non-negative")
	}
	if d.Resolution != "" {
		w, h, ok := strings.Cut(d.Resolution, "*")
		if !ok || !digitsOnly(w) || !digitsOnly(h) {
			return fmt.Errorf("device resolution %q is not width*height", d.Resolution)
		}
	}
	return nil
}

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
