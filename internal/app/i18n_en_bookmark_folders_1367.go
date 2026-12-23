package app

func init() {
	enText = mergeEnText(enText, map[string]string{
		"选择本地收藏夹":            "Choose local folders",
		"选择本地收藏夹 %s":         "Choose local folders for %s",
		"加入本地收藏夹…":           "Add to local folder…",
		"还没有收藏夹，在下面新建一个":     "No folders yet. Create one below",
		"不选也会留在「本地收藏」里":      "With none chosen it still stays in Local bookmarks",
		"已收藏到 %s 个收藏夹":       "Saved to %s folders",
		"全部收藏":               "All bookmarks",
		"重命名收藏夹":             "Rename folder",
		"删除收藏夹":              "Delete folder",
		"请输入收藏夹名称":           "Enter a folder name",
		"已经有同名的收藏夹":          "A folder with this name already exists",
		"删除「%s」？里面的作品仍在本地收藏": "Delete \"%s\"? Its works stay in Local bookmarks",
		"移出收藏夹 %s":           "Remove %s from this folder",
		"已移出收藏夹":             "Removed from the folder",
		"全部类型":               "All types",
		"只看视频":               "Videos only",
		"只看图文":               "Photos and text only",
		"没有符合筛选的收藏":          "No bookmarks match these filters",
		"这个收藏夹还没有作品":         "This folder is empty",
		"在播放页、笔记页或列表里点文件夹图标，选这个收藏夹。": "Click the folder icon in a player, a note or a list, and choose this folder.",
		"插件未启用": "plugin not enabled",
		"「%s」插件没有启用，在「设置 → 插件市场」安装后就能打开": "The %s plugin is not enabled. Install it in Settings → Plugin Market to open this",
	})
}
