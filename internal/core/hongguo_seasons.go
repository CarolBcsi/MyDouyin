package core

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"douyin/internal/hg"
)

const hgSeasonRoutePrefix = "season:"

var (
	hgCoreBracketSeasonRe   = regexp.MustCompile(`[\(（\[【]\s*(?:第\s*([0-9一二三四五六七八九十百零两]+)\s*([季部期辑])|(?i:season)\s*([0-9]{1,3})|(?i:s)([0-9]{1,2}))\s*[\)）\]】]`)
	hgCoreTailCNSeasonRe    = regexp.MustCompile(`[\s·:：\-—_/]*第\s*([0-9一二三四五六七八九十百零两]+)\s*([季部期辑])\s*$`)
	hgCoreTailENSeasonRe    = regexp.MustCompile(`(?i)[\s·:：\-—_/]+season\s*([0-9]{1,3})\s*$`)
	hgCoreTailSSeasonRe     = regexp.MustCompile(`(?i)(?:[\s·:：\-—_/]+|([^\x00-\x7F]))s([0-9]{1,2})\s*$`)
	hgCoreBareTrailingNumRe = regexp.MustCompile(`[\s·:：\-—_/]*([0-9]+)\s*$`)
	hgCoreLabelCNSeasonRe   = regexp.MustCompile(`^\s*第\s*([0-9一二三四五六七八九十百零两]+)\s*([季部期辑])\s*$`)
	hgCoreLabelENSeasonRe   = regexp.MustCompile(`(?i)^\s*(?:season\s*|s)([0-9]{1,3})\s*$`)
)

type hgCoreSeasonUnit uint8

const (
	hgCoreUnitSeason hgCoreSeasonUnit = iota
	hgCoreUnitPart
	hgCoreUnitIssue
	hgCoreUnitVolume
)

type hgCoreParsedSeason struct {
	albumID      string
	displayBase  string
	normBase     string
	seasonNum    int
	seasonUnit   hgCoreSeasonUnit
	seasonLabel  string
	explicit     bool
	bareBase     string
	bareNormBase string
	bareNum      int
}

type hgCoreSeasonMember[T any] struct {
	Item        T
	SeasonNum   int
	SeasonLabel string
	IsPrimary   bool
}

type hgCoreSeasonGroup[T any] struct {
	Key       string
	BaseTitle string
	Primary   hgCoreSeasonMember[T]
	Members   []hgCoreSeasonMember[T]
}

// hgCoreAlbumKey treats Hongguo's sentinel album id "0" as empty so unrelated
// single dramas never fold into one card (#978, #1110).
func hgCoreAlbumKey(id string) string {
	if id = strings.TrimSpace(id); id == "0" {
		return ""
	}
	return id
}

func hgCoreParseSeasonUnit(raw string) hgCoreSeasonUnit {
	for _, r := range raw {
		switch r {
		case '部':
			return hgCoreUnitPart
		case '期':
			return hgCoreUnitIssue
		case '辑':
			return hgCoreUnitVolume
		}
	}
	return hgCoreUnitSeason
}

func hgCoreFormatSeasonLabel(num int, unit hgCoreSeasonUnit) string {
	if num <= 0 {
		return ""
	}
	switch unit {
	case hgCoreUnitPart:
		return fmt.Sprintf("第%d部", num)
	case hgCoreUnitIssue:
		return fmt.Sprintf("第%d期", num)
	case hgCoreUnitVolume:
		return fmt.Sprintf("第%d辑", num)
	default:
		return fmt.Sprintf("第%d季", num)
	}
}

