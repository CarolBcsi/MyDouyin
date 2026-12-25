package core

import (
	"net/http"
	"slices"
	"testing"
)

// 网盘 leaves MyTV's tabs while hidden and comes back as it was (#1152); a
// drive stays in 片源 either way.
func TestTVBoxDiskTabFollowsTheSetting(t *testing.T) {
	c := startCore(t, Config{})
	ids := func() []string {
		t.Helper()
		var out struct {
			Channels []ChannelTab `json:"channels"`
			All      []ChannelTab `json:"all"`
		}
		if code := call(t, c, "GET", "/api/v1/modes/tvbox/channels", nil, &out); code != http.StatusOK {
			t.Fatalf("channels: HTTP %d", code)
		}
		if !slices.Equal(out.All, tvboxChannels) {
			t.Fatalf("设置 is offered %v", out.All)
		}
		var ids []string
		for _, ch := range out.Channels {
			ids = append(ids, ch.ID)
		}
		return ids
	}
	all := []string{"discover", "library", "disk", "live", "sources"}
	if got := ids(); !slices.Equal(got, all) {
		t.Fatalf("shown by default: %v", got)
	}
	var s Settings
	if code := call(t, c, "PUT", "/api/v1/settings", map[string]any{"hideTvboxDisk": true}, &s); code != http.StatusOK || !s.HideTVBoxDisk {
		t.Fatalf("hide: %d %+v", code, s.HideTVBoxDisk)
	}
	if got := ids(); !slices.Equal(got, []string{"discover", "library", "live", "sources"}) {
		t.Fatalf("hidden: %v", got)
	}
	// A client that saves settings without the field leaves it as it is.
	call(t, c, "PUT", "/api/v1/settings", map[string]any{"autoNext": true}, nil)
	if slices.Contains(ids(), "disk") {
		t.Fatal("a patch without hideTvboxDisk brought 网盘 back")
	}
	call(t, c, "PUT", "/api/v1/settings", map[string]any{"hideTvboxDisk": false}, nil)
	if got := ids(); !slices.Equal(got, all) {
		t.Fatalf("shown again: %v", got)
	}
}
