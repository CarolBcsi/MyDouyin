package dy

import "testing"

// #1525: a conversation's 免打扰 is its setting's push_status (30), or the
// older mute (6) while that is unset, as the web client reads them.
func TestChatDecodesMuted1525(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		setting pb
		want    bool
	}{
		{"none", pb(nil).uint(5, 9), false},
		{"mute off", pb(nil).uint(6, 0), false},
		{"mute on", pb(nil).uint(5, 9).uint(6, 1).uint(7, 1), true},
		{"pushes disabled", pb(nil).uint(30, 2), true},
		{"pushes allowed since", pb(nil).uint(6, 1).uint(30, 1), false},
		{"pushes allowed in part", pb(nil).uint(6, 1).uint(30, 3), false},
		{"pinned only", pb(nil).uint(7, 1), false},
	} {
		ch, err := chat(pb(nil).bytes(1, pb(nil).str(1, "c1").bytes(51, tc.setting)), "me")
		if err != nil || ch.Muted != tc.want {
			t.Errorf("%s: muted = %v, %v, want %v", tc.name, ch.Muted, err, tc.want)
		}
	}
}
