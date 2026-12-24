package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
)

func TestChannelSpecEffectiveViewAndClampAspect(t *testing.T) {
	t.Parallel()
	wfManifest := Manifest{Layout: LayoutWaterfall}
	tlManifest := Manifest{Layout: LayoutTimeline}
	feedManifest := Manifest{Layout: LayoutFeed}
	plainManifest := Manifest{}

	cases := []struct {
		name string
		ch   ChannelSpec
		m    Manifest
		want string
	}{
		{
			name: "explicit view wins over kind and layout",
			ch:   ChannelSpec{ID: "home", Kind: "grid", View: "stream"},
			m:    wfManifest,
			want: ChannelViewStream,
		},
		{
			name: "short_feed kind without view",
			ch:   ChannelSpec{ID: "video", Kind: "short_feed"},
			m:    wfManifest,
			want: ChannelViewShortFeed,
		},
		{
			name: "waterfall layout defaults to masonry",
			ch:   ChannelSpec{ID: "explore", Kind: "grid"},
			m:    wfManifest,
			want: ChannelViewMasonry,
		},
		{
			name: "timeline layout defaults to stream",
			ch:   ChannelSpec{ID: "home", Kind: "grid"},
			m:    tlManifest,
			want: ChannelViewStream,
		},
		{
			name: "feed layout defaults to split_reader",
			ch:   ChannelSpec{ID: "recommend", Kind: "grid"},
			m:    feedManifest,
			want: ChannelViewSplitReader,
		},
		{
			name: "plain manifest falls back to kind",
			ch:   ChannelSpec{ID: "featured", Kind: "shelves"},
			m:    plainManifest,
			want: ChannelViewShelves,
		},
	}
	for _, tc := range cases {
		if got := tc.ch.EffectiveView(tc.m); got != tc.want {
			t.Errorf("%s: EffectiveView() = %q, want %q", tc.name, got, tc.want)
		}
	}

	reelsCh := ChannelSpec{
		View: ChannelViewMasonry,
		ViewOptions: &ChannelViewOptions{
			CardStyle:     "reels",
			MinAspect:     0.56,
			MaxAspect:     0.78,
			DefaultAspect: 0.5625,
		},
	}
	if got := reelsCh.ClampAspect(0); got != 0.5625 {
		t.Fatalf("reels ClampAspect(0) = %v, want 0.5625", got)
	}
	if got := reelsCh.ClampAspect(0.3); got != 0.56 {
		t.Fatalf("reels ClampAspect(0.3) = %v, want 0.56", got)
	}
	if got := reelsCh.ClampAspect(1.5); got != 0.78 {
		t.Fatalf("reels ClampAspect(1.5) = %v, want 0.78", got)
	}
	if got := reelsCh.ClampAspect(0.7); got != 0.7 {
		t.Fatalf("reels ClampAspect(0.7) = %v, want 0.7", got)
	}

	customCh := ChannelSpec{
		ViewOptions: &ChannelViewOptions{
			MinAspect:     0.5,
			MaxAspect:     2.0,
			DefaultAspect: 1.2,
		},
	}
	if got := customCh.ClampAspect(0); got != 1.2 {
		t.Fatalf("custom ClampAspect(0) = %v, want 1.2", got)
	}
	if got := customCh.ClampAspect(1.8); got != 1.8 {
		t.Fatalf("custom ClampAspect(1.8) = %v, want 1.8", got)
	}
}