func hgCoreParseChineseOrArabicInt(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if n, err := strconv.Atoi(raw); err == nil {
		if n > 0 {
			return n
		}
		return 0
	}
	digits := map[rune]int{
		'零': 0, '〇': 0,
		'一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	total, cur := 0, 0
	for _, r := range raw {
		switch r {
		case '十':
			if cur == 0 {
				cur = 1
			}
			total += cur * 10
			cur = 0
		case '百':
			if cur == 0 {
				cur = 1
			}
			total += cur * 100
			cur = 0
		default:
			d, ok := digits[r]
			if !ok {
				return 0
			}
			cur = d
		}
	}
	total += cur
	if total <= 0 {
		return 0
	}
	return total
}

func hgCoreCleanDisplayBase(raw string) string {
	s := strings.TrimSpace(raw)
	for {
		prev := s
		s = strings.TrimSpace(s)
		s = strings.Trim(s, "《》\"'“”‘’")
		s = strings.TrimRight(s, "·:：-—_/ ")
		s = strings.TrimLeft(s, "·:：-—_/ ")
		if s == prev {
			break
		}
	}
	return s
}

func hgCoreNormSeasonBase(displayBase string) string {
	var b strings.Builder
	for _, r := range displayBase {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func hgCoreParseSeasonLabel(label string) (int, hgCoreSeasonUnit) {
	label = strings.TrimSpace(label)
	if label == "" {
		return 0, hgCoreUnitSeason
	}
	if m := hgCoreLabelCNSeasonRe.FindStringSubmatch(label); len(m) == 3 {
		return hgCoreParseChineseOrArabicInt(m[1]), hgCoreParseSeasonUnit(m[2])
	}
	if m := hgCoreLabelENSeasonRe.FindStringSubmatch(label); len(m) == 2 {
		return hgCoreParseChineseOrArabicInt(m[1]), hgCoreUnitSeason
	}
	return 0, hgCoreUnitSeason
}

func hgCoreExtractExplicitTitleSeason(rawTitle string) (base string, num int, unit hgCoreSeasonUnit, ok bool) {
	s := strings.TrimSpace(rawTitle)
	if s == "" {
		return "", 0, hgCoreUnitSeason, false
	}
	unquoted := strings.Trim(s, "《》\"'“”‘’")
	if all := hgCoreBracketSeasonRe.FindAllStringSubmatchIndex(unquoted, -1); len(all) > 0 {
		loc := all[len(all)-1]
		var n int
		u := hgCoreUnitSeason
		switch {
		case loc[2] >= 0:
			n = hgCoreParseChineseOrArabicInt(unquoted[loc[2]:loc[3]])
			if loc[4] >= 0 {
				u = hgCoreParseSeasonUnit(unquoted[loc[4]:loc[5]])
			}
		case loc[6] >= 0:
			n = hgCoreParseChineseOrArabicInt(unquoted[loc[6]:loc[7]])
		case loc[8] >= 0:
			n = hgCoreParseChineseOrArabicInt(unquoted[loc[8]:loc[9]])
		}
		if n > 0 {
			stripped := strings.TrimSpace(unquoted[:loc[0]] + " " + unquoted[loc[1]:])
			if clean := hgCoreCleanDisplayBase(stripped); clean != "" {
				return clean, n, u, true
			}
		}
	}
	if loc := hgCoreTailCNSeasonRe.FindStringSubmatchIndex(unquoted); loc != nil && loc[0] > 0 {
		n := hgCoreParseChineseOrArabicInt(unquoted[loc[2]:loc[3]])
		u := hgCoreParseSeasonUnit(unquoted[loc[4]:loc[5]])
		if n > 0 {
			if clean := hgCoreCleanDisplayBase(unquoted[:loc[0]]); clean != "" {
				return clean, n, u, true
			}
		}
	}
	if loc := hgCoreTailENSeasonRe.FindStringSubmatchIndex(unquoted); loc != nil && loc[0] > 0 {
		n := hgCoreParseChineseOrArabicInt(unquoted[loc[2]:loc[3]])
		if n > 0 {
			if clean := hgCoreCleanDisplayBase(unquoted[:loc[0]]); clean != "" {
				return clean, n, hgCoreUnitSeason, true
			}
		}
	}
	if loc := hgCoreTailSSeasonRe.FindStringSubmatchIndex(unquoted); loc != nil {
		cut := loc[0]
		if loc[2] >= 0 && loc[3] > loc[2] {
			cut = loc[3]
		}
		if cut > 0 {
			n := hgCoreParseChineseOrArabicInt(unquoted[loc[4]:loc[5]])
			if n > 0 {
				if clean := hgCoreCleanDisplayBase(unquoted[:cut]); clean != "" {
					return clean, n, hgCoreUnitSeason, true
				}
			}
		}
	}
	return hgCoreCleanDisplayBase(s), 0, hgCoreUnitSeason, false
}

func hgCoreParseSeasonInfo(title, seasonLabel, albumID string) hgCoreParsedSeason {
	p := hgCoreParsedSeason{
		albumID: hgCoreAlbumKey(albumID),
	}
	base, num, unit, explicitTitle := hgCoreExtractExplicitTitleSeason(title)
	p.displayBase = base
	p.normBase = hgCoreNormSeasonBase(base)
	if explicitTitle {
		p.explicit = true
		p.seasonNum = num
		p.seasonUnit = unit
		p.seasonLabel = hgCoreFormatSeasonLabel(num, unit)
	}
	label := strings.TrimSpace(seasonLabel)
	if label != "" {
		p.explicit = true
		lNum, lUnit := hgCoreParseSeasonLabel(label)
		if p.seasonNum == 0 && lNum > 0 {
			p.seasonNum = lNum
			p.seasonUnit = lUnit
		}
		if lNum > 0 {
			p.seasonLabel = hgCoreFormatSeasonLabel(lNum, lUnit)
		} else {
			p.seasonLabel = label
		}
	}
	if explicitTitle {
		return p
	}
	loc := hgCoreBareTrailingNumRe.FindStringSubmatchIndex(p.displayBase)
	if loc == nil || loc[0] == 0 || loc[3]-loc[2] > 2 {
		return p
	}
	n := hgCoreParseChineseOrArabicInt(p.displayBase[loc[2]:loc[3]])
	bare := hgCoreCleanDisplayBase(p.displayBase[:loc[0]])
	if bn := hgCoreNormSeasonBase(bare); bn != "" && n > 0 {
		if p.explicit && p.seasonNum == n {
			p.displayBase, p.normBase = bare, bn
		} else if !p.explicit {
			p.bareBase, p.bareNormBase, p.bareNum = bare, bn, n
		}
	}
	return p
}

// hgCoreGroupBySeason folds multi-season Hongguo track entries into one drama
// group positioned at the group's first entry, mirroring desktop hgGroupBySeason (#978).
func hgCoreGroupBySeason[T any](items []T, meta func(T) (id, title, seasonLabel, albumID string)) []hgCoreSeasonGroup[T] {
	n := len(items)
	if n == 0 {
		return nil
	}
	ids := make([]string, n)
	parsed := make([]hgCoreParsedSeason, n)
	explicitBases := map[string]bool{}
	type suffix struct {
		base string
		num  int
	}
	titles := map[suffix]bool{}
	titleOwner := map[string]int{}
	for i, it := range items {
		id, title, seasonLabel, albumID := meta(it)
		ids[i] = id
		p := hgCoreParseSeasonInfo(title, seasonLabel, albumID)
		parsed[i] = p
		switch {
		case p.explicit:
			explicitBases[p.normBase] = true
		case p.bareNum > 1:
			titles[suffix{p.bareNormBase, p.bareNum}] = true
		case strings.TrimRight(p.normBase, "0123456789") == p.normBase:
			titleOwner[p.normBase] = i
		}
	}

	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra == rb || (parsed[ra].albumID != "" && parsed[rb].albumID != "" && parsed[ra].albumID != parsed[rb].albumID) {
			return
		}
		if ra > rb {
			ra, rb = rb, ra
		}
		parent[rb] = ra
		if parsed[ra].albumID == "" {
			parsed[ra].albumID = parsed[rb].albumID
		}
	}

	albumOwner := map[string]int{}
	for i := range n {
		p := &parsed[i]
		if p.albumID != "" {
			if prev, ok := albumOwner[p.albumID]; ok {
				union(prev, i)
			} else {
				albumOwner[p.albumID] = i
			}
		}
		titleKey := p.normBase
		if !explicitBases[titleKey] {
			base, num := p.bareNormBase, p.bareNum
			original, found := titleOwner[base]
			sameAlbum := found && p.albumID != "" && parsed[original].albumID == p.albumID
			sequence := num > 1 && found && (num == 2 || titles[suffix{base, num - 1}] || titles[suffix{base, num + 1}])
			if base == "" || !(explicitBases[base] || sameAlbum || sequence) {
				continue
			}
			titleKey = base
			p.displayBase, p.normBase, p.seasonNum = p.bareBase, base, num
		}
		if titleKey != "" {
			if prev, ok := titleOwner[titleKey]; ok {
				union(prev, i)
			} else {
				titleOwner[titleKey] = i
			}
		}
	}

	compIdx := map[int]int{}
	var components [][]int
	for i := range n {
		root := find(i)
		ci, ok := compIdx[root]
		if !ok {
			ci = len(components)
			compIdx[root] = ci
			components = append(components, nil)
		}
		components[ci] = append(components[ci], i)
	}

	out := make([]hgCoreSeasonGroup[T], 0, len(components))
	for _, idxs := range components {
		primaryOrig := idxs[0]
		if len(idxs) == 1 {
			p := parsed[primaryOrig]
			m := hgCoreSeasonMember[T]{
				Item:        items[primaryOrig],
				SeasonNum:   p.seasonNum,
				SeasonLabel: p.seasonLabel,
				IsPrimary:   true,
			}
			key := ids[primaryOrig]
			if key == "" {
				key = fmt.Sprintf("item:%d", primaryOrig)
			}
			out = append(out, hgCoreSeasonGroup[T]{
				Key:       key,
				BaseTitle: firstNonEmptyString(p.displayBase, "未命名剧集"),
				Primary:   m,
				Members:   []hgCoreSeasonMember[T]{m},
			})
			continue
		}

		groupUnit := hgCoreUnitSeason
		hasSeason1 := false
		albumKey := ""
		normKey := ""
		baseTitle := ""
		for _, i := range idxs {
			p := parsed[i]
			if p.seasonUnit != hgCoreUnitSeason && groupUnit == hgCoreUnitSeason {
				groupUnit = p.seasonUnit
			}
			if p.seasonNum == 1 {
				hasSeason1 = true
			}
			if albumKey == "" && p.albumID != "" {
				albumKey = p.albumID
			}
			if normKey == "" && p.normBase != "" {
				normKey = p.normBase
			}
			if p.displayBase != "" && (baseTitle == "" || (p.explicit && len(p.displayBase) < len(baseTitle))) {
				baseTitle = p.displayBase
			}
		}

		members := make([]hgCoreSeasonMember[T], 0, len(idxs))
		implicitAssigned := false
		for _, i := range idxs {
			p := parsed[i]
			num := p.seasonNum
			label := p.seasonLabel
			if num == 0 && !hasSeason1 && !implicitAssigned {
				num = 1
				implicitAssigned = true
			}
			if label == "" && num > 0 {
				label = hgCoreFormatSeasonLabel(num, groupUnit)
			}
			members = append(members, hgCoreSeasonMember[T]{
				Item:        items[i],
				SeasonNum:   num,
				SeasonLabel: label,
				IsPrimary:   i == primaryOrig,
			})
		}

		slices.SortStableFunc(members, func(a, b hgCoreSeasonMember[T]) int {
			an, bn := a.SeasonNum, b.SeasonNum
			switch {
			case an > 0 && bn > 0:
				return cmp.Compare(an, bn)
			case an > 0:
				return -1
			case bn > 0:
				return 1
			default:
				return 0
			}
		})
		for i := range members {
			if members[i].SeasonLabel == "" {
				members[i].SeasonLabel = hgCoreFormatSeasonLabel(i+1, groupUnit)
			}
			if members[i].SeasonNum <= 0 {
				members[i].SeasonNum = i + 1
			}
		}

		primary := members[0]
		for _, m := range members {
			if m.IsPrimary {
				primary = m
				break
			}
		}

		var key string
		switch {
		case albumKey != "":
			key = "album:" + albumKey
		case normKey != "":
			key = "title:" + normKey
		default:
			key = "id:" + ids[primaryOrig]
		}

		out = append(out, hgCoreSeasonGroup[T]{
			Key:       key,
			BaseTitle: firstNonEmptyString(baseTitle, "未命名剧集"),
			Primary:   primary,
			Members:   members,
		})
	}
	return out
}

type hgCoreWatchStatus uint8

const (
	hgCoreStatusNew hgCoreWatchStatus = iota
	hgCoreStatusWatching
	hgCoreStatusDone
	hgCoreStatusFollowed // 已看完, with a new season reserved
)

func (s hgCoreWatchStatus) label() string {
	return [...]string{"查看剧集", "继续观看", "已看完", "已看完"}[s]
}

func (s hgCoreWatchStatus) code() string {
	return [...]string{"new", "watching", "done", "followed"}[s]
}

func hgCoreEntryPartWay(e hg.WatchEntry) bool {
	if e.EpisodeIndex <= 0 {
		return false
	}
	if !hgCoreSeriesDone(e) {
		return true
	}
	return e.Position > 0 && !e.Finished && !hg.PlayedThrough(e.Position, e.Duration)
}

func hgCoreEntryStatus(e hg.WatchEntry) hgCoreWatchStatus {
	if e.EpisodeIndex <= 0 {
		return hgCoreStatusNew
	}
	if e.Rewatching() || hgCoreSeriesDone(e) && !hgCoreEntryPartWay(e) {
		return hgCoreStatusDone
	}
	return hgCoreStatusWatching
}

func hgCoreGroupStatus(entries []hg.WatchEntry, hasUpcomingReservation bool) hgCoreWatchStatus {
	if len(entries) == 0 {
		return hgCoreStatusNew
	}
	started := false
	allDone := true
	for _, e := range entries {
		if e.EpisodeIndex > 0 {
			started = true
		}
		if !hgCoreSeriesDone(e) {
			allDone = false
		}
	}
	if allDone {
		if hasUpcomingReservation {
			return hgCoreStatusFollowed
		}
		return hgCoreStatusDone
	}
	if started {
		return hgCoreStatusWatching
	}
	return hgCoreStatusNew
}

// hgCorePickActiveMember chooses which season a folded track card opens on:
// an in-progress season wins over finished seasons, otherwise the latest
// updated/finished season, or the group's default primary when unstarted.
func hgCorePickActiveMember[T any](g hgCoreSeasonGroup[T], entryOf func(T) hg.WatchEntry) hgCoreSeasonMember[T] {
	if len(g.Members) <= 1 {
		return g.Primary
	}
	var bestWatching *hgCoreSeasonMember[T]
	var bestWatchingAt time.Time
	for i := range g.Members {
		e := entryOf(g.Members[i].Item)
		if e.EpisodeIndex > 0 && !hgCoreSeriesDone(e) {
			if bestWatching == nil || e.UpdatedAt.After(bestWatchingAt) || (e.UpdatedAt.Equal(bestWatchingAt) && g.Members[i].SeasonNum > bestWatching.SeasonNum) {
				m := g.Members[i]
				bestWatching = &m
				bestWatchingAt = e.UpdatedAt
			}
		}
	}
	if bestWatching != nil {
		return *bestWatching
	}
	// If some seasons are finished and others not yet started, point to the first unfinished season.
	anyDone := false
	for _, m := range g.Members {
		if hgCoreSeriesDone(entryOf(m.Item)) {
			anyDone = true
			break
		}
	}
	if anyDone {
		for _, m := range g.Members {
			if !hgCoreSeriesDone(entryOf(m.Item)) {
				return m
			}
		}
		// All finished: the season watched again last, else the latest one.
		pick := g.Members[len(g.Members)-1]
		var at time.Time
		for _, m := range g.Members {
			if e := entryOf(m.Item); e.Rewatching() && e.UpdatedAt.After(at) {
				pick, at = m, e.UpdatedAt
			}
		}
		return pick
	}
	return g.Primary
}

func hgCoreWatchSubtitle(status hgCoreWatchStatus, activeEntry hg.WatchEntry, seasonLabel string, seasonCount int) string {
	multi := seasonCount > 1
	switch status {
	case hgCoreStatusWatching:
		if activeEntry.EpisodeIndex > 0 {
			epText := "继续观看 · 第" + strconv.Itoa(activeEntry.EpisodeIndex) + "集"
			if multi && seasonLabel != "" {
				return seasonLabel + " · " + epText
			}
			return epText
		}
		if multi && seasonLabel != "" {
			return seasonLabel + " · 继续观看"
		}
		return "继续观看"
	case hgCoreStatusDone, hgCoreStatusFollowed:
		if activeEntry.Rewatching() {
			text := "已看完 · 重温第" + strconv.Itoa(activeEntry.EpisodeIndex) + "集"
			if multi && seasonLabel != "" {
				return seasonLabel + " · " + text
			}
			return text
		}
		text := "已看完"
		if status == hgCoreStatusFollowed {
			text += " · 新季已预约"
		}
		if multi {
			return fmt.Sprintf("共%d季 · %s", seasonCount, text)
		}
		return text
	default:
		if multi {
			return fmt.Sprintf("共%d季 · 查看剧集", seasonCount)
		}
		return "查看剧集"
	}
}

func (h *hongguoMode) foldedTrackCard(
	g hgCoreSeasonGroup[hgMergedFav],
	hasFQ bool,
	hasUpcoming bool,
) MediaCard {
	entries := make([]hg.WatchEntry, 0, len(g.Members))
	inHG, inFQ := false, false
	contentType := 0
	for _, m := range g.Members {
		entries = append(entries, m.Item.entry)
		inHG = inHG || m.Item.inHG
		inFQ = inFQ || m.Item.inFQ
		contentType = cmp.Or(contentType, m.Item.contentType)
	}
	active := hgCorePickActiveMember(g, func(r hgMergedFav) hg.WatchEntry { return r.entry })
	status := hgCoreGroupStatus(entries, hasUpcoming)
	multi := len(g.Members) > 1

	card := h.entryCard(active.Item.entry)
	if multi {
		card.Title = g.BaseTitle
	}
	if contentType > 0 {
		card.Extra["contentType"] = contentType
	}
	card.Subtitle = hgCoreWatchSubtitle(status, active.Item.entry, active.SeasonLabel, len(g.Members))
	card.Extra["watchStatus"] = status.label()
	card.Extra["watchStatusCode"] = status.code()

	sourceBadge := ""
	if hasFQ {
		switch {
		case inHG && inFQ:
			sourceBadge = "两端"
			card.Extra["favSource"] = "both"
		case inFQ:
			sourceBadge = "番茄"
			card.Extra["favSource"] = "fanqie"
			card.Extra["fanqieOnly"] = true
		default:
			sourceBadge = "红果"
			card.Extra["favSource"] = "hongguo"
		}
	}

	if multi {
		seasonBadge := fmt.Sprintf("共%d季", len(g.Members))
		if sourceBadge != "" {
			card.Badge = seasonBadge + " · " + sourceBadge
		} else {
			card.Badge = seasonBadge
		}
		card.Extra["seasonCount"] = len(g.Members)
		card.Extra["trackedPrimarySeasonLabel"] = active.SeasonLabel
		tracked := make([]map[string]any, 0, len(g.Members))
		for _, m := range g.Members {
			me := m.Item.entry
			mStatus := hgCoreEntryStatus(me)
			tracked = append(tracked, map[string]any{
				"id":            me.SeriesID,
				"title":         me.Title,
				"label":         m.SeasonLabel,
				"seasonNumber":  m.SeasonNum,
				"episode":       me.EpisodeIndex,
				"totalEpisodes": me.EpisodeCount,
				"cover":         h.e.ImageURL(ModeHongguo, me.CoverURL),
				"subtitle":      hgCoreWatchSubtitle(mStatus, me, "", 1),
				"watchStatus":   mStatus.label(),
				"resume":        m.Item.resume || me.SeriesID == active.Item.entry.SeriesID,
			})
		}
		card.Extra["trackedSeasons"] = tracked
	} else if sourceBadge != "" {
		card.Badge = sourceBadge
	} else {
		card.Badge = status.label()
	}
	return card
}

// localSiblingSeasons finds seasons of s already known in local watch history /
// favorites, so multi-season dramas imported from backup still expose season
// switching even when upstream Seasons() is unavailable.
func (h *hongguoMode) localSiblingSeasons(s hg.Series) []hg.Season {
	if h.hist == nil || s.ID == "" {
		return nil
	}
	seen := map[string]hg.WatchEntry{}
	var all []hg.WatchEntry
	addEntry := func(e hg.WatchEntry) {
		if e.SeriesID == "" {
			return
		}
		if prev, ok := seen[e.SeriesID]; ok {
			if e.Title != "" && prev.Title == "" {
				prev.Title = e.Title
			}
			if hgCoreAlbumKey(e.AlbumID) != "" && hgCoreAlbumKey(prev.AlbumID) == "" {
				prev.AlbumID = e.AlbumID
			}
			if e.EpisodeCount > prev.EpisodeCount {
				prev.EpisodeCount = e.EpisodeCount
			}
			if e.CoverURL != "" && prev.CoverURL == "" {
				prev.CoverURL = e.CoverURL
			}
			seen[e.SeriesID] = prev
			return
		}
		seen[e.SeriesID] = e
		all = append(all, e)
	}
	for _, e := range h.hist.Favorites() {
		addEntry(e)
	}
	for _, e := range h.hist.Recent() {
		addEntry(e)
	}
	addEntry(hg.WatchEntry{
		SeriesID:     s.ID,
		AlbumID:      s.AlbumID,
		Title:        s.Title,
		CoverURL:     s.CoverURL,
		EpisodeCount: s.EpisodeCount,
	})
	for i := range all {
		all[i] = seen[all[i].SeriesID]
	}
	groups := hgCoreGroupBySeason(all, func(e hg.WatchEntry) (string, string, string, string) {
		return e.SeriesID, e.Title, "", e.AlbumID
	})
	for _, g := range groups {
		if len(g.Members) < 2 {
			continue
		}
		containsTarget := slices.ContainsFunc(g.Members, func(m hgCoreSeasonMember[hg.WatchEntry]) bool {
			return m.Item.SeriesID == s.ID
		})
		if !containsTarget {
			continue
		}
		out := make([]hg.Season, 0, len(g.Members))
		for _, m := range g.Members {
			out = append(out, hg.Season{
				SeriesID:      m.Item.SeriesID,
				Title:         m.Item.Title,
				Label:         m.SeasonLabel,
				CoverURL:      m.Item.CoverURL,
				EpisodeCount:  m.Item.EpisodeCount,
				ReleaseStatus: hg.ReleaseFinished,
				Current:       m.Item.SeriesID == s.ID,
			})
		}
		return out
	}
	return nil
}
