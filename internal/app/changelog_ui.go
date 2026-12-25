package app

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// changelogItem is one top-level release highlight and any indented sub-bullets
// under it in CHANGELOG.md.
type changelogItem struct {
	Summary string
	Details []string
}

// changelogRelease is one parsed version section from CHANGELOG.md.
type changelogRelease struct {
	Version string
	Date    string
	Items   []changelogItem
}

var embeddedChangelogStore struct {
	mu       sync.RWMutex
	raw      string
	releases []changelogRelease
}

// SetEmbeddedChangelog registers the build-embedded CHANGELOG.md text so the
// desktop Settings dialog can display and search historical release notes
// offline. Called from root package main init().
func SetEmbeddedChangelog(raw string) {
	parsed := parseChangelog(raw)
	embeddedChangelogStore.mu.Lock()
	embeddedChangelogStore.raw = raw
	embeddedChangelogStore.releases = parsed
	embeddedChangelogStore.mu.Unlock()
}

func embeddedChangelogReleases() []changelogRelease {
	embeddedChangelogStore.mu.RLock()
	releases := embeddedChangelogStore.releases
	embeddedChangelogStore.mu.RUnlock()
	return releases
}

// parseChangelog parses markdown release sections from CHANGELOG.md.
// Supported headings include:
//   - "## 0.3.2"
//   - "## [0.3.2] - 2026-12-10"
//   - "## v0.3.2 (2026-12-10)"
//   - "## 0.3.2 — 2026-12-10"
func parseChangelog(raw string) []changelogRelease {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var (
		out    []changelogRelease
		cur    *changelogRelease
		curCat string
	)
	flush := func() {
		if cur != nil && (cur.Version != "" || len(cur.Items) > 0) {
			out = append(out, *cur)
		}
		cur = nil
		curCat = ""
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			flush()
			ver, date := parseChangelogHeading(strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")))
			if ver == "" {
				continue
			}
			cur = &changelogRelease{Version: ver, Date: date}
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(trimmed, "### ") {
			curCat = cleanChangelogInline(strings.TrimSpace(strings.TrimPrefix(trimmed, "### ")))
			continue
		}
		indent := countLeadingSpaces(line)
		if text, ok := trimBulletPrefix(trimmed); ok {
			cleaned := cleanChangelogInline(text)
			if cleaned == "" {
				continue
			}
			if indent >= 2 && len(cur.Items) > 0 {
				last := &cur.Items[len(cur.Items)-1]
				last.Details = append(last.Details, cleaned)
				continue
			}
			if curCat != "" && !strings.HasPrefix(cleaned, curCat) {
				cleaned = curCat + "：" + cleaned
			}
			cur.Items = append(cur.Items, changelogItem{Summary: cleaned})
			continue
		}
		// Continuation paragraph line attached to the previous bullet.
		if len(cur.Items) > 0 {
			cleaned := cleanChangelogInline(trimmed)
			if cleaned != "" {
				last := &cur.Items[len(cur.Items)-1]
				if len(last.Details) > 0 {
					last.Details[len(last.Details)-1] += " " + cleaned
				} else {
					last.Summary += " " + cleaned
				}
			}
		}
	}
	flush()
	return out
}

func parseChangelogHeading(head string) (version, date string) {
	head = strings.TrimSpace(head)
	if head == "" {
		return "", ""
	}
	// Strip markdown link target if heading uses "[0.3.2](https://...) - date".
	if strings.HasPrefix(head, "[") {
		if closeIdx := strings.IndexByte(head, ']'); closeIdx > 1 {
			ver := strings.TrimSpace(head[1:closeIdx])
			rest := strings.TrimSpace(head[closeIdx+1:])
			if strings.HasPrefix(rest, "(") {
				if endParen := strings.IndexByte(rest, ')'); endParen >= 0 {
					rest = strings.TrimSpace(rest[endParen+1:])
				}
			}
			return normalizeChangelogVersion(ver), extractChangelogDate(rest)
		}
	}
	for _, sep := range []string{" - ", " — ", " – ", " | "} {
		if v, d, ok := strings.Cut(head, sep); ok {
			return normalizeChangelogVersion(v), extractChangelogDate(d)
		}
	}
	if i := strings.IndexByte(head, '('); i > 0 && strings.HasSuffix(head, ")") {
		v := strings.TrimSpace(head[:i])
		d := strings.TrimSpace(head[i+1 : len(head)-1])
		return normalizeChangelogVersion(v), extractChangelogDate(d)
	}
	fields := strings.Fields(head)
	if len(fields) >= 2 {
		return normalizeChangelogVersion(fields[0]), extractChangelogDate(strings.Join(fields[1:], " "))
	}
	return normalizeChangelogVersion(head), ""
}

func normalizeChangelogVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, "[]")
	v = strings.TrimSpace(v)
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		v = v[1:]
	}
	return v
}

