package dev.margbug.mydouyin.tv.ui.phone

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.designsystem.MediaArtworkView
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneChip
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcon
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcons
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneSegmentedControl
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography
import dev.margbug.mydouyin.tv.ui.designsystem.modeAccentFor
import dev.margbug.mydouyin.tv.ui.formatTime

private enum class DownloadSort(val label: String) { RECENT("最近更新"), SIZE("占用空间"), TITLE("剧名") }

internal val DownloadItem.diskBytes: Long
    get() = when (phase) {
        DownloadPhase.COMPLETED -> bytesDone.takeIf { it > 0 } ?: bytesTotal
        DownloadPhase.ACTIVE -> bytesDone
        DownloadPhase.FAILED -> 0L // The core removes partial files but retains the transfer counters.
    }

/** How far a finished download was watched, or null when it was not. */
internal val DownloadItem.watchLabel: String?
    get() = when {
        positionSec > 0 -> "看至 ${formatTime(positionSec.toLong())}"
        watched -> "已看完"
        else -> null
    }

internal data class DownloadGroup(val key: String, val items: List<DownloadItem>, val drama: Boolean) {
    val title = items.firstOrNull { it.title.isNotBlank() }?.title ?: if (items.first().source == Mode.HONGGUO) "短剧" else "未命名剧集"
    val bytes = items.sumOf { it.diskBytes }
    val subtitle: String get() = "已下载 ${items.count { it.phase == DownloadPhase.COMPLETED }} 集 · 共 ${formatBytes(bytes)}"
    val pending: String get() = buildList {
        val active = items.count { it.phase == DownloadPhase.ACTIVE }
        val failed = items.count { it.status == "failed" }
        val canceled = items.count { it.status == "canceled" }
        if (active > 0) add("下载中 $active 集")
        if (failed > 0) add("失败 $failed 集")
        if (canceled > 0) add("已取消 $canceled 集")
    }.joinToString(" · ")
}

internal fun downloadGroups(items: List<DownloadItem>): List<DownloadGroup> = buildList {
    items.groupBy { it.source to it.id }.forEach { (identity, jobs) ->
        val (source, id) = identity
        val episodic = id.isNotBlank() && (source == Mode.HONGGUO || jobs.any { it.episodeIndex > 0 } ||
            (source == Mode.TVBOX && jobs.any { it.subtitle.matches(Regex("第\\s*\\d+\\s*集")) }))
        if (episodic) {
            add(DownloadGroup("drama:${source.id}/$id", jobs.sortedBy { it.episodeIndex }, true))
        } else {
            jobs.forEach { add(DownloadGroup("video:${it.jobId}", listOf(it), false)) }
        }
    }
}

private fun bytesOf(items: List<DownloadItem>): String = formatBytes(items.sumOf { it.diskBytes })

