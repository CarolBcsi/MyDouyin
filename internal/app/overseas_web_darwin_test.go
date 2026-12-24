package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestOverseasWebKit(t *testing.T) {
	if testing.Short() {
		t.Skip("launches a native WKWebView")
	}
	t.Parallel()
	if os.Getenv("MYDOUYIN_WEBKIT_TEST_DIR") == "" {
		// App.Run needs the main thread. Give WebKit and TikTok a fresh home.
		dir := t.TempDir()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOverseasWebKit$", "-test.v")
		cmd.Env = append(os.Environ(), "HOME="+dir, "CFFIXED_USER_HOME="+dir, "MYDOUYIN_WEBKIT_TEST_DIR="+dir)
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	hits := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Errorf("unexpected proxy method %s", r.Method)
		}
		select {
		case hits <- r.Host:
		default:
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	a := &app{yt: &ytApp{}}
	a.ttWeb.a = a
	ck := mygo.Cookie{Name: "SAPISID", Domain: ".youtube.com", Value: "initial", Path: "/", Secure: true, HTTPOnly: true}
	if err := mygo.Cookies.Set(ck); err != nil {
		t.Fatal(err)
	}
	var err error
	mygo.RunOnMain(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{Hidden: true, Content: ui.View(func(*ui.Context) {})})
		if err = a.ttWeb.open("about:blank"); err != nil {
			return
		}
		old := a.ttWeb.v
		if err = a.applyProxySetting(srv.URL); err == nil {
			if !old.IsDestroyed() {
				t.Error("default view still alive")
			}
			err = a.ttWeb.open("https://probe.invalid/")
		}
	})
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("WKWebView session proxies require macOS 14")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer a.overseas.bridge.close()
	wait := func(host string) {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case got := <-hits:
				if got == host {
					t.Log("observed CONNECT", host)
					return
				}
			case <-timer.C:
				t.Fatalf("no CONNECT for %s at configured proxy", host)
			}
		}
	}
	wait("probe.invalid:443")
	mygo.RunOnMain(func() { a.ytOpenVerify(&ytPlayer{}) })
	wait("accounts.google.com:443")
	if a.ytWebSignIn() != "SAPISID=initial" {
		t.Fatal("WebKit did not import the default cookie")
	}
	s := a.overseas.session
	ck.Value = "verified"
	if err := s.Cookies.Set(ck); err != nil || a.ytWebSignIn() != "SAPISID=verified" {
		t.Fatal("verification cookie not read from active WebKit store", err)
	}
	mygo.RunOnMain(func() {
		tt, yt := a.ttWeb.v, a.yt.verify
		err = a.applyProxySetting(strings.Replace(srv.URL, "127.0.0.1", "localhost", 1))
		if !tt.IsDestroyed() || !yt.IsDestroyed() {
			t.Error("old views still alive")
		}
		if err == nil {
			err = a.ttWeb.open(tiktokLoginURL)
		}
	})
	if err != nil || a.overseas.session != s {
		t.Fatal("failed to reuse the proxy session", err)
	}
	wait("www.tiktok.com:443")
	mygo.RunOnMain(func() {
		tt := a.ttWeb.v
		err = a.applyProxySetting("")
		if !tt.IsDestroyed() {
			t.Error("proxy view still alive")
		}
	})
	if err != nil || a.ytWebSignIn() != "SAPISID=verified" {
		t.Fatal("verification cookie missing after restoring the default session", err)
	}
}
