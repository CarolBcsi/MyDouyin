package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

const (
	biliRecSourceApp      = "app"
	biliRecSourceWeb      = "web"
	biliMaxDislikedVideos = 2000
	biliSparseMinCards    = 6
)

type biliLocalPrefs struct {
	RecommendSource string `json:"recommend_source"`
}

type biliBlockedAuthor struct {
	MID       int64     `json:"mid"`
	Name      string    `json:"name"`
	BlockedAt time.Time `json:"blocked_at,omitempty"`
}

type biliDislikeFilter struct {
	BlockedAuthors []biliBlockedAuthor `json:"blocked_authors,omitempty"`
	DislikedVideos []string            `json:"disliked_videos,omitempty"`
	MutedTopics    []string            `json:"muted_topics,omitempty"`

	blockedMIDs   map[int64]bool
	blockedNames  map[string]bool
	dislikedBVIDs map[string]bool
	mutedSet      map[string]bool
}

func normalizeBiliRecSource(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), biliRecSourceWeb) {
		return biliRecSourceWeb
	}
	return biliRecSourceApp
}

func (f *biliDislikeFilter) rebuildIndex() {
	f.blockedMIDs = make(map[int64]bool, len(f.BlockedAuthors))
	f.blockedNames = make(map[string]bool)
	for _, ba := range f.BlockedAuthors {
		if ba.MID > 0 {
			f.blockedMIDs[ba.MID] = true
		} else if name := strings.ToLower(strings.TrimSpace(ba.Name)); name != "" {
			f.blockedNames[name] = true
		}
	}
	f.dislikedBVIDs = make(map[string]bool, len(f.DislikedVideos))
	for _, bvid := range f.DislikedVideos {
		if s := strings.TrimSpace(bvid); s != "" {
			f.dislikedBVIDs[s] = true
		}
	}
	f.mutedSet = make(map[string]bool, len(f.MutedTopics)*2)
	for _, tp := range f.MutedTopics {
		if raw := strings.ToLower(strings.TrimSpace(tp)); raw != "" {
			f.mutedSet[raw] = true
		}
		if norm := bili.NormalizeTopicKey(tp); norm != "" {
			f.mutedSet[norm] = true
		}
	}
}

func (f *biliDislikeFilter) cloneSnapshot() biliDislikeFilter {
	if f == nil {
		var empty biliDislikeFilter
		empty.rebuildIndex()
		return empty
	}
	cp := biliDislikeFilter{
		BlockedAuthors: slices.Clone(f.BlockedAuthors),
		DislikedVideos: slices.Clone(f.DislikedVideos),
		MutedTopics:    slices.Clone(f.MutedTopics),
	}
	cp.rebuildIndex()
	return cp
}

func (f *biliDislikeFilter) isTopicMuted(raw string) bool {
	if f == nil || len(f.mutedSet) == 0 {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(raw))
	if low != "" && f.mutedSet[low] {
		return true
	}
	norm := bili.NormalizeTopicKey(raw)
	return norm != "" && f.mutedSet[norm]
}

func (f *biliDislikeFilter) shouldHide(v bili.Video) bool {
	if f == nil {
		return false
	}
	if bvid := strings.TrimSpace(v.BVID); bvid != "" && f.dislikedBVIDs[bvid] {
		return true
	}
	if v.Owner.MID > 0 && f.blockedMIDs[v.Owner.MID] {
		return true
	}
	if v.Owner.MID <= 0 {
		if name := strings.ToLower(strings.TrimSpace(v.Owner.Name)); name != "" && f.blockedNames[name] {
			return true
		}
	}
	if v.TName != "" && f.isTopicMuted(v.TName) {
		return true
	}
	for _, dr := range v.DislikeReasons {
		if topic, ok := bili.DislikeReasonTopic(dr.Name); ok && f.isTopicMuted(topic) {
			return true
		}
	}
	return false
}

func (f *biliDislikeFilter) filterItems(items []bili.Video) (kept []bili.Video, removed int) {
	if len(items) == 0 {
		return nil, 0
	}
	kept = make([]bili.Video, 0, len(items))
	for _, v := range items {
		if f.shouldHide(v) {
			removed++
			continue
		}
		kept = append(kept, v)
	}
	return kept, removed
}