@Composable
internal fun PhoneDownloadsTab(vm: AppViewModel, bottom: Dp, onDelete: (List<DownloadItem>) -> Unit, onExport: (DownloadItem) -> Unit) {
    val store = vm.downloads
    var filter by rememberSaveable { mutableStateOf<DownloadPhase?>(null) }
    var sort by rememberSaveable { mutableStateOf(DownloadSort.RECENT) }
    val groups = remember(store.items) { downloadGroups(store.items) }
    // The core changes updatedAt and bytes with every progress tick. Keep those ticks out of the sort key.
    val order = remember(sort, store.items.map { it.jobId to it.phase }) {
        when (sort) {
            DownloadSort.RECENT -> groups.sortedByDescending { group -> group.items.maxOf { it.updatedAt.ifBlank { it.createdAt } } }
            DownloadSort.SIZE -> groups.sortedByDescending { it.bytes }
            DownloadSort.TITLE -> groups.sortedBy { it.title }
        }.map { it.key }
    }
    val byKey = groups.associateBy { it.key }
    val visible = order.mapNotNull { key ->
        val group = byKey[key] ?: return@mapNotNull null
        val rows = group.items.filter { filter == null || it.phase == filter }
        if (rows.isEmpty()) null else group to rows
    }
    val selection = remember { DownloadSelection() }
    val ids = selection.ids
    val selected = if (ids == null) emptyList() else store.items.filter { it.jobId in ids }
    LaunchedEffect(ids, selected.size) {
        if (ids != null && selected.size != ids.size) selection.ids = selected.mapTo(mutableSetOf()) { it.jobId }
    }
    BackHandler(enabled = ids != null) { selection.ids = null }
    Column {
        Box(Modifier.weight(1f)) {
            LibraryList(if (ids == null) bottom else 8.dp) {
                item("controls") {
                    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        PhoneSegmentedControl(listOf(null) + DownloadPhase.entries, filter, { it?.label ?: "全部" }, { filter = it }, Modifier.fillMaxWidth())
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            Row(Modifier.weight(1f).horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                DownloadSort.entries.forEach { PhoneChip(it.label, sort == it, { sort = it }) }
                            }
                            PhoneChip(if (ids == null) "批量" else "完成", ids != null, { selection.ids = if (ids == null) emptySet() else null })
                        }
                        if (ids == null) Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            for (action in listOf(DownloadAction.RETRY, DownloadAction.CANCEL)) {
                                val targets = store.items.filter(action::applies)
                                if (targets.isNotEmpty()) PhoneChip("全部${action.label}", false, { store.perform(action, targets) })
                            }
                        }
                    }
                }
                if (visible.isEmpty()) item("downloads-empty") {
                    if (groups.isEmpty()) {
                        LibraryEmpty(if (store.loading) "正在读取离线下载…" else store.error ?: "暂无离线下载",
                            "在详情页、播放器或短视频的「下载」里加入，下载完成后没有网络也能在这里播放")
                    } else LibraryEmpty("暂无匹配的下载", "试试其他筛选条件")
                }
                visible.forEach { (group, rows) ->
                    val expanded = group.key in store.expanded
                    if (group.drama) item(group.key) {
                        DramaCard(vm, group, rows, selection, expanded, onDelete) {
                            store.expanded = if (expanded) store.expanded - group.key else store.expanded + group.key
                        }
                    }
                    if (!group.drama || expanded) rows.forEach { row ->
                        item("job:${row.jobId}") { DownloadRow(vm, row, onExport, onDelete, group.drama, selection) }
                    }
                }
            }
        }
        if (ids != null) Box(Modifier.padding(bottom = bottom)) {
            DownloadBatchBar(vm, selected, visible.flatMap { it.second }, selection)
        }
    }
}

@Composable
private fun DramaCard(
    vm: AppViewModel,
    group: DownloadGroup,
    rows: List<DownloadItem>,
    selection: DownloadSelection,
    expanded: Boolean,
    onDelete: (List<DownloadItem>) -> Unit,
    toggle: () -> Unit,
) {
    val ids = selection.ids
    val tokens = MyDouyinColors.current
    val cover = group.items.firstOrNull { it.cover.isNotBlank() } ?: group.items.first()
    val completed = group.items.filter { it.phase == DownloadPhase.COMPLETED }
    val retryable = group.items.filter { it.phase == DownloadPhase.FAILED }
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 16.dp).clip(RoundedCornerShape(14.dp)).background(tokens.surface)
            .combinedClickable(role = Role.Button, onLongClick = { selection.toggle(rows) }) {
                if (ids == null) toggle() else selection.toggle(rows)
            }.padding(10.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (ids != null) DownloadCheck(ids, rows)
        MediaArtworkView(url = if (cover.cover.isBlank()) "" else vm.imageUrl(cover.cover, cover.source),
            seed = group.key, title = group.title, modifier = Modifier.size(52.dp, 72.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                PhoneText(group.title, modifier = Modifier.weight(1f), style = PhoneTypography.cardTitleCompact, maxLines = 2)
                if (ids == null) {
                    if (retryable.isNotEmpty()) RowAction(PhoneIcons.Refresh, "继续下载没下完的集") { vm.downloads.perform(DownloadAction.RETRY, retryable) }
                    if (completed.isNotEmpty()) RowAction(PhoneIcons.Trash, DELETE_DRAMA_LABEL) { onDelete(completed) }
                }
                RowAction(if (expanded) PhoneIcons.ChevronUp else PhoneIcons.ChevronDown, if (expanded) "收起" else "展开", toggle)
            }
            PhoneText(group.subtitle, style = PhoneTypography.meta, color = tokens.textSecondary)
            val pending = group.pending
            if (pending.isNotEmpty()) PhoneText(pending, style = PhoneTypography.meta, color = tokens.textSecondary)
        }
    }
}

/**
 * The confirm sheet's title and message for deleting [items]: one download, or a drama group's finished episodes
 * at once (#1145), which leaves the drama's episodes still downloading alone.
 */
internal fun downloadDeletePrompt(items: List<DownloadItem>): Pair<String, String> {
    val first = items.first()
    if (items.size == 1) {
        return "删除「${first.title}」？" to if (first.phase == DownloadPhase.COMPLETED) "下载的文件会从本机删除" else ""
    }
    return "删除整部剧「${first.title.ifBlank { "短剧" }}」？" to
        "已下载的 ${items.size} 集（共 ${bytesOf(items)}）会从本机删除，正在下载的集不受影响"
}

