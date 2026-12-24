package tvbox

import "testing"

func TestNetdiskLine(t *testing.T) {
	for flag, want := range map[string]bool{
		"夸父#1": true, "夸克原画": true, "UC": true, "115": true, "阿里云盘": true, "quark4K": true,
		"线路115": false, "success": false, "ffm3u8": false, "量子": false, "": false,
	} {
		if NetdiskLine(flag) != want {
			t.Errorf("NetdiskLine(%q) = %v", flag, !want)
		}
	}
}