func (a *app) biliProfileDir(b *biliApp) string {
	if b != nil && strings.TrimSpace(b.cfg.ProfileDir) != "" {
		return strings.TrimSpace(b.cfg.ProfileDir)
	}
	if cfg := a.biliConfig(); strings.TrimSpace(cfg.ProfileDir) != "" {
		return strings.TrimSpace(cfg.ProfileDir)
	}
	if strings.TrimSpace(a.settingsFile) != "" {
		return filepath.Join(filepath.Dir(a.settingsFile), "bilibili")
	}
	return ""
}

func (a *app) biliFilterPath(b *biliApp) string {
	dir := a.biliProfileDir(b)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "dislike-filter.json")
}

func (a *app) biliPrefsPath(b *biliApp) string {
	dir := a.biliProfileDir(b)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "bili-config.json")
}

func (a *app) biliEnsurePrefsLoaded(b *biliApp) {
	if b == nil || b.prefsLoaded {
		return
	}
	b.prefsLoaded = true
	b.recSrc = biliRecSourceApp
	if p := a.biliPrefsPath(b); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			var prefs biliLocalPrefs
			if json.Unmarshal(raw, &prefs) == nil {
				b.recSrc = normalizeBiliRecSource(prefs.RecommendSource)
			}
		}
	}
	var f biliDislikeFilter
	if fp := a.biliFilterPath(b); fp != "" {
		if raw, err := os.ReadFile(fp); err == nil {
			_ = json.Unmarshal(raw, &f)
		}
	}
	if len(f.DislikedVideos) > biliMaxDislikedVideos {
		f.DislikedVideos = f.DislikedVideos[len(f.DislikedVideos)-biliMaxDislikedVideos:]
	}
	f.rebuildIndex()
	b.filter = &f
}

func (a *app) biliSavePrefs(b *biliApp) {
	if b == nil {
		return
	}
	p := a.biliPrefsPath(b)
	if p == "" {
		return
	}
	raw, err := json.MarshalIndent(biliLocalPrefs{RecommendSource: normalizeBiliRecSource(b.recSrc)}, "", "  ")
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = writeFileAtomic(filepath.Dir(p), p, raw)
	}
}

func (a *app) biliSaveFilter(b *biliApp) {
	if b == nil || b.filter == nil {
		return
	}
	b.filter.rebuildIndex()
	p := a.biliFilterPath(b)
	if p == "" {
		return
	}
	raw, err := json.MarshalIndent(b.filter, "", "  ")
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = writeFileAtomic(filepath.Dir(p), p, raw)
	}
}

func (a *app) biliRecSource(b *biliApp) string {
	a.biliEnsurePrefsLoaded(b)
	if b == nil {
		return biliRecSourceApp
	}
	return normalizeBiliRecSource(b.recSrc)
}

func (a *app) biliSetRecSource(src string) {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	norm := normalizeBiliRecSource(src)
	if b.recSrc == norm {
		return
	}
	b.recSrc = norm
	a.biliSavePrefs(b)
	a.biliRefreshHome(0)
}

func (a *app) biliPruneFilteredFeeds(b *biliApp) {
	if b == nil || b.filter == nil {
		return
	}
	pruneList := func(l *biliVideoList) bool {
		if l == nil || len(l.items) == 0 {
			return false
		}
		kept := make([]bili.Video, 0, len(l.items))
		removed := 0
		for _, it := range l.items {
			if b.filter.shouldHide(it) {
				removed++
				continue
			}
			kept = append(kept, it)
		}
		if removed > 0 {
			l.items = kept
		}
		return removed > 0
	}
	homeChanged := pruneList(b.homeList(0))
	if b.partitionID != 0 {
		pruneList(b.homeList(b.partitionID))
	}
	popChanged := pruneList(b.popular)

	if homeChanged {
		l := b.homeList(0)
		if len(l.items) < biliSparseMinCards && l.hasMore && !l.loading {
			a.biliLoadHome(0, false)
		}
	}
	if popChanged && b.popular != nil {
		if len(b.popular.items) < biliSparseMinCards && b.popular.hasMore && !b.popular.loading {
			a.biliLoadPopular(false)
		}
	}
}

