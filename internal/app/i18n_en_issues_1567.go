package app

func init() {
	for zh, en := range map[string]string{
		"播完移出":                 "Remove when watched",
		"稍后再看播完移出":             "Remove watched from Watch Later",
		"稍后再看播完移出开关":           "Remove watched from Watch Later toggle",
		biliWatchLaterDropNote: "A video played from Watch Later leaves the list once it has played through; one with several parts, after its last part",

		"右侧功能栏": "Buttons beside the video",
		"选择视频右侧显示哪些按钮，TikTok 同样生效；作者头像和「更多」始终显示": "Which buttons show beside the video, TikTok's too. The author and More always stay",
		"一键下载当前视频或图文，不必打开「更多」":                   "Downloads the video or photos showing without opening More",
		"启动页":   "Start page",
		"启动页选择": "Start page choice",
		"进入这个频道时先打开的页面，下次启动或新开标签页时生效": "The page this channel opens on, from the next launch or in a new tab",
	} {
		enText[zh] = en
	}
}