internal const val DELETE_DRAMA_LABEL = "删除整部剧"

@Composable
internal fun DownloadRow(
    vm: AppViewModel,
    item: DownloadItem,
    onExport: (DownloadItem) -> Unit,
    onDelete: (List<DownloadItem>) -> Unit,
    episodeTitle: Boolean = false,
    selection: DownloadSelection? = null,
) {
    val ids = selection?.ids
    val tokens = MyDouyinColors.current
    val accent = modeAccentFor(item.source, vm.modeInfo(item.source), tokens.isDark)
    val phase = item.phase
    val meta = listOf(
        vm.modeInfo(item.source).label,
        if (episodeTitle) item.author else item.subtitle.ifEmpty { item.author },
        item.quality,
    ).filter { it.isNotBlank() }.joinToString(" · ")
    Row(
        Modifier.fillMaxWidth().padding(horizontal = if (episodeTitle) 26.dp else 16.dp)
            .clip(RoundedCornerShape(12.dp)).background(tokens.surface)
            .combinedClickable(
                role = Role.Button,
                onLongClick = selection?.let { { it.toggle(listOf(item)) } },
                onClick = {
                    if (ids != null) selection.toggle(listOf(item)) else if (phase == DownloadPhase.COMPLETED) vm.openDownload(item)
                },
            )
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (ids != null) DownloadCheck(ids, listOf(item))
        if (!episodeTitle) MediaArtworkView(
            url = if (item.cover.isBlank()) "" else vm.imageUrl(item.cover, item.source),
            seed = "${item.source.id}/${item.id}",
            title = item.title,
            modifier = Modifier.size(width = 96.dp, height = 54.dp),
        )
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            PhoneText(if (episodeTitle) "第 ${item.episodeIndex + 1} 集" else item.title.ifBlank { "未命名视频" }, style = PhoneTypography.cardTitleCompact, maxLines = 2)
            if (meta.isNotEmpty()) PhoneText(meta, style = PhoneTypography.meta, color = tokens.textTertiary, maxLines = 1)
            when (phase) {
                DownloadPhase.ACTIVE -> {
                    Box(Modifier.fillMaxWidth().height(3.dp).clip(CircleShape).background(tokens.hairline)) {
                        Box(Modifier.fillMaxWidth(item.progress.toFloat().coerceIn(0f, 1f)).fillMaxHeight().background(accent))
                    }
                    PhoneText(
                        if (item.status == "queued") "排队中" else "${(item.progress * 100).toInt()}%",
                        style = PhoneTypography.tabularMeta(11.sp),
                        color = tokens.textSecondary,
                    )
                }
                DownloadPhase.FAILED -> PhoneText(
                    if (item.status == "canceled") "已取消" else "下载失败" + item.error.takeIf { it.isNotBlank() }?.let { " · $it" }.orEmpty(),
                    style = PhoneTypography.meta,
                    color = tokens.danger,
                    maxLines = 2,
                )
                DownloadPhase.COMPLETED -> Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    PhoneText("已下载 · ${formatBytes(item.diskBytes)}", style = PhoneTypography.meta, color = tokens.textSecondary)
                    item.watchLabel?.let { PhoneText(it, style = PhoneTypography.meta, color = accent) }
                }
            }
        }
        if (ids == null) when (phase) {
            DownloadPhase.ACTIVE -> RowAction(PhoneIcons.Close, "取消下载") { vm.downloads.perform(DownloadAction.CANCEL, listOf(item)) }
            DownloadPhase.COMPLETED -> {
                if (item.canExport()) RowAction(PhoneIcons.Share, "导出") { onExport(item) }
                RowAction(PhoneIcons.Trash, "删除") { onDelete(listOf(item)) }
            }
            DownloadPhase.FAILED -> {
                RowAction(PhoneIcons.Refresh, "重试") { vm.downloads.perform(DownloadAction.RETRY, listOf(item)) }
                RowAction(PhoneIcons.Trash, "删除") { onDelete(listOf(item)) }
            }
        }
    }
}

@Composable
private fun RowAction(icon: ImageVector, label: String, onClick: () -> Unit) {
    val tokens = MyDouyinColors.current
    Box(
        Modifier.size(34.dp).clip(CircleShape).background(tokens.surfaceElevated)
            .semantics { contentDescription = label }
            .clickable(role = Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        PhoneIcon(icon, null, Modifier.size(15.dp), tint = tokens.textSecondary)
    }
}
