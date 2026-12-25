package app

var enTextSidebar1540 = map[string]string{
	"侧栏条目":    "Sidebar entries",
	"侧栏条目的模式": "Mode of the sidebar entries",
	"每个模式和插件分别设置左侧栏显示哪些入口，至少保留一个页面": "Choose what the sidebar of each mode and plugin shows. At least one page stays",
	"已由上方「侧栏显示本地收藏」统一隐藏":            "Hidden by Local bookmarks in the sidebar, above",
	"显示这个模式的所有侧栏入口":                 "Show every sidebar entry of this mode",
}

func init() { enText = mergeEnText(enText, enTextSidebar1540) }
