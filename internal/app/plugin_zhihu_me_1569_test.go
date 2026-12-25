package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

// Clicking 主页 in the built-in Zhihu's sidebar asks a guest to sign in, and
// shows a user who they are, what they voted up and their 收藏夹 (#1569).
func TestZhihuMyPageShowsLikesAndFolders1569(t *testing.T) {
	const quiet = 10 // pages of the timeline before one with a vote
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/me":
			fmt.Fprint(w, `{"id":"u1","url_token":"alice","name":"测试员"}`)
		case "/api/v4/members/alice":
			fmt.Fprint(w, `{"id":"u1","url_token":"alice","name":"测试员","headline":"爱看回答的人"}`)
		case "/api/v3/moments/alice/activities":
			at, _ := strconv.Atoi(r.URL.Query().Get("after_id"))
			verb, title := "QUESTION_FOLLOW", "只是关注的问题"
			if at == quiet {
				verb, title = "ANSWER_VOTE_UP", "赞同过的问题"
			}
			fmt.Fprintf(w, `{"data":[{"verb":%q,"target":{"id":%d,"type":"answer","excerpt":"摘要","content":"<p>赞同过的正文</p>","question":{"id":9,"title":%q},"author":{"name":"答主甲"}}}],"paging":{"is_end":%t,"next":"https://www.zhihu.com/api/v3/moments/alice/activities?after_id=%d"}}`,
				verb, 100+at, title, at == quiet, at+1)
		case "/api/v4/members/alice/favlists":
			fmt.Fprint(w, `{"data":[{"id":77,"title":"读过的好文","item_count":1}],"paging":{"is_end":true}}`)
		case "/api/v4/collections/77/items":
			fmt.Fprint(w, `{"data":[{"content":{"id":300,"type":"answer","excerpt":"摘要","content":"<p>收藏的正文</p>","question":{"id":8,"title":"收藏过的问题"},"author":{"name":"答主乙"}}}],"paging":{"is_end":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu") })
	bundle, _ := plugin.BuiltinBundle("zhihu")
	if _, err := env.a.applyInstalledBundle(bundle); err != nil {
		t.Fatal(err)
	}
	p := env.a.ensurePlugin("zhihu")
	if err := p.inst.Reconfigure(plugin.RuntimeConfig{BaseURL: srv.URL, ProfileDir: t.TempDir(), Direct: true}); err != nil {
		t.Fatal(err)
	}
	click := func(name string) {
		t.Helper()
		clearToasts(env.tt)
		if err := env.tt.Click(name); err != nil {
			t.Fatalf("click %s: %v; texts %q", name, err, env.tt.Texts())
		}
	}
	env.tt.SetSize(1400, 900)
	env.a.switchMode(pluginMode("zhihu"))
	env.wait(t, "the sidebar", func() bool { return p.authChecked && !p.authLoading && env.tt.HasText("主页") })

	click("主页")
	env.wait(t, "a guest asked to sign in", func() bool { return env.tt.HasText("需要登录知乎账号才能查看该频道内容") })

	env.a.pluginImportCookieFor(p, "z_c0=tok; d_c0=dc0")
	env.wait(t, "the user and what they voted up", func() bool {
		return env.tt.HasText("爱看回答的人") && env.tt.HasText("赞同过的问题") && env.tt.HasText("赞同过的正文")
	})
	if env.tt.HasText("只是关注的问题") {
		t.Errorf("赞同 shows something only followed: %q", env.tt.Texts())
	}

	click("收藏")
	env.wait(t, "the folders", func() bool { return env.tt.HasText("读过的好文") && !env.tt.HasText("赞同过的问题") })
	click("进入收藏夹 ›")
	env.wait(t, "the folder's answers", func() bool { return env.tt.HasText("收藏过的问题") && env.tt.HasText("收藏的正文") })
}
