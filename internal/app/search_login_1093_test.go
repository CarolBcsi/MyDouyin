package app

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/dy"
)

// A search Douyin answers "not signed in" offers the login, and runs again
// once the user has signed in. One refused further down keeps what it found (#1093).
func TestSearchOffersLoginAndRunsAgain(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	search := func() ([]dy.Video, error) {
		if calls.Add(1) == 1 {
			return nil, dy.ErrNeedLogin
		}
		return []dy.Video{{ID: "v", Desc: "足球集锦"}}, nil
	}
	p := &page{title: "搜索：足球", grid: true, next: search, restart: func() dy.Pager[dy.Video] { return search }}
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 32), signedIn: true})
	opened := 0
	a.web.a, a.web.openFn = a, func(string) error { opened++; return errors.New("no window in a test") }
	settle := func() {
		t.Helper()
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("the search did not settle")
		}
	}

	tt := newTester(a)
	tt.Frame()
	settle()
	tt.Frame()
	if err := tt.Click("登录抖音"); err != nil {
		t.Fatal(err)
	}
	if opened != 1 {
		t.Fatalf("the login opened %d times", opened)
	}

	a.resumeSignedOutPages()
	settle()
	tt.Frame()
	if len(p.list) != 1 || p.needsLogin() {
		t.Fatalf("after the login: %d found, msg %q", len(p.list), p.msg)
	}
	if tt.HasText("登录抖音") {
		t.Fatal("the login is still offered")
	}

	p.msg, p.done = dy.ErrNeedLogin.Error(), false
	a.resumeSignedOutPages()
	if len(p.list) != 1 || p.needsLogin() {
		t.Fatalf("resumed further down: %d found, msg %q", len(p.list), p.msg)
	}
}
