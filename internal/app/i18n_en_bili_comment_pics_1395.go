package app

func init() {
	enText = mergeEnText(enText, map[string]string{
		"添加图片或 GIF":   "Add images or GIFs",
		"移除第 %d 张图片":  "Remove image %d",
		"B 站的回复不能带图片": "Bilibili replies cannot have images",
		"B 站的回复不能带图片，移除图片或取消回复后再发布": "Bilibili replies cannot have images. Remove them or cancel the reply to post",
		"B 站没有给当前账号或这个评论区开放发图片":     "Bilibili does not let this account post images here",
		"B 站评论只支持 JPG、PNG 和 GIF 图片": "Bilibili comments take only JPG, PNG and GIF images",
		"B 站把这张 GIF 转成了静态图，评论没有发送":  "Bilibili turned this GIF into a still image, so the comment was not posted",
		"B 站没有返回图片地址":               "Bilibili returned no image address",
		"图片要小于 %d MB，这张有 %.1f MB":   "Images must be under %d MB; this one is %.1f MB",
		"GIF 要小于 %d MB，这张有 %.1f MB": "GIFs must be under %d MB; this one is %.1f MB",
		"图片的宽和高不能小于 %d 像素":          "Images must be at least %d pixels wide and high",
		"一条评论最多 %d 张图片":             "A comment takes at most %d images",
		"正在上传图片 %d/%d…":             "Uploading image %d/%d…",
		"第 %d 张图片没有传上去：%w":          "Image %d did not upload: %w",
	})
}
