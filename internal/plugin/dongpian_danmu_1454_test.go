package plugin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// danmuSource1454 is a danmu_api server and the 懂片帝 site in one.
type danmuSource1454 struct {
	*httptest.Server
	search   string // the answer to search/episodes
	comments map[string]string
	queries  []string
}

func newDanmuSource1454(t *testing.T) *danmuSource1454 {
	s := &danmuSource1454{comments: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/v1/danmuku/episodes/ep_3/source":
			_, _ = fmt.Fprintf(w, `{"status":"ready","manifestUrl":%q}`, s.URL+"/cdn/builtin.json")
		case p == "/cdn/builtin.json":
			_, _ = io.WriteString(w, `{"items":[[1, 1, "#FFFFFF", "u", "内置弹幕"]]}`)
		case p == "/TOKEN/api/v2/search/episodes":
			s.queries = append(s.queries, r.URL.Query().Get("anime")+"|"+r.URL.Query().Get("episode"))
			if s.search == "" {
				http.Error(w, "down", http.StatusBadGateway)
				return
			}
			_, _ = io.WriteString(w, s.search)
		case strings.HasPrefix(p, "/TOKEN/api/v2/comment/"):
			if r.URL.Query().Get("withRelated") != "true" {
				t.Errorf("comment query = %q", r.URL.RawQuery)
			}
			body, ok := s.comments[strings.TrimPrefix(p, "/TOKEN/api/v2/comment/")]
			if !ok {
				http.Error(w, "no such episode", http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, body)
		case strings.HasPrefix(p, "/files/"):
			_, _ = io.WriteString(w, s.comments[p])
		case p == "/hang.xml":
			<-r.Context().Done()
		case p == "/metadata.xml":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func setDanmuSource1454(t *testing.T, inst Instance, v string) {
	t.Helper()
	res, err := inst.(Configurable).CallAction(context.Background(), "set_danmu_api", map[string]string{"value": v})
	if err != nil {
		t.Fatalf("set_danmu_api(%q): %v", v, err)
	}
	if !res.Reload || res.Schema == nil {
		t.Fatalf("set_danmu_api(%q) = %+v, want a reload and the new form", v, res)
	}
}

func danmakuTexts1454(t *testing.T, inst Instance, req DanmakuRequest) string {
	t.Helper()
	req.EpisodeID = "ep_3"
	items, err := inst.Danmaku(context.Background(), req)
	if err != nil {
		t.Fatalf("Danmaku: %v", err)
	}
	var out []string
	for _, it := range items {
		out = append(out, fmt.Sprintf("%s@%v/%d/%06X", it.Text, it.TimeMs, it.Mode, it.Color))
	}
	return strings.Join(out, " ")
}

const builtin1454 = "内置弹幕@1000/1/FFFFFF"

func TestDongpianDanmuSourceSetting1454(t *testing.T) {
	t.Parallel()
	inst := newTestDongpianInstance(t, "https://www.dongpian.ai", t.TempDir())
	if !inst.Manifest().HasCapability(CapSettings) {
		t.Fatal("no settings capability: the apps would not show 插件设置")
	}
	cfg := inst.(Configurable)
	for raw, want := range map[string]string{
		"192.168.1.10:9321/TOKEN/":           "http://192.168.1.10:9321/TOKEN",
		"https://dm.example.com/T/api/v2/":   "https://dm.example.com/T",
		"https://comment.bilibili.com/1.xml": "https://comment.bilibili.com/1.xml",
		"  ":                                 "",
	} {
		setDanmuSource1454(t, inst, raw)
		schema, err := cfg.SettingsSchema(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got := schema.Sections[0].Fields[0]; got.Kind != SettingKindText || got.Value != want {
			t.Errorf("source %q is kept as %q, want %q", raw, got.Value, want)
		}
	}
	for _, bad := range []string{"ftp://x/1.xml", "http://user:pw@x.com", "http://"} {
		if _, err := cfg.CallAction(context.Background(), "set_danmu_api", map[string]string{"value": bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestDongpianDanmuAPIMatch1454(t *testing.T) {
	t.Parallel()
	s := newDanmuSource1454(t)
	inst := newTestDongpianInstance(t, s.URL, t.TempDir())
	setDanmuSource1454(t, inst, s.URL+"/TOKEN")

	anime := func(title, kind, eps string) string {
		return fmt.Sprintf(`{"animeTitle":%q,"type":%q,"episodes":[%s]}`, title, kind, eps)
	}
	ep := func(id int, title string) string { return fmt.Sprintf(`{"episodeId":%d,"episodeTitle":%q}`, id, title) }
	answer := func(animes ...string) string { return `{"animes":[` + strings.Join(animes, ",") + `]}` }
	comment := func(text string) string {
		return `{"count":2,"comments":[{"cid":2,"p":"9.5,5,255,[qq]","m":"` + text + `二"},{"cid":1,"p":"1.5,1,16711680,[qq]","m":"` + text + `"}]}`
	}
	s.comments = map[string]string{"1": comment("错"), "2": comment("对"), "3": `{"comments":[]}`}
	const right = "对@1500/1/FF0000 对二@9500/5/0000FF"
	series := DanmakuRequest{Title: "庆余年", ContentKind: "series", EpisodeNumber: 3}

	for _, tc := range []struct {
		name   string
		req    DanmakuRequest
		search string
		want   string
		query  string
	}{
		{"others of the same name are passed over", series, answer(
			anime("庆余年之帝王业(2022)【电视剧】from qq", "tvseries", ep(1, "【qq】 第3集")),
			anime("庆余年 第二季(2024)【电视剧】from qq", "tvseries", ep(1, "【qq】 第3集")),
			anime("庆余年(2019)【电影】from qq", "电影", ep(1, "【qq】 正片")),
			anime("庆余年(2019)【电视剧】from qq", "tvseries", ep(1, "【qq】 第13集")+","+ep(2, "【qq】 第3集")),
		), right, "庆余年|3"},
		{"the season is read in either form", DanmakuRequest{Title: "庆余年 第二季", EpisodeNumber: 3}, answer(
			anime("庆余年", "tvseries", ep(1, "第3集")), anime("庆余年2", "tvseries", ep(2, "S02E03")),
		), right, "庆余年 第二季|3"},
		{"a title in brackets", DanmakuRequest{Title: "我推的孩子", EpisodeNumber: 3}, answer(
			anime("【我推的孩子】(2023)【动漫】from bilibili", "tvseries", ep(2, "第3话 标题")),
		), right, "我推的孩子|3"},
		{"a movie", DanmakuRequest{Title: "流浪地球2", ContentKind: "movie", EpisodeNumber: 1}, answer(
			anime("流浪地球(2019)【电影】from qq", "电影", ep(1, "正片")), anime("流浪地球2(2023)【电影】from qq", "电影", ep(2, "正片")),
		), right, "流浪地球2|movie"},
		{"an empty or failing match gives way to the next", series, answer(
			anime("庆余年", "tvseries", ep(3, "第3集")), anime("庆余年", "tvseries", ep(404, "第3集")), anime("庆余年", "tvseries", ep(2, "第3集")),
		), right, "庆余年|3"},
		{"no danmaku there", series, answer(anime("庆余年", "tvseries", ep(3, "第3集"))), builtin1454, "庆余年|3"},
		{"no such episode", series, answer(anime("庆余年", "tvseries", ep(1, "第1集")+","+ep(1, "第2集"))), builtin1454, "庆余年|3"},
		{"no such work", series, answer(anime("庆余年 第二季", "tvseries", ep(1, "第3集"))), builtin1454, "庆余年|3"},
		{"the server is down", series, "", builtin1454, "庆余年|3"},
		{"the server answers with a page", series, "<html></html>", builtin1454, "庆余年|3"},
	} {
		s.search, s.queries = tc.search, nil
		if got := danmakuTexts1454(t, inst, tc.req); got != tc.want {
			t.Errorf("%s: danmaku = %q, want %q", tc.name, got, tc.want)
		}
		if got := strings.Join(s.queries, ","); got != tc.query {
			t.Errorf("%s: searched %q, want %q", tc.name, got, tc.query)
		}
	}

	setDanmuSource1454(t, inst, "")
	s.queries = nil
	if got := danmakuTexts1454(t, inst, series); got != builtin1454 || len(s.queries) != 0 {
		t.Errorf("with no source: danmaku = %q after %d searches", got, len(s.queries))
	}
}

func TestDongpianDanmuFile1454(t *testing.T) {
	t.Parallel()
	s := newDanmuSource1454(t)
	inst := newTestDongpianInstance(t, s.URL, t.TempDir())
	s.comments = map[string]string{
		"/files/bili.xml": "\uFEFF" + `<?xml version="1.0" encoding="UTF-8"?><i><chatid>1</chatid>` +
			`<d p="2.5,4,25,65280,1751533608,0,abc,1,10">A&amp;B &lt;3 &#x4F60;</d><d p="1,1,25,16777215,1,0,a,2">一</d>` +
			`<d p="3,7,25,16777215,1,0,a,3">[0,0,"1-1",4,"定位"]</d></i>`,
		"/files/dandan.xml":  `<i><d user="x" p='1.5,5,255,u1'>弹弹</d></i>`,
		"/files/dandan.json": `{"comments":[{"p":"1.5,1,255,u1","m":"弹弹"}]}`,
		"/files/list.json":   `[{"time":2,"text":"列表","color":"#00FF00","mode":1}]`,
	}
	for path, want := range map[string]string{
		"/files/bili.xml":       "一@1000/1/FFFFFF A&B <3 你@2500/4/00FF00",
		"/files/bili.xml?oid=1": "一@1000/1/FFFFFF A&B <3 你@2500/4/00FF00",
		"/files/dandan.xml":     "弹弹@1500/5/0000FF",
		"/files/dandan.json":    "弹弹@1500/1/0000FF",
		"/files/list.json":      "列表@2000/1/00FF00",
		"/files/missing.xml":    builtin1454,
		"/metadata.xml":         builtin1454,
	} {
		setDanmuSource1454(t, inst, s.URL+path)
		if got := danmakuTexts1454(t, inst, DanmakuRequest{}); got != want {
			t.Errorf("%s: danmaku = %q, want %q", path, got, want)
		}
	}
}

// danmu_api sends an episode's danmaku without limit. More than a plugin's
// memory holds at once broke off the hook, the site's danmaku with it.
func TestDongpianDanmuManyComments1454(t *testing.T) {
	t.Parallel()
	const n = 60000
	s := newDanmuSource1454(t)
	inst := newTestDongpianInstance(t, s.URL, t.TempDir())
	var js, xml strings.Builder
	for i := range n {
		fmt.Fprintf(&js, `%s{"cid":%d,"p":"%d.5,1,16777215,[qq]","m":"第 {%d} 条 \"弹幕\""}`, map[bool]string{true: ","}[i > 0], i, i/10, i)
		fmt.Fprintf(&xml, `<d p="%d.5,1,25,16777215,1,0,a,%d">第 {%d} 条 &quot;弹幕&quot;</d>`, i/10, i, i)
	}
	s.comments["/files/a.json"] = `{"count":60000,"comments":[` + js.String() + `]}`
	s.comments["/files/a.xml"] = `<i>` + xml.String() + `</i>`
	for path := range s.comments {
		setDanmuSource1454(t, inst, s.URL+path)
		items, err := inst.Danmaku(context.Background(), DanmakuRequest{EpisodeID: "ep_3"})
		if err != nil || len(items) != n || items[n-1].Text != `第 {59999} 条 "弹幕"` {
			t.Errorf("%s: %d danmaku, %v", path, len(items), err)
		}
	}
}

// A source that never answers must leave the site's danmaku time to load
// before the apps give up at 45 s.
func TestDongpianDanmuSourceHangs1454(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the source's 20 s")
	}
	t.Parallel()
	s := newDanmuSource1454(t)
	inst := newTestDongpianInstance(t, s.URL, t.TempDir())
	setDanmuSource1454(t, inst, s.URL+"/hang.xml")
	start := time.Now()
	if got := danmakuTexts1454(t, inst, DanmakuRequest{}); got != builtin1454 {
		t.Errorf("danmaku = %q", got)
	}
	if d := time.Since(start); d > 25*time.Second {
		t.Errorf("fell back after %v", d)
	}
}

func TestPluginFetchBlocksMetadataAddress1454(t *testing.T) {
	t.Parallel()
	h, err := newPluginNetHost(Manifest{ID: "x", Network: NetworkPolicy{AllowedHosts: []string{"*"}}}, RuntimeConfig{Direct: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, u := range []string{"http://169.254.169.254/latest", "http://[fd00:ec2::254]/", "http://100.100.100.200/"} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if resp, err := h.client.Do(req); err == nil || !strings.Contains(err.Error(), "is blocked") {
			if resp != nil {
				resp.Body.Close()
			}
			t.Errorf("GET %s: err = %v, want it blocked", u, err)
		}
	}
}
