package app

import (
	"cmp"
	"slices"
	"unicode"
	"unicode/utf8"

	"douyin/internal/hub"
)

// quick_channels.go lists the 分区 that open in one step: by the keys of
// 快捷键 → 快速打开分区 / 模式 (#1178, #1364), and in the panel a right click on
// + opens (#1346, browser_tabs_quick.go).

// quickChannels are the modes and plugins switched on in 频道与账号, in
// their order there.
func (a *app) quickChannels() []appMode {
	a.ensurePluginRegistry()
	return a.modes.shown()
}

// countChannelUse counts m opened, not in 无痕模式.
func (a *app) countChannelUse(m appMode) {
	if a.incognito {
		return
	}
	if a.browser.channelUses == nil {
		a.browser.channelUses = map[string]int{}
	}
	a.browser.channelUses[m.String()]++
}

// quickChannelsByUse are quickChannels, the most used first: by what 历史 has
// of each and the times it was opened, as the plugins to read put nothing in
// 历史. Those used alike keep their order.
func (a *app) quickChannelsByUse() []appMode {
	uses := map[appMode]int{}
	for _, it := range a.hub.Recent(0) {
		// A plugin gone since is not 抖音, which browserHubItemMode falls to.
		if m := a.browserHubItemMode(it); m != modeDouyin || it.Source == hub.Douyin {
			uses[m]++
		}
	}
	ms := a.quickChannels()
	for _, m := range ms {
		uses[m] += a.browser.channelUses[m.String()]
	}
	slices.SortStableFunc(ms, func(x, y appMode) int { return cmp.Compare(uses[y], uses[x]) })
	return ms
}

// quickPluginPrefix starts a plugin's 快速打开 action in settings.KeyBindings,
// before the plugin's ID: "quickPlugin:comic". The ID keeps its keys through
// updates and reordering, and while the plugin is away (#1364).
const quickPluginPrefix = "quickPlugin:"

// quickPluginAction is the action opening plugin mode m, past keyActions'.
func quickPluginAction(m appMode) keyActionID { return actCount + keyActionID(m) }

// keyActionOf is action id, one of keyActions or a plugin's 快速打开.
func keyActionOf(id keyActionID) keyAction {
	if id < actCount {
		return keyActions[id]
	}
	m := appMode(id - actCount)
	pluginID := m.pluginID()
	name := pluginID
	if pm, ok := knownPluginManifest(pluginID); ok {
		name = pluginDisplayLabel(pm)
	}
	if r, _ := utf8.DecodeRuneInString(name); !unicode.Is(unicode.Han, r) {
		name = " " + name
	}
	return keyAction{
		id: quickPluginPrefix + pluginID, scope: scopeWindow, what: "快速打开" + name,
		run: func(a *app, _ *slot) { quickOpenModeFn(a, m) },
	}
}

// quickModeGroup is 快捷键's list of quickModeActions.
const quickModeGroup = "快速打开分区 / 模式"

// quickModeActions are quickModeGroup's actions: the built-in modes', then
// the plugins' switched on.
func (a *app) quickModeActions() []keyActionID {
	ids := slices.Clone(quickModeActionIDs[:])
	for _, m := range a.quickChannels() {
		if m.isPlugin() {
			ids = append(ids, quickPluginAction(m))
		}
	}
	return ids
}

// keyOwnerName names action id where a key it has is wanted elsewhere: a
// plugin that is away keeps its keys, though 快捷键 does not list it.
func (a *app) keyOwnerName(id keyActionID) string {
	what := keyActionOf(id).what
	if id > actCount && !slices.Contains(a.quickModeActions(), id) {
		return what + "（未启用）"
	}
	return what
}