func (a *app) biliDislikeVideo(v bili.Video) {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	b.cardMenuKey = ""
	bvid := strings.TrimSpace(v.BVID)
	if bvid != "" {
		b.filter.DislikedVideos = slices.DeleteFunc(b.filter.DislikedVideos, func(x string) bool { return x == bvid })
		b.filter.DislikedVideos = append(b.filter.DislikedVideos, bvid)
		if len(b.filter.DislikedVideos) > biliMaxDislikedVideos {
			b.filter.DislikedVideos = b.filter.DislikedVideos[len(b.filter.DislikedVideos)-biliMaxDislikedVideos:]
		}
	}
	a.biliSaveFilter(b)
	a.biliPruneFilteredFeeds(b)
	a.toast = "已标记不感兴趣"
}

func (a *app) biliMuteTopic(topic string, bvid string) {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	b.cardMenuKey = ""
	disp := bili.CleanTopicDisplay(topic)
	norm := bili.NormalizeTopicKey(disp)
	if disp == "" || norm == "" {
		a.biliDislikeVideo(bili.Video{BVID: bvid})
		return
	}
	if !slices.ContainsFunc(b.filter.MutedTopics, func(x string) bool { return bili.NormalizeTopicKey(x) == norm }) {
		b.filter.MutedTopics = append(b.filter.MutedTopics, disp)
	}
	if id := strings.TrimSpace(bvid); id != "" && !b.filter.dislikedBVIDs[id] {
		b.filter.DislikedVideos = append(b.filter.DislikedVideos, id)
		if len(b.filter.DislikedVideos) > biliMaxDislikedVideos {
			b.filter.DislikedVideos = b.filter.DislikedVideos[len(b.filter.DislikedVideos)-biliMaxDislikedVideos:]
		}
	}
	a.biliSaveFilter(b)
	a.biliPruneFilteredFeeds(b)
	a.toast = fmt.Sprintf("已减少此类内容：%s", disp)
}

func (a *app) biliUnmuteTopic(topic string) {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	norm := bili.NormalizeTopicKey(topic)
	b.filter.MutedTopics = slices.DeleteFunc(slices.Clone(b.filter.MutedTopics), func(x string) bool {
		return x == topic || (norm != "" && bili.NormalizeTopicKey(x) == norm)
	})
	a.biliSaveFilter(b)
	a.toast = fmt.Sprintf("已恢复推荐内容：%s", bili.CleanTopicDisplay(topic))
}

func (a *app) biliBlockAuthor(mid int64, name string, syncAccount bool) {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	b.cardMenuKey = ""
	disp := strings.TrimSpace(name)
	if disp == "" && mid > 0 {
		disp = fmt.Sprintf("UID %d", mid)
	}
	if mid <= 0 && disp == "" {
		return
	}
	idx := slices.IndexFunc(b.filter.BlockedAuthors, func(x biliBlockedAuthor) bool {
		if mid > 0 && x.MID > 0 {
			return x.MID == mid
		}
		return mid <= 0 && x.MID <= 0 && strings.EqualFold(strings.TrimSpace(x.Name), disp)
	})
	entry := biliBlockedAuthor{MID: mid, Name: disp, BlockedAt: time.Now()}
	if idx >= 0 {
		if entry.Name == "" {
			entry.Name = b.filter.BlockedAuthors[idx].Name
		}
		b.filter.BlockedAuthors[idx] = entry
	} else {
		b.filter.BlockedAuthors = append(b.filter.BlockedAuthors, entry)
	}
	a.biliSaveFilter(b)
	a.biliPruneFilteredFeeds(b)

	if !syncAccount {
		a.toast = fmt.Sprintf("已屏蔽 UP 主：%s", disp)
		return
	}
	a.toast = fmt.Sprintf("已拉黑 UP 主：%s", disp)
	if b.signedIn && b.svc != nil && mid > 0 {
		svc := b.svc
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
			err := svc.SetAuthorBlocked(ctx, mid, true)
			cancel()
			if err != nil {
				a.post(func() {
					if a.bili != b {
						return
					}
					a.toast = fmt.Sprintf("已在本地拉黑 UP 主：%s（账号黑名单同步失败）", disp)
				})
			}
		}()
	}
}