func extractChangelogDate(rest string) string {
	rest = strings.TrimSpace(rest)
	rest = strings.TrimLeft(rest, "-—–|: ")
	rest = strings.TrimSpace(rest)
	rest = strings.Trim(rest, "()")
	return strings.TrimSpace(rest)
}

func countLeadingSpaces(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 2
		default:
			return n
		}
	}
	return n
}

func trimBulletPrefix(s string) (string, bool) {
	for _, prefix := range []string{"- ", "* ", "+ ", "• "} {
		if strings.HasPrefix(s, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(s, prefix)), true
		}
	}
	return "", false
}

// cleanChangelogInline removes markdown inline code backticks and keeps text
// readable while preserving bold markers for splitChangelogLead when present.
func cleanChangelogInline(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "`", "")
	return s
}

// splitChangelogLead splits "**Lead**：body" or "**Lead**: body" into a styled
// bold heading and body text, stripping any remaining "**" markers.
func splitChangelogLead(s string) (lead, body string) {
	if strings.HasPrefix(s, "**") {
		if end := strings.Index(s[2:], "**"); end > 0 {
			lead = strings.TrimSpace(s[2 : 2+end])
			rest := strings.TrimSpace(s[4+end:])
			for _, sep := range []string{"：", ":"} {
				if strings.HasPrefix(rest, sep) {
					rest = strings.TrimSpace(strings.TrimPrefix(rest, sep))
					break
				}
			}
			body = strings.ReplaceAll(rest, "**", "")
			return lead, body
		}
	}
	return "", strings.ReplaceAll(s, "**", "")
}

func changelogTokens(query string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	return fields
}

func matchesAllTokens(haystack string, tokens []string) bool {
	if len(tokens) == 0 {
		return true
	}
	low := strings.ToLower(haystack)
	for _, tok := range tokens {
		if !strings.Contains(low, tok) {
			return false
		}
	}
	return true
}

// filterChangelog filters releases by optional exact version and multi-token
// keyword query. When a query is active, only releases and items matching all
// tokens are returned; if a release header matches all tokens, all its items
// stay visible.
func filterChangelog(releases []changelogRelease, version, query string) (matched []changelogRelease, itemHits int) {
	verFilter := normalizeChangelogVersion(version)
	tokens := changelogTokens(query)
	for _, rel := range releases {
		if verFilter != "" && rel.Version != verFilter {
			continue
		}
		if len(tokens) == 0 {
			matched = append(matched, rel)
			itemHits += changelogReleaseItemCount(rel)
			continue
		}
		headerHay := rel.Version + " v" + rel.Version + " " + rel.Date
		if matchesAllTokens(headerHay, tokens) {
			matched = append(matched, rel)
			itemHits += changelogReleaseItemCount(rel)
			continue
		}
		var kept []changelogItem
		for _, it := range rel.Items {
			summaryPlain := strings.ReplaceAll(it.Summary, "**", "")
			summaryMatch := matchesAllTokens(headerHay+" "+summaryPlain, tokens)
			if summaryMatch {
				kept = append(kept, it)
				if len(it.Details) > 0 {
					itemHits += len(it.Details)
				} else {
					itemHits++
				}
				continue
			}
			var matchedDetails []string
			for _, det := range it.Details {
				detPlain := strings.ReplaceAll(det, "**", "")
				if matchesAllTokens(headerHay+" "+summaryPlain+" "+detPlain, tokens) {
					matchedDetails = append(matchedDetails, det)
				}
			}
			if len(matchedDetails) > 0 {
				kept = append(kept, changelogItem{
					Summary: it.Summary,
					Details: matchedDetails,
				})
				itemHits += len(matchedDetails)
			}
		}
		if len(kept) > 0 {
			matched = append(matched, changelogRelease{
				Version: rel.Version,
				Date:    rel.Date,
				Items:   kept,
			})
		}
	}
	return matched, itemHits
}

