package app

var enTextTVProbe1168 = map[string]string{
	"未测": "Not tested",
	"%d 个站点因为同一个原因打不开：":          "%d sites fail to open for the same reason:",
	"tvbox: %s 的 T3 爬虫 %s 超时：%w": "tvbox: T3 spider %[2]s for %[1]s timed out: %[3]w",
	"。当前安卓源引擎（v%s）还不支持这个源用的原生库，和网络无关，重试也没用：请先换用其他源，等引擎更新后再试": ". The current Android source engine (v%s) doesn't support this source's native library yet. The network isn't the cause and retrying won't help: use another source until the engine is updated",
	"。安卓源引擎还不支持这个源用的原生库，和网络无关，重试也没用：请先换用其他源，等引擎更新后再试":        ". The Android source engine doesn't support this source's native library yet. The network isn't the cause and retrying won't help: use another source until the engine is updated",
}

func init() {
	enText = mergeEnText(enText, enTextTVProbe1168)
}