func (a *app) biliUnblockAuthor(mid int64, name string) {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	disp := strings.TrimSpace(name)
	if disp == "" && mid > 0 {
		disp = fmt.Sprintf("UID %d", mid)
	}
	b.filter.BlockedAuthors = slices.DeleteFunc(slices.Clone(b.filter.BlockedAuthors), func(x biliBlockedAuthor) bool {
		if mid > 0 && x.MID == mid {
			return true
		}
		return mid <= 0 && x.MID <= 0 && strings.EqualFold(strings.TrimSpace(x.Name), disp)
	})
	a.biliSaveFilter(b)
	a.toast = fmt.Sprintf("已移出黑名单：%s", disp)

	if b.signedIn && b.svc != nil && mid > 0 {
		svc := b.svc
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
			err := svc.SetAuthorBlocked(ctx, mid, false)
			cancel()
			if err != nil {
				a.post(func() {
					if a.bili != b {
						return
					}
					a.toast = fmt.Sprintf("已在本地移出黑名单：%s（账号黑名单同步失败）", disp)
				})
			}
		}()
	}
}

func (a *app) biliClearDislikedVideos() {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	b.filter.DislikedVideos = nil
	a.biliSaveFilter(b)
	a.toast = "已清空不感兴趣记录"
}

type biliCardMenuActionKind uint8

const (
	biliCardMenuDislike biliCardMenuActionKind = iota
	biliCardMenuMuteTopic
	biliCardMenuHideAuthor
	biliCardMenuBlockAuthor
)

type biliCardMenuAction struct {
	kind  biliCardMenuActionKind
	label string
	badge string
	topic string
	mid   int64
	name  string
}

func biliBuildCardMenuActions(v bili.Video) []biliCardMenuAction {
	var actions []biliCardMenuAction
	authorName := strings.TrimSpace(v.Owner.Name)
	if authorName == "" && v.Owner.MID > 0 {
		authorName = fmt.Sprintf("UID %d", v.Owner.MID)
	}

	if len(v.DislikeReasons) > 0 {
		hasDislike := false
		for _, r := range v.DislikeReasons {
			if topic, ok := bili.DislikeReasonTopic(r.Name); ok {
				actions = append(actions, biliCardMenuAction{
					kind:  biliCardMenuMuteTopic,
					label: fmt.Sprintf("减少：%s", topic),
					topic: topic,
				})
				continue
			}
			if upName, ok := bili.DislikeReasonAuthor(r); ok {
				disp := biliFirstNonEmpty(upName, authorName)
				if disp != "" {
					actions = append(actions, biliCardMenuAction{
						kind:  biliCardMenuHideAuthor,
						label: fmt.Sprintf("不看 UP 主：%s", disp),
						mid:   v.Owner.MID,
						name:  disp,
					})
				}
				continue
			}
			lbl := "不感兴趣"
			if r.Name != "" && r.Name != "不感兴趣" {
				lbl = fmt.Sprintf("不感兴趣：%s", r.Name)
			}
			actions = append(actions, biliCardMenuAction{
				kind:  biliCardMenuDislike,
				label: lbl,
			})
			hasDislike = true
		}
		if !hasDislike {
			actions = slices.Insert(actions, 0, biliCardMenuAction{
				kind:  biliCardMenuDislike,
				label: "不感兴趣",
			})
		}
	} else {
		actions = append(actions, biliCardMenuAction{
			kind:  biliCardMenuDislike,
			label: "不感兴趣",
		})
		if tname := strings.TrimSpace(v.TName); tname != "" {
			actions = append(actions, biliCardMenuAction{
				kind:  biliCardMenuMuteTopic,
				label: "减少此类内容",
				badge: tname,
				topic: tname,
			})
		}
	}

	if v.Owner.MID > 0 || authorName != "" {
		actions = append(actions, biliCardMenuAction{
			kind:  biliCardMenuBlockAuthor,
			label: fmt.Sprintf("拉黑 UP 主：%s", authorName),
			mid:   v.Owner.MID,
			name:  authorName,
		})
	}
	return actions
}