func TestCloneDeclarativeUISlotsDeepCopy(t *testing.T) {
	t.Parallel()
	origCh := []ChannelSpec{{
		ID:         "feed",
		Title:      "Feed",
		Kind:       "grid",
		Icon:       "icons/feed.svg",
		ActiveIcon: "icons/feed-active.svg",
		View:       ChannelViewStream,
		ViewOptions: &ChannelViewOptions{
			MinColWidth:   240,
			MaxCols:       3,
			MinAspect:     0.6,
			MaxAspect:     1.5,
			DefaultAspect: 0.8,
			CardStyle:     "social",
		},
	}}
	clonedCh := cloneChannelSpecs(origCh)
	origCh[0].ViewOptions.MaxCols = 9
	origCh[0].ViewOptions.CardStyle = "mutated"
	if clonedCh[0].ViewOptions.MaxCols != 3 || clonedCh[0].ViewOptions.CardStyle != "social" {
		t.Fatalf("cloneChannelSpecs shared ViewOptions pointer: %+v", clonedCh[0].ViewOptions)
	}
	if clonedCh[0].Icon != "icons/feed.svg" || clonedCh[0].ActiveIcon != "icons/feed-active.svg" || clonedCh[0].View != ChannelViewStream {
		t.Fatalf("cloneChannelSpecs dropped icon/view fields: %+v", clonedCh[0])
	}

	origManifest := Manifest{
		ID:       "pixelfed",
		Channels: origCh,
		Icons:    map[string][]byte{"icons/feed.svg": []byte("<svg/>")},
	}
	clonedManifest := cloneManifest(origManifest)
	origManifest.Icons["icons/feed.svg"][0] = 'X'
	origManifest.Icons["icons/new.svg"] = []byte("<svg/>")
	if string(clonedManifest.Icons["icons/feed.svg"]) != "<svg/>" || len(clonedManifest.Icons) != 1 {
		t.Fatalf("cloneManifest shared Icons map/slice: %+v", clonedManifest.Icons)
	}

	origCard := CatalogCard{
		ID:    "p1",
		Title: "Post",
		Badges: []CardBadge{
			{Text: "3图", Icon: "images", Position: "top_right", Color: "#112233"},
		},
		AuthorView: &CardAuthorView{
			Handle:       "alice",
			RingColors:   []string{"#06B6D4", "#3B82F6"},
			VerifiedKind: "blue",
		},
		MetaItems: []string{"刚刚", "柏林"},
		Actions: []CardAction{
			{ID: "like", Label: "赞", Icon: "heart", Count: 42, Active: true, ActiveColor: "#FF3040"},
		},
	}

	clonedCard := cloneCatalogCard(origCard)
	clonedDetail := cloneWorkDetail(WorkDetail{Card: origCard})
	clonedHome := cloneHomeFeed(HomeFeed{Sections: []FeedSection{{ID: "s1", Cards: []CatalogCard{origCard}}}})
	clonedBrowse := cloneBrowsePage(BrowsePage{Cards: []CatalogCard{origCard}, Page: 1})

	origCard.Badges[0].Text = "mutated"
	origCard.AuthorView.Handle = "mutated"
	origCard.AuthorView.RingColors[0] = "#000000"
	origCard.MetaItems[0] = "mutated"
	origCard.Actions[0].Count = 999

	for name, got := range map[string]CatalogCard{
		"card":   clonedCard,
		"detail": clonedDetail.Card,
		"home":   clonedHome.Sections[0].Cards[0],
		"browse": clonedBrowse.Cards[0],
	} {
		if len(got.Badges) != 1 || got.Badges[0].Text != "3图" {
			t.Fatalf("%s badges mutated: %+v", name, got.Badges)
		}
		if got.AuthorView == nil || got.AuthorView.Handle != "alice" || !slices.Equal(got.AuthorView.RingColors, []string{"#06B6D4", "#3B82F6"}) {
			t.Fatalf("%s author_view mutated: %+v", name, got.AuthorView)
		}
		if !slices.Equal(got.MetaItems, []string{"刚刚", "柏林"}) {
			t.Fatalf("%s meta_items mutated: %+v", name, got.MetaItems)
		}
		if len(got.Actions) != 1 || got.Actions[0].Count != 42 {
			t.Fatalf("%s actions mutated: %+v", name, got.Actions)
		}
	}
}

