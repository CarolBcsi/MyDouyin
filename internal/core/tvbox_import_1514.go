package core

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"douyin/internal/tvbox"
)

const (
	tvImportMax     = 100 // subscriptions in one import, some 3 minutes at worst
	tvImportWorkers = 8
	tvImportTimeout = 15 * time.Second // to load one of them
)

// ImportSources adds every subscription in.Text names that loads, or in.Text
// itself where it is one configuration (#1514). The first added becomes the
// active one, as adding by hand has it; those there already are left alone.
func (t *tvboxMode) ImportSources(ctx context.Context, in TVImportInput) (TVImportResult, error) {
	out := TVImportResult{Added: []TVSourceAdded{}, Failed: []TVImportFailure{}}
	text := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(in.Text), "\ufeff"))
	if text == "" {
		return out, errBadRequest("没有可以导入的内容")
	}
	listed := tvbox.ListSubscriptions(text)
	if len(listed) == 0 {
		return t.importConfig(ctx, text, strings.TrimSpace(in.Name))
	}

	have := map[string]bool{}
	for _, s := range t.store.LoadState().Subscriptions {
		have[s.URL] = true
	}
	subs := listed[:0]
	for _, s := range listed {
		if have[s.URL] {
			out.Duplicates++
			continue
		}
		have[s.URL] = true
		subs = append(subs, s)
	}
	if len(subs) > tvImportMax {
		return out, errBadRequest(fmt.Sprintf("一次最多导入 %d 个订阅，这里有 %d 个", tvImportMax, len(subs)))
	}

	errs := make([]error, len(subs))
	var group sync.WaitGroup
	for w := range min(tvImportWorkers, len(subs)) {
		group.Go(func() {
			for i := w; i < len(subs); i += tvImportWorkers {
				lctx, cancel := context.WithTimeout(ctx, tvImportTimeout)
				cfg, err := t.svc.LoadSubscription(lctx, tvbox.Subscription{Name: subs[i].Name, URL: subs[i].URL}, "")
				cancel()
				if err == nil && cfg == nil {
					err = tvbox.ErrEmptySubscription
				}
				errs[i] = err
			}
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return out, tvboxErr(err)
	}

	t.cfgMu.Lock()
	defer t.cfgMu.Unlock()
	for i, s := range subs {
		if errs[i] != nil {
			out.Failed = append(out.Failed, TVImportFailure{Name: tvImportName(s), Message: tvbox.SubscriptionErrorMessage(errs[i])})
			continue
		}
		sub, _, err := t.store.AddSubscription(s.Name, s.URL)
		if err != nil {
			return out, err
		}
		out.Added = append(out.Added, TVSourceAdded{ID: sub.ID, Kind: "sub", Name: sub.Name})
	}
	if len(out.Added) > 0 {
		st := t.store.LoadState()
		st.ActiveSubID, st.ActiveDepotURL, st.ActiveSiteKey = out.Added[0].ID, "", ""
		if err := t.store.SaveState(st); err != nil {
			return out, err
		}
		// The client keeps the parse rules of what it loaded last: load the
		// active one anew.
		t.setConfig("", nil)
	}
	return out, nil
}

// importConfig adds text, a whole configuration, as the desktop does one
// pasted: saved beside the rest of MyTV's data and added as a subscription.
func (t *tvboxMode) importConfig(ctx context.Context, text, name string) (TVImportResult, error) {
	out := TVImportResult{Added: []TVSourceAdded{}, Failed: []TVImportFailure{}}
	cfg, err := t.svc.ParseTextConfig(ctx, text)
	if err == nil && len(cfg.Sites)+len(cfg.Lives) == 0 && (cfg.Diag.SkippedType3 == 0 || !strings.HasPrefix(text, "{")) {
		err = tvbox.ErrEmptySubscription
	}
	if err != nil {
		return out, errBadRequest("没有识别到订阅：请粘贴订阅链接（一行一个）、多仓 JSON 或 TVBox 配置")
	}
	file, err := tvbox.SaveInlineConfig(t.dir, text, cfg)
	if err != nil {
		return out, err
	}
	if slices.ContainsFunc(t.store.LoadState().Subscriptions, func(s tvbox.Subscription) bool { return s.URL == file }) {
		out.Duplicates = 1
		return out, nil
	}
	if name == "" {
		name = fmt.Sprintf("导入的配置 · %d 个站点", max(len(cfg.Sites), cfg.Diag.TotalSites))
		if len(cfg.Sites) == 0 && len(cfg.Lives) > 0 {
			name = "导入的直播源"
		}
	}
	added, err := t.addSubscription(ctx, TVSourceInput{Kind: "sub", Name: name, URL: file})
	if err != nil {
		return out, err
	}
	out.Added = append(out.Added, added)
	return out, nil
}

func tvImportName(s tvbox.ListedSubscription) string {
	if s.Name != "" {
		return s.Name
	}
	if u, err := url.Parse(s.URL); err == nil && u.Host != "" {
		return u.Host
	}
	return "未命名订阅"
}
