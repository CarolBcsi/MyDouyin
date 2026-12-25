package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"douyin/internal/plugin"
)

// #1563: 网页扫码 of an account of the international edition ends on
// rednote.com. xiaohongshu.com still holds the visitor's session, refused
// before; the one on rednote.com signs the plugin in, told whose it is.
func TestPluginWebSignInEndsOnRedNote1563(t *testing.T) {
	env := newPluginTestEnv(t)
	a := env.a
	b, ok := plugin.BuiltinBundle("xhs")
	if !ok {
		t.Fatal("missing XHS seed")
	}
	reg := a.ensurePluginRegistry()
	if _, err := reg.Install(b); err != nil {
		t.Fatal(err)
	}
	inst, err := reg.NewInstance("xhs", plugin.RuntimeConfig{ProfileDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	m := inst.Manifest() // the shipped one: its auth.cookieDomains names rednote.com
	_ = inst.Close()
	fake := &xhsWebQRPlugin{BaseInstance: plugin.BaseInstance{M: m}}
	p := newPluginApp("xhs", m, fake, nil, "")
	a.plugins = map[string]*pluginApp{"xhs": p}
	p.authOpen, p.authByWeb = true, true

	origRead := pluginReadWebCookiesFn
	t.Cleanup(func() { pluginReadWebCookiesFn = origRead })
	pluginReadWebCookiesFn = func(_ *mygo.Session, _ []string, domain string) ([]mygo.Cookie, error) {
		return []mygo.Cookie{{Name: "web_session", Value: map[string]string{"xiaohongshu.com": "visitor", "rednote.com": "member"}[domain], Domain: "." + domain}}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	live := func() bool { return ctx.Err() == nil && p.authOpen }
	a.pluginStartWebCookieWatcher(ctx, p, mygo.NewEphemeralSession(), p.qr.webGen, live, func(fn func()) {
		a.post(func() {
			if live() {
				fn()
			}
		})
	})
	drainPostedUntil(t, a, 5*time.Second, func() bool { return !p.authOpen && p.authInfo.SignedIn })
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !strings.Contains(fake.lastCookie, "web_session=member") || !strings.Contains(fake.lastCookie, `"https://www.rednote.com/"`) {
		t.Fatalf("imported %q, want rednote.com's session with its site", fake.lastCookie)
	}
}