func changelogReleaseItemCount(rel changelogRelease) int {
	n := 0
	for _, it := range rel.Items {
		if len(it.Details) > 0 {
			n += len(it.Details)
		} else {
			n++
		}
	}
	return n
}

// openChangelog switches to the Settings modal showing the in-app historical
// changelog viewer.
func (a *app) openChangelog() {
	a.upd.dialogOpen = false
	a.openSettings(settingsAbout)
	a.upd.changelogOpen = true
}

// changelogSettingsRow renders the discoverable Settings entry under
// 备份与关于 → 关于与更新 (and in Settings global search).
func (a *app) changelogSettingsRow(c *ui.Context, row func(string, string, func())) {
	releases := embeddedChangelogReleases()
	note := "查看历次更新的新增功能、交互调整与问题修复，支持关键词检索"
	if len(releases) > 0 {
		note = fmt.Sprintf("收录 %d 个版本的完整更新说明，支持按版本浏览与关键词检索", len(releases))
	}
	row("历史更新日志", note, func() {
		if ui.Button(c.Key("open-changelog"), tl("查看更新日志")).Clicked() {
			a.upd.changelogOpen = true
		}
	})
}

// changelogSettingsView renders the two-pane historical changelog viewer
// inside the Settings modal: top keyword search bar, left version selector,
// and right scrollable release cards.
func (a *app) changelogSettingsView(c *ui.Context) {
	all := embeddedChangelogReleases()
	q := strings.TrimSpace(a.upd.changelogQuery)
	sidebarReleases, _ := filterChangelog(all, "", q)
	shownReleases, itemHits := filterChangelog(all, a.upd.changelogVersion, q)
	curVer := normalizeChangelogVersion(mygo.App.Version())

	// If the previously selected version has no matches for the active query,
	// reset to "全部版本" so results remain visible immediately.
	if a.upd.changelogVersion != "" && len(shownReleases) == 0 && len(sidebarReleases) > 0 {
		a.upd.changelogVersion = ""
		shownReleases, itemHits = filterChangelog(all, "", q)
	}

	ui.Column(c.Key("changelog-viewer")).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		// Header bar: Back to Settings, Title + count, Search input, Close
		ui.Row(c.Key("changelog-head")).Height(54).AlignItems(ui.Center).Padding(0, 18, 0, 16).Gap(10).Children(func() {
			backBtn := ui.ButtonBase(c.Key("changelog-back")).Row().Height(30).PaddingX(10).Gap(5).Radius(8).
				AlignItems(ui.Center).FocusRing(false).Border(1, pal.hairline).Label(tl("返回设置"))
			backBtn.Background(onOff(backBtn.Hovered() || backBtn.FocusVisible(), pal.press, pal.hover))
			backBtn.Children(func() {
				ui.Icon(c, iconBack).Size(14, 14).TextColor(pal.muted)
				ui.Text(c, tl("返回设置")).FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine()
			})
			if backBtn.Clicked() {
				a.upd.changelogOpen = false
			}

			ui.Text(c, tl("历史更新日志")).FontSize(15).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine()
			if len(all) > 0 {
				ui.Row(c).Height(21).PaddingX(8).Radius(6).AlignItems(ui.Center).Background(pal.press).Children(func() {
					ui.Text(c, tl(fmt.Sprintf("%d 个版本", len(all)))).FontSize(11).FontWeight(500).TextColor(pal.muted).SingleLine()
				})
			}

			ui.Spacer(c)

			ui.Row(c.Key("changelog-search-wrap")).Width(248).Height(32).PaddingX(10).Gap(6).Radius(8).AlignItems(ui.Center).
				Background(pal.searchTint).Border(1, onOff(c.Focused(a.upd.changelogBox), pal.focusBorder, pal.searchBorder)).Children(func() {
				ui.Icon(c, iconSearch).Size(13, 13).TextColor(pal.muted)
				ui.TextInputBase(c.Key("changelog-search"), &a.upd.changelogQuery).Bind(&a.upd.changelogBox).Grow(1).MinWidth(0).
					Placeholder(tl("搜索功能，如「隐身」「分屏」「下载」")).FontSize(12).Label(tl("搜索更新日志"))
				if a.upd.changelogQuery != "" {
					if iconButton(c.Key("changelog-search-clear"), iconClose, 11, pal.muted, "清空搜索").Clicked() {
						a.upd.changelogQuery = ""
					}
				}
			})

			if iconButton(c.Key("changelog-close"), iconClose, 16, pal.muted, "关闭设置").Clicked() {
				a.upd.changelogOpen = false
				a.settingsOpen = false
			}
		})
		ui.Box(c).Height(1).Background(pal.hairline)

		if len(all) == 0 {
			ui.Column(c.Key("changelog-empty")).Grow(1).Center().Padding(24).Gap(8).Children(func() {
				ui.Text(c, tl("当前构建未包含历史更新日志")).FontSize(13.5).TextColor(pal.muted)
			})
			return
		}

		ui.Row(c.Key("changelog-split")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			// Left version selector column
			ui.Column(c.Key("changelog-ver-nav")).Width(164).Padding(12, 10, 12, 10).Gap(4).
				Background(onOff(pal.dark, pal.raised, pal.bg)).Children(func() {
				allOn := a.upd.changelogVersion == ""
				allBtn := ui.ButtonBase(c.Key("cl-ver-all")).Row().Height(32).Padding(0, 10, 0, 8).Gap(6).Radius(8).
					AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(tl("全部版本"))
				switch {
				case allOn:
					allBtn.Background(pal.press)
				case allBtn.Hovered() || allBtn.FocusVisible():
					allBtn.Background(pal.hover)
				}
				allBtn.Children(func() {
					ui.Box(c).Width(3).Height(15).Radius(2).Background(onOff(allOn, pal.accent, ui.Transparent))
					ui.Text(c, tl("全部版本")).FontSize(12.5).FontWeight(boldWeight(onOff(allOn, 600, 500))).
						TextColor(onOff(allOn, pal.strong, pal.muted)).Grow(1).SingleLine()
					rawText(c, fmt.Sprint(len(sidebarReleases))).FontSize(11).TextColor(pal.faint).SingleLine()
				})
				if allBtn.Clicked() {
					a.upd.changelogVersion = ""
				}

				ui.Box(c).Height(1).Margin(4, 4, 4, 4).Background(pal.hairline)

				ui.Scroll(c.Key("cl-ver-scroll")).Grow(1).MinHeight(0).Gap(2).Children(func() {
					for _, rel := range sidebarReleases {
						on := a.upd.changelogVersion == rel.Version
						verText := "v" + rel.Version
						vb := ui.ButtonBase(c.Key("cl-ver:"+rel.Version)).Row().Height(30).Padding(0, 8, 0, 8).Gap(6).Radius(7).
							AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(rawStr(verText))
						switch {
						case on:
							vb.Background(pal.press)
						case vb.Hovered() || vb.FocusVisible():
							vb.Background(pal.hover)
						}
						vb.Children(func() {
							ui.Box(c).Width(3).Height(14).Radius(2).Background(onOff(on, pal.accent, ui.Transparent))
							rawText(c, verText).FontSize(12.5).FontWeight(boldWeight(onOff(on, 600, 500))).
								TextColor(onOff(on, pal.strong, pal.text)).Grow(1).Shrink(1).MinWidth(0).SingleLine()
							if curVer != "" && rel.Version == curVer {
								ui.Box(c).Size(6, 6).Radius(3).Background(pal.accent)
							} else if q != "" {
								rawText(c, fmt.Sprint(changelogReleaseItemCount(rel))).FontSize(10.5).TextColor(pal.accent).SingleLine()
							}
						})
						if vb.Clicked() {
							a.upd.changelogVersion = rel.Version
						}
					}
				})
			})

			ui.Box(c).Width(1).Background(pal.hairline)

			// Right release cards scroll pane
			scrollKey := "cl-body:" + a.upd.changelogVersion + ":" + q
			ui.Scroll(c.Key(scrollKey)).Grow(1).MinWidth(0).MinHeight(0).Padding(14, 22, 22, 22).Gap(14).Children(func() {
				if q != "" {
					ui.Row(c.Key("cl-search-banner")).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, tl(fmt.Sprintf("匹配 %d 个版本，共 %d 条更新记录", len(shownReleases), itemHits))).
							FontSize(12).TextColor(pal.muted).Grow(1)
						if a.upd.changelogVersion != "" {
							if ui.Button(c.Key("cl-show-all-vers"), tl("查看全部匹配版本")).Clicked() {
								a.upd.changelogVersion = ""
							}
						}
					})
				}

				if len(shownReleases) == 0 {
					ui.Column(c.Key("cl-no-hits")).Padding(36, 12).Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, tl("没有匹配的更新记录")).FontSize(13.5).TextColor(pal.muted)
						if q != "" {
							if ui.Button(c.Key("cl-clear-empty"), tl("清空搜索")).Clicked() {
								a.upd.changelogQuery = ""
								a.upd.changelogVersion = ""
							}
						}
					})
					return
				}

				for _, rel := range shownReleases {
					a.changelogReleaseCard(c, rel, curVer != "" && rel.Version == curVer)
				}
			})
		})
	})
}

