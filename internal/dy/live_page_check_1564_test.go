package dy

import (
	"fmt"
	"testing"

	"github.com/MoeForge/moejs"
)

// #1564: the room page can sign once its scripts ran, seconds before the
// document is complete.
func TestLivePageCheck1564(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ host, path, state, bdms, want string }{
		{"live.douyin.com", "/123", "interactive", "{}", "ready"},
		{"live.douyin.com", "/123/", "complete", "{}", "ready"},
		{"live.douyin.com", "/123", "loading", "{}", "state=loading bdms=object host=live.douyin.com pathMatch=true"},
		{"live.douyin.com", "/123", "complete", "undefined", "state=complete bdms=undefined host=live.douyin.com pathMatch=true"},
		{"www.douyin.com", "/123", "complete", "{}", "state=complete bdms=object host=www.douyin.com pathMatch=true"},
		{"live.douyin.com", "/456", "complete", "{}", "state=complete bdms=object host=live.douyin.com pathMatch=false"},
	} {
		rt := moejs.NewRuntime(moejs.Options{})
		sc, err := moejs.CompileScript("check.js", fmt.Sprintf(`var window = {bdms: %s}, document = {readyState: %q},
location = {origin: "https://%s", hostname: %q, pathname: %q};
(() => { %s })()`, tc.bdms, tc.state, tc.host, tc.host, tc.path, LivePageCheck("123")))
		if err != nil {
			t.Fatal(err)
		}
		v, err := rt.RunScript(sc)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		if err := rt.Unmarshal(v, &got); err != nil || got != tc.want {
			t.Errorf("%+v: %q %v", tc, got, err)
		}
	}
}
