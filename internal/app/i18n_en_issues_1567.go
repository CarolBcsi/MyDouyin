package app

func init() {
	for zh, en := range map[string]string{
		"播完移出":                 "Remove when watched",
		"稍后再看播完移出":             "Remove watched from Watch Later",
		"稍后再看播完移出开关":           "Remove watched from Watch Later toggle",
		biliWatchLaterDropNote: "A video played from Watch Later leaves the list once it has played through; one with several parts, after its last part",
	} {
		enText[zh] = en
	}
}
