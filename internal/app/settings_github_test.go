package app

import "testing"

func TestSettingsGitHubHome(t *testing.T) {
	t.Parallel()
	var opened string
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsOpen: true, settingsWasOpen: true, settingsPage: settingsAbout, openExternalURL: func(url string) error { opened = url; return nil }})
	tt := newTester(a)
	tt.Frame()
	if err := tt.Click(tl("GitHub 主页")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if opened != "https://github.com/margbug01/MyDouyin" {
		t.Fatalf("opened %q", opened)
	}
}

func TestSettingsSponsorOpensAfdian(t *testing.T) {
	t.Parallel()
	var opened string
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsOpen: true, settingsWasOpen: true, settingsPage: settingsAbout, openExternalURL: func(url string) error { opened = url; return nil }})
	tt := newTester(a)
	tt.Frame()
	if err := tt.Click(tl("爱发电")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if opened != sponsorURL {
		t.Fatalf("opened %q", opened)
	}
}

func TestSettingsSearchFindsSponsor(t *testing.T) {
	t.Parallel()
	for _, q := range []string{"赞助", "sponsor"} {
		a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsOpen: true, settingsWasOpen: true, settingsQuery: q})
		tt := newTester(a)
		tt.Frame()
		if !tt.HasText(tl("赞助开发")) {
			t.Fatalf("search %q did not find the sponsor row: %q", q, tt.Texts())
		}
	}
}