func TestMoeJSDecodesDeclarativeChannelsAndCardSlots(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	const feedSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/></svg>`
	manifestJSON := []byte(`{
		"id": "pixelfed",
		"version": "1.0.0",
		"name": "Pixelfed",
		"label": "Pixelfed",
		"layout": "waterfall",
		"entry": "plugin.ts",
		"capabilities": ["home", "catalog", "detail"],
		"channels": [
			{
				"id": "feed",
				"title": "动态流",
				"kind": "grid",
				"icon": "icons/feed.svg",
				"view": "stream",
				"viewOptions": {"cardStyle": "social"}
			}
		]
	}`)
	scriptTS := []byte(`
export async function channels() {
	return [
		{
			id: "feed",
			title: "动态流",
			kind: "grid",
			icon: "icons/feed.svg",
			view: "stream",
			viewOptions: { cardStyle: "social" },
			filters: [{ key: "tab", label: "视图", options: [{ value: "following", label: "关注" }] }]
		},
		{
			id: "discover",
			title: "发现",
			kind: "grid",
			view: "masonry",
			viewOptions: { cardStyle: "social", minColWidth: 260, maxCols: 4, minAspect: 0.6, maxAspect: 1.4, defaultAspect: 0.8 }
		},
		{
			id: "account",
			title: "我的",
			kind: "grid",
			view: "profile"
		}
	];
}

export async function browseCatalog(q: any) {
	return {
		page: q.page || 1,
		has_more: false,
		cards: [
			{
				id: "pf:1",
				title: "Berlin Twilight",
				content_kind: "gallery",
				poster_aspect: 0.75,
				badges: [{ text: "3图", icon: "images", position: "top_right", color: "#1E293B" }],
				author_view: { handle: "alice", ring_colors: ["#06B6D4", "#3B82F6"], verified_kind: "blue" },
				meta_items: ["刚刚", "柏林"],
				actions: [{ id: "like", label: "赞", icon: "heart", count: 42, active: true, active_color: "#FF3040" }]
			}
		]
	};
}
`)

	reg, err := NewRegistry(RegistryOptions{
		PluginsDir:     filepath.Join(t.TempDir(), "plugins"),
		ProfileDir:     filepath.Join(t.TempDir(), "profile"),
		DisableBuiltin: true,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, err := reg.Install(Bundle{
		ID:           "pixelfed",
		ManifestJSON: manifestJSON,
		Files: map[string][]byte{
			"plugin.ts":      scriptTS,
			"icons/feed.svg": []byte(feedSVG),
		},
	}); err != nil {
		t.Fatalf("Install(pixelfed): %v", err)
	}
	inst, err := reg.Open("pixelfed")
	if err != nil {
		t.Fatalf("Open(pixelfed): %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })

	m := inst.Manifest()
	if string(m.Icons["icons/feed.svg"]) != feedSVG {
		t.Fatalf("Manifest.Icons missing preloaded icons/feed.svg: %+v", m.Icons)
	}

	ctx := context.Background()
	chans, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	if len(chans) != 3 {
		t.Fatalf("len(chans) = %d, want 3", len(chans))
	}
	if chans[0].View != ChannelViewStream || chans[0].Icon != "icons/feed.svg" {
		t.Fatalf("channel 0 mismatch: %+v", chans[0])
	}
	if chans[1].View != ChannelViewMasonry || chans[1].ViewOptions == nil || chans[1].ViewOptions.MinColWidth != 260 || chans[1].ViewOptions.MaxCols != 4 {
		t.Fatalf("channel 1 viewOptions mismatch: %+v", chans[1])
	}
	if chans[2].View != ChannelViewProfile {
		t.Fatalf("channel 2 mismatch: %+v", chans[2])
	}

	page, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "discover", Page: 1})
	if err != nil {
		t.Fatalf("BrowseCatalog: %v", err)
	}
	if len(page.Cards) != 1 {
		t.Fatalf("len(cards) = %d, want 1", len(page.Cards))
	}
	card := page.Cards[0]
	if len(card.Badges) != 1 || card.Badges[0].Text != "3图" || card.Badges[0].Icon != "images" || card.Badges[0].Color != "#1E293B" {
		t.Fatalf("card.Badges mismatch: %+v", card.Badges)
	}
	if card.AuthorView == nil || card.AuthorView.Handle != "alice" || !slices.Equal(card.AuthorView.RingColors, []string{"#06B6D4", "#3B82F6"}) || card.AuthorView.VerifiedKind != "blue" {
		t.Fatalf("card.AuthorView mismatch: %+v", card.AuthorView)
	}
	if !slices.Equal(card.MetaItems, []string{"刚刚", "柏林"}) {
		t.Fatalf("card.MetaItems mismatch: %+v", card.MetaItems)
	}
	if len(card.Actions) != 1 || card.Actions[0].ID != "like" || card.Actions[0].Count != 42 || !card.Actions[0].Active || card.Actions[0].ActiveColor != "#FF3040" {
		t.Fatalf("card.Actions mismatch: %+v", card.Actions)
	}
}

func TestBuiltinInsPopulatesDeclarativeChannelsAndCardSlots(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/accounts/current_user/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{"pk": "9001", "username": "ig_tester", "full_name": "IG Tester"},
			})
		case "/api/v1/feed/timeline/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"feed_items": []map[string]any{{
					"media_or_ad": map[string]any{
						"pk":            "10001",
						"code":          "DC9slots123",
						"media_type":    8,
						"taken_at":      1797500000,
						"like_count":    320,
						"comment_count": 14,
						"caption":       map[string]any{"text": "Carousel test"},
						"location":      map[string]any{"name": "Tokyo"},
						"user": map[string]any{
							"pk":        "1001",
							"username":  "natgeo",
							"full_name": "National Geographic",
						},
						"image_versions2": map[string]any{
							"candidates": []map[string]any{{"url": "https://scontent.cdninstagram.com/p/c.jpg", "width": 1080, "height": 1350}},
						},
						"carousel_media": []map[string]any{
							{"media_type": 1, "image_versions2": map[string]any{"candidates": []map[string]any{{"url": "https://scontent.cdninstagram.com/p/1.jpg", "width": 1080, "height": 1350}}}},
							{"media_type": 1, "image_versions2": map[string]any{"candidates": []map[string]any{{"url": "https://scontent.cdninstagram.com/p/2.jpg", "width": 1080, "height": 1350}}}},
						},
					},
				}},
				"more_available": false,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg, err := NewRegistry(RegistryOptions{
		PluginsDir:     filepath.Join(t.TempDir(), "plugins"),
		ProfileDir:     filepath.Join(t.TempDir(), "profile"),
		DisableBuiltin: true,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	b, ok := BuiltinBundle("ins")
	if !ok {
		t.Fatal("missing builtin ins bundle")
	}
	if _, err := reg.Install(b); err != nil {
		t.Fatalf("Install(ins): %v", err)
	}
	inst, err := reg.Open("ins")
	if err != nil {
		t.Fatalf("Open(ins): %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if err := inst.Reconfigure(RuntimeConfig{BaseURL: srv.URL, ProfileDir: t.TempDir(), Direct: true}); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if err := inst.ImportCookie("sessionid=9001%3Agood; csrftoken=c2; ds_user_id=9001"); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	ctx := context.Background()
	chans, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	byID := map[string]ChannelSpec{}
	for _, ch := range chans {
		byID[ch.ID] = ch
	}
	if byID["home"].View != ChannelViewMasonry || byID["home"].EffectiveCardStyle() != "social_home" {
		t.Fatalf("ins home channel = %+v", byID["home"])
	}
	if byID["explore"].View != ChannelViewMasonry || byID["explore"].EffectiveCardStyle() != "social" {
		t.Fatalf("ins explore channel = %+v", byID["explore"])
	}
	if byID["video"].View != ChannelViewMasonry || byID["video"].EffectiveCardStyle() != "reels" || byID["video"].ClampAspect(0) != 0.5625 {
		t.Fatalf("ins video channel = %+v", byID["video"])
	}
	if byID["me"].View != ChannelViewProfile {
		t.Fatalf("ins me view = %q, want profile", byID["me"].View)
	}

	page, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "home", Filters: map[string]string{"feed": "following"}, Page: 1})
	if err != nil {
		t.Fatalf("BrowseCatalog: %v", err)
	}
	if len(page.Cards) != 1 {
		t.Fatalf("len(cards) = %d, want 1", len(page.Cards))
	}
	card := page.Cards[0]
	if len(card.Badges) == 0 || card.Badges[0].Icon != "images" || card.Badges[0].Text != "2 图" {
		t.Fatalf("ins card.Badges = %+v", card.Badges)
	}
	if card.AuthorView == nil || card.AuthorView.Handle != "natgeo" || !slices.Equal(card.AuthorView.RingColors, []string{"#FEDA75", "#D62976"}) {
		t.Fatalf("ins card.AuthorView = %+v", card.AuthorView)
	}
	if len(card.MetaItems) < 2 || card.MetaItems[len(card.MetaItems)-1] != "Tokyo" {
		t.Fatalf("ins card.MetaItems = %+v", card.MetaItems)
	}
	// Legacy fields remain intact for backward compatibility.
	if card.Remarks != "2 图" || card.Area != "Tokyo" || card.Score != "14" || card.HeatValue != 320 || card.ReadAt == 0 {
		t.Fatalf("ins legacy fields missing: %+v", card)
	}
}
