package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"douyin/internal/fq"
)

// #1524: under 全部 each source's books show as it answers, a slow or failing
// one holding none of them back. The next page asks only the sources with
// more, and a new search drops the requests of the one before.
func TestFQSearchShowsEachSourceAsItAnswers1524(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	asked := map[string]int{}
	release, dropped := make(chan struct{}), make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, page := r.URL.Query().Get("q"), r.URL.Query().Get("p")
		mu.Lock()
		asked[r.URL.Path+" "+q+" "+page]++
		mu.Unlock()
		switch r.URL.Path {
		case "/slow":
			select {
			case <-release:
			case <-r.Context().Done():
				dropped <- struct{}{}
				return
			}
		case "/gone":
			http.Error(w, "gone", http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"list":[{"id":"%[1]s%[2]s","t":"%[3]s %[1]s 第%[2]s页"}],"more":%[4]t}`, r.URL.Path[1:], page, q, r.URL.Path == "/quick" && page == "1")
	}))
	t.Cleanup(srv.Close)

	a, tt := newFQTestApp(t, nil)
	tt.SetSize(1100, 800)
	a.switchMode(modeFanqie)
	for _, id := range []string{"quick", "slow", "gone"} {
		if err := a.fq.svc.SaveSource(fq.BookSource{
			ID: id, Name: id, BaseURL: srv.URL, Enabled: true, AllowLocal: true,
			SearchURL: "/" + id + "?q={query}&p={page}", SearchMode: fq.RuleModeJSON,
			Search: fq.SearchRule{List: "list", BookID: "id", Title: "t", HasMore: "more"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	a.fqSearch("甲")
	st := a.fq.top().search

	// slow has not answered: quick's book shows, and gone and 番茄, offline
	// here, are named.
	waitFQ(t, a, tt, func() bool { return len(st.list.items) == 1 && len(st.perSourceErrs) == 2 }, "the quick source")
	if !tt.HasText("甲 quick 第1页") || !tt.HasText("部分书源查询失败：") || !tt.HasText("载入中…") {
		t.Fatalf("with one source to come: %q", tt.Texts())
	}

	// A new search leaves the old one's requests.
	a.fqSearch("乙")
	select {
	case <-dropped:
	case <-time.After(giveUp):
		t.Fatal("the first search's request goes on")
	}
	close(release)
	waitFQ(t, a, tt, func() bool { return !st.list.loading && st.list.page == 1 }, "every source")
	if !tt.HasText("乙 quick 第1页") || !tt.HasText("乙 slow 第1页") || tt.HasText("甲 quick 第1页") {
		t.Fatalf("second search: %q", tt.Texts())
	}

	a.fqLoadSearch(st, false)
	waitFQ(t, a, tt, func() bool { return !st.list.loading && st.list.page == 2 }, "page 2")
	mu.Lock()
	defer mu.Unlock()
	if asked["/quick 乙 2"] != 1 || asked["/slow 乙 2"] != 0 || asked["/gone 乙 2"] != 0 {
		t.Fatalf("page 2 asked %v", asked)
	}
	titles := make([]string, len(st.list.items))
	for i, b := range st.list.items {
		titles[i] = b.Title
	}
	slices.Sort(titles)
	if want := []string{"乙 quick 第1页", "乙 quick 第2页", "乙 slow 第1页"}; !slices.Equal(titles, want) || st.list.hasMore || len(st.perSourceErrs) != 2 {
		t.Fatalf("books %q, more %v, errors %q", titles, st.list.hasMore, st.perSourceErrs)
	}
}

// With no source answering, the search says so in place of its books (#1524).
func TestFQSearchAllSourcesFailing1524(t *testing.T) {
	t.Parallel()
	a, tt := newFQTestApp(t, nil)
	a.switchMode(modeFanqie)
	if err := a.fq.svc.SaveSource(fq.BookSource{
		ID: "gone", Name: "gone", BaseURL: "http://127.0.0.1:1", Enabled: true, AllowLocal: true,
		SearchURL: "/?q={query}", SearchMode: fq.RuleModeJSON, Search: fq.SearchRule{List: "list", BookID: "id", Title: "t"},
	}); err != nil {
		t.Fatal(err)
	}
	a.fqSearch("甲")
	st := a.fq.top().search
	waitFQ(t, a, tt, func() bool { return !st.list.loading }, "both sources")
	if st.list.err == "" || st.list.loaded || len(st.perSourceErrs) != 0 || !tt.HasText("重试") {
		t.Fatalf("err %q, loaded %v, sources %q", st.list.err, st.list.loaded, st.perSourceErrs)
	}
}
