package app

var enTextDyMusic1481 = map[string]string{
	"听配乐":            "Play this music",
	"停止听配乐":          "Stop this music",
	"收藏音乐":           "Save music",
	"取消收藏音乐":         "Remove saved music",
	"已取消收藏音乐":        "Music removed from Favorites",
	"音乐收藏没存到本机：%s":   "Couldn't save the music on this computer: %s",
	"收藏音乐没成功：%s":     "Couldn't save the music: %s",
	"取消收藏音乐没成功：%s":   "Couldn't remove the saved music: %s",
	"读取收藏的音乐":        "Load saved music",
	"视频原声":           "Original sound",
	"本机收藏的音乐":        "Music saved on this computer",
	"上一首":            "Previous track",
	"下一首":            "Next track",
	"已经是第一首":         "This is the first track",
	"已经是最后一首":        "This is the last track",
	"继续播放音乐":         "Resume music",
	"暂停音乐":           "Pause music",
	"停止播放音乐":         "Stop music",
	"音乐进度":           "Music progress",
	"单曲循环":           "Repeat one",
	"顺序播放":           "In order",
	"单曲循环：播完重新播放这一首": "Repeat one: this track plays again when it ends",
	"已关闭单曲循环，播完这一遍就停": "Repeat one is off: the music stops when this ends",
	"顺序播放：播完接着放下一首":   "In order: the next track plays when this one ends",
	"已下架":  "No longer available",
	"抖音音乐": "Douyin music",
	"登录后还能听账号里收藏的音乐":               "Sign in to hear the music saved to your account",
	"还没有收藏的音乐，刷视频时点右下角音乐名旁的星标就能收藏": "No saved music yet. Tap the star beside its name at a video's bottom right to save it",
	"已收藏音乐，可在「我的收藏 › 音乐」里听":        "Music saved. Hear it in Favorites › Music",
	"未登录，音乐已收藏在本机，可在左侧「我的收藏」里听":    "Not signed in: music saved on this computer. Hear it from Favorites in the sidebar",
	"这首音乐已下架或没有版权，听不了":             "This music was taken down or isn't licensed, so it can't play",
	"音乐没加载出来，请稍后再试":                "The music did not load. Try again later",
	"音乐播放中断了，请重新播放":                "The music stopped. Play it again",
}

func init() {
	enText = mergeEnText(enText, enTextDyMusic1481)
}
