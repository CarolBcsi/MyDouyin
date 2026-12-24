package app

func init() {
	for zh, en := range map[string]string{
		"全部时长":         "Any length",
		"10分钟以下":       "Under 10 min",
		"10-30分钟":      "10-30 min",
		"30-60分钟":      "30-60 min",
		"60分钟以上":       "Over 60 min",
		"全部分区":         "All categories",
		"系列":           "Series",
		"这位 UP 主还没有合集": "This uploader has no collections yet",
		"该作者暂无合集":      "This author has no collections yet",
	} {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}