func (a *app) changelogReleaseCard(c *ui.Context, rel changelogRelease, isCurrent bool) {
	ui.Column(c.Key("cl-card:"+rel.Version)).Radius(12).Background(pal.hover).Border(1, pal.hairline).
		Padding(14, 16, 14, 16).Gap(10).Children(func() {
		// Card header: version badge + optional date + current tag
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Height(24).PaddingX(9).Radius(7).AlignItems(ui.Center).Background(pal.accent.Alpha(0.14)).Children(func() {
				rawText(c, "v"+rel.Version).FontSize(13).FontWeight(boldWeight(700)).TextColor(pal.accent).SingleLine()
			})
			if rel.Date != "" {
				rawText(c, rel.Date).FontSize(12).TextColor(pal.muted).SingleLine()
			}
			if isCurrent {
				ui.Row(c).Height(20).PaddingX(7).Radius(5).AlignItems(ui.Center).Background(tvOKColor.Alpha(0.14)).Children(func() {
					ui.Text(c, tl("当前版本")).FontSize(11).FontWeight(boldWeight(600)).TextColor(tvOKColor).SingleLine()
				})
			}
			ui.Spacer(c)
			ui.Text(c, tl(fmt.Sprintf("%d 项", changelogReleaseItemCount(rel)))).FontSize(11.5).TextColor(pal.faint).SingleLine()
		})

		ui.Box(c).Height(1).Background(pal.hairline)

		for i, it := range rel.Items {
			ui.Column(c.Key(fmt.Sprintf("item:%d", i))).Gap(6).Children(func() {
				lead, body := splitChangelogLead(it.Summary)
				ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(pal.accent).Margin(6, 0, 0, 0).Shrink(0)
					if lead != "" && body != "" {
						ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
							rawText(c, lead).FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.strong)
							rawText(c, body).FontSize(12.5).TextColor(pal.text)
						})
					} else {
						txt := body
						if lead != "" {
							txt = lead
						}
						rawText(c, txt).FontSize(13).FontWeight(boldWeight(onOff(len(it.Details) > 0, 600, 400))).TextColor(onOff(len(it.Details) > 0, pal.strong, pal.text)).Grow(1).Shrink(1).MinWidth(0)
					}
				})
				for j, det := range it.Details {
					dLead, dBody := splitChangelogLead(det)
					ui.Row(c.Key(fmt.Sprintf("det:%d", j))).PaddingStart(16).Gap(7).AlignItems(ui.Start).Children(func() {
						ui.Box(c).Size(4, 4).Radius(2).Background(pal.faint).Margin(7, 0, 0, 0).Shrink(0)
						if dLead != "" && dBody != "" {
							ui.Column(c).Gap(1).Grow(1).Shrink(1).MinWidth(0).Children(func() {
								rawText(c, dLead).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.text)
								rawText(c, dBody).FontSize(12).TextColor(pal.muted)
							})
						} else {
							txt := dBody
							if dLead != "" {
								txt = dLead
							}
							rawText(c, txt).FontSize(12.5).TextColor(pal.muted).Grow(1).Shrink(1).MinWidth(0)
						}
					})
				}
			})
		}
	})
}
