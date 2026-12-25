package app

var enTextWave12Tweaks = map[string]string{
	// #1183 cover preview zoom/pan & optional right/middle-click fill/fullscreen
	"快捷预览封面":          "Quick preview cover",
	"封面快捷预览右键 / 中键放大": "Cover preview right / middle click zoom",
	"开启后，在抖音封面快捷预览中右键单击切换窗口内铺满，中键单击切换系统全屏放大；滚轮缩放、拖拽平移与双击还原始终可用": "When enabled, right-clicking the Douyin cover preview toggles window fill and middle-clicking toggles system fullscreen; wheel zoom, drag pan, and double-click reset are always available",
	"封面快捷预览右键中键放大开关": "Cover preview right/middle click zoom toggle",

	// #1147 danmaku font size in Settings
	"弹幕字体大小":   "Danmaku font size",
	"弹幕字体大小调节": "Danmaku font size slider",
	"调整播放画面中弹幕的字号，与播放栏「弹幕设置」中的字号同步": "Adjust danmaku font size on the playback stage, synced with the player bar's Danmaku Settings",

	// #1560 danmaku font weight
	"弹幕字体粗细":   "Danmaku font weight",
	"弹幕字体粗细选择": "Danmaku font weight selector",
	"觉得弹幕偏粗时可以调细，与播放栏「弹幕设置」中的粗细同步。字体没有的粗细会用相近的代替": "Pick a lighter weight if danmaku looks too heavy; synced with the player bar's Danmaku Settings. A weight the font lacks falls back to the nearest one",

	// #1224 per-plugin Up/Down & wheel granularity control
	"跟随默认":         "Follow default",
	"↑/↓ 键":        "Up/Down keys",
	"画面滚轮":         "Stage wheel",
	"插件快捷键与滚轮":     "Plugin shortcuts & wheel",
	"插件 ↑/↓ 键行为选择": "Plugin Up/Down key action selector",
	"插件画面滚轮行为选择":   "Plugin stage wheel action selector",
	"为已安装的插件单独设置播放时的 ↑/↓ 方向键与画面滚轮行为，默认跟随插件与全局设置": "Configure Up/Down key and stage wheel behavior individually per installed plugin; defaults to plugin and global settings",

	// #1539 the wheel over a timeline post's video
	"滚动界面": "Scroll the page",
	"鼠标停在帖子的视频上时，滚轮默认滚动界面，也可以改为调节音量；按住 Alt 滚动临时改为另一种操作": "Over a post's video the wheel scrolls the page by default, or changes the volume if you choose so; hold Alt while turning to do the other for the moment",
}

func init() {
	enText = mergeEnText(enText, enTextWave12Tweaks)
}