func (a *app) biliRecSourceToggle(c *ui.Context, b *biliApp, scope string) {
	cur := a.biliRecSource(b)
	opts := []struct {
		key, label, tip string
	}{
		{biliRecSourceApp, "App 推荐", "使用哔哩哔哩移动端个性化推荐接口"},
		{biliRecSourceWeb, "网页推荐", "使用哔哩哔哩网页端推荐接口"},
	}
	ui.Row(c.Key("bili-rec-src:"+scope)).Height(32).Padding(3, 4).Gap(2).Radius(16).AlignItems(ui.Center).
		Background(pal.pillBg).Border(1, pal.pillBorder).Shrink(0).Children(func() {
		for _, opt := range opts {
			active := cur == opt.key
			btn := ui.ButtonBase(c.Key("brecsrc:" + scope + ":" + opt.key)).Height(26).PaddingX(10).Radius(13).
				Center().FocusRing(false).Label(tl(opt.label)).Tooltip(tl(opt.tip))
			switch {
			case active:
				btn.Background(pal.accent.Alpha(0.18)).Border(1, pal.accent.Alpha(0.42))
			case btn.Hovered():
				btn.Background(pal.pillHoverBg)
			}
			btn.Children(func() {
				ui.Text(c, tl(opt.label)).FontSize(12).FontWeight(boldWeight(onOff(active, 600, 500))).
					TextColor(onOff(active, pal.accent, onOff(btn.Hovered(), pal.text, pal.muted))).SingleLine()
			})
			if btn.Clicked() {
				a.biliSetRecSource(opt.key)
			}
		}
	})
}

func (a *app) biliFilterManageButton(c *ui.Context, b *biliApp, scope string) {
	a.biliEnsurePrefsLoaded(b)
	count := 0
	if b != nil && b.filter != nil {
		count = len(b.filter.BlockedAuthors) + len(b.filter.MutedTopics)
	}
	label := "屏蔽管理"
	if count > 0 {
		label = fmt.Sprintf("屏蔽管理 (%d)", count)
	}
	btn := ui.ButtonBase(c.Key("bili-filter-btn:" + scope)).Row().Height(32).PaddingX(11).Gap(5).Radius(16).
		AlignItems(ui.Center).FocusRing(false).Label(tl(label)).Tooltip(tl("管理已拉黑的 UP 主与减少推荐的内容")).Shrink(0)
	if count > 0 {
		btn.Background(onOff(btn.Hovered(), pal.accent.Alpha(0.18), pal.pillBg)).Border(1, pal.accent.Alpha(0.35))
	} else {
		btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
	}
	btn.Children(func() {
		ui.Text(c, tl(label)).FontSize(12).FontWeight(500).TextColor(onOff(count > 0 || btn.Hovered(), pal.accent, pal.muted)).SingleLine()
	})
	if btn.Clicked() && b != nil {
		b.filterOpen = true
	}
}

