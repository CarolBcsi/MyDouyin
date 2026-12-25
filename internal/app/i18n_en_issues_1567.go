package app

func init() {
	for zh, en := range map[string]string{
		"播完移出":                 "Remove when watched",
		"稍后再看播完移出":             "Remove watched from Watch Later",
		"稍后再看播完移出开关":           "Remove watched from Watch Later toggle",
		biliWatchLaterDropNote: "A video played from Watch Later leaves the list once it has played through; one with several parts, after its last part",

		"启动页":   "Start page",
		"启动页选择": "Start page choice",
		"进入这个频道时先打开的页面，下次启动或新开标签页时生效": "The page this channel opens on, from the next launch or in a new tab",
	} {
		enText[zh] = en
	}
}
