package app

// enTextXHS1271: English strings for Xiaohongshu / plugin gallery image download & save-as (#1271).
var enTextXHS1271 = map[string]string{
	"下载图片":               "Download",
	"另存为…":               "Save As…",
	"图片另存为":              "Save Image As",
	"图片文件":               "Image Files",
	"没有可下载的图片":           "No downloadable image",
	"正在下载图文图片…":          "Downloading photo note images…",
	"保存图片失败：%s":          "Failed to save image: %s",
	"已保存图片：%s":           "Saved image: %s",
	"已保存 %d 张图片到 %s":     "Saved %d images to %s",
	"图片格式无效，请刷新后重试":      "Invalid image format, please refresh and retry",
	"%s图片":               "%s image",
	"分享：复制笔记链接":          "Share: copy the note link",
	"复制笔记链接":             "Copy note link",
	"复制标题和链接":            "Copy title and link",
	"已复制笔记链接，粘贴给朋友即可打开":  "Note link copied. Paste it to a friend to open",
	"已复制标题和链接，粘贴给朋友即可打开": "Title and link copied. Paste them to a friend to open",
}

func init() {
	enText = mergeEnText(enText, enTextXHS1271)
}