// biliSettingsSection renders MyBili's recommendation source switcher and
// blocked-UP / muted-topic / disliked-video management controls.
func (a *app) biliSettingsSection(c *ui.Context) {
	b := a.ensureBili()
	if b == nil {
		return
	}
	a.biliEnsurePrefsLoaded(b)
	f := b.filter

	ui.Column(c.Key("bili-settings-sec")).Gap(14).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c.Key("bili-set-rec-row")).Padding(10, 12).Radius(10).AlignItems(ui.Center).
			Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, tl("首页推荐源")).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(pal.strong)
				ui.Text(c, tl("默认优先使用个性化更强的 App 推荐，异常时自动回退网页推荐")).FontSize(11.5).TextColor(pal.muted).MaxLines(2)
			})
			a.biliRecSourceToggle(c, b, "settings")
		})

		// Blocked UP authors
		ui.Column(c.Key("bili-set-blocked-ups")).Padding(12).Gap(8).Radius(10).
			Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl(fmt.Sprintf("已拉黑 UP 主 (%d)", len(f.BlockedAuthors)))).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(pal.strong).Grow(1)
				if b.signedIn {
					ui.Text(c, tl("已开启账号黑名单同步")).FontSize(11.5).TextColor(pal.accent)
				}
			})
			if len(f.BlockedAuthors) == 0 {
				ui.Text(c, tl("暂无已拉黑的 UP 主")).FontSize(12.5).TextColor(pal.faint)
			} else {
				for _, ba := range f.BlockedAuthors {
					author := ba
					disp := biliFirstNonEmpty(author.Name, fmt.Sprintf("UID %d", author.MID))
					rowKey := fmt.Sprintf("bblk:%d:%s", author.MID, disp)
					ui.Row(c.Key(rowKey)).Padding(6, 8).Gap(8).Radius(8).AlignItems(ui.Center).
						Background(pal.well).Children(func() {
						ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, tl(disp)).FontSize(13).FontWeight(500).TextColor(pal.text).SingleLine()
							if author.MID > 0 {
								ui.Text(c, fmt.Sprintf("UID %d", author.MID)).FontSize(11).TextColor(pal.faint).SingleLine()
							}
						})
						rm := ui.ButtonBase(c.Key(rowKey + ":unblock")).Height(26).PaddingX(10).Radius(6).
							Center().FocusRing(false).Label(tl(fmt.Sprintf("移出黑名单 %s", disp)))
						rm.Background(onOff(rm.Hovered(), pal.accent.Alpha(0.16), pal.pillBg)).Border(1, pal.pillBorder).Children(func() {
							ui.Text(c, tl("移出黑名单")).FontSize(11.5).FontWeight(500).TextColor(onOff(rm.Hovered(), pal.accent, pal.text)).SingleLine()
						})
						if rm.Clicked() {
							a.biliUnblockAuthor(author.MID, author.Name)
						}
					})
				}
			}
		})

		// Muted topics / partitions / tags
		ui.Column(c.Key("bili-set-muted-topics")).Padding(12).Gap(8).Radius(10).
			Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
			ui.Text(c, tl(fmt.Sprintf("减少推荐的内容 (%d)", len(f.MutedTopics)))).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(pal.strong)
			if len(f.MutedTopics) == 0 {
				ui.Text(c, tl("暂无减少推荐的分区或标签")).FontSize(12.5).TextColor(pal.faint)
			} else {
				ui.Row(c.Key("bili-muted-wrap")).Wrap().Gap(8).Children(func() {
					for _, tp := range f.MutedTopics {
						topic := tp
						chipBtn := ui.ButtonBase(c.Key("bmute-rm:"+topic)).Row().Height(28).Padding(0, 8, 0, 10).Gap(6).Radius(14).
							AlignItems(ui.Center).FocusRing(false).Label(tl(fmt.Sprintf("移除屏蔽标签 %s", topic)))
						chipBtn.Background(onOff(chipBtn.Hovered(), pal.hover, pal.pillBg)).Border(1, pal.pillBorder).Children(func() {
							ui.Text(c, tl(topic)).FontSize(12).TextColor(pal.text).SingleLine()
							ui.Icon(c, iconClose).Size(11, 11).TextColor(onOff(chipBtn.Hovered(), pal.accent, pal.muted))
						})
						if chipBtn.Clicked() {
							a.biliUnmuteTopic(topic)
						}
					}
				})
			}
		})

		// Disliked videos history counter + reset
		ui.Row(c.Key("bili-set-disliked-row")).Padding(10, 12).Radius(10).AlignItems(ui.Center).
			Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
			ui.Text(c, tl(fmt.Sprintf("已标记不感兴趣视频：%d 条", len(f.DislikedVideos)))).FontSize(12.5).TextColor(pal.muted).Grow(1)
			clr := ui.Button(c.Key("bili-clear-disliked"), tl("清空记录")).Disabled(len(f.DislikedVideos) == 0)
			if clr.Clicked() {
				a.biliClearDislikedVideos()
			}
		})
	})
}

func (a *app) biliFilterDialog(c *ui.Context) {
	b := a.bili
	if a.mode != modeBili || b == nil || !b.filterOpen {
		return
	}
	w, h := c.Size()
	ui.DialogBase(c.Key("bili-filter-dlg"), &b.filterOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.5))
		panel.Width(min(540, w-32)).MaxHeight(min(580, h-32)).Padding(20, 22).Gap(12).Radius(16).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 18, 44, -10, pal.cardShadow).Label(tl("推荐与屏蔽管理"))
		ui.Row(c.Key("bili-filter-dlg-head")).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("推荐与屏蔽管理")).FontSize(16).FontWeight(boldWeight(700)).TextColor(pal.strong).Grow(1)
			if iconButton(c.Key("bili-filter-dlg-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				b.filterOpen = false
			}
		})
		ui.Box(c).Height(1).Background(pal.hairline)
		ui.Scroll(c.Key("bili-filter-dlg-scroll")).Grow(1).MinHeight(0).Children(func() {
			a.biliSettingsSection(c)
		})
	})
}
