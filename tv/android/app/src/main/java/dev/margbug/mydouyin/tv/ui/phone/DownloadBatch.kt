package dev.margbug.mydouyin.tv.ui.phone

import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.unit.dp
import androidx.core.content.FileProvider
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneChip
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcon
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcons
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

internal fun DownloadItem.canExport(): Boolean = phase == DownloadPhase.COMPLETED && filePath.isNotEmpty() && !streamType.equals("hls", ignoreCase = true)

internal suspend fun exportDownloads(context: Context, items: List<DownloadItem>): Int {
    val streams = withContext(Dispatchers.IO) {
        items.filter { it.canExport() }.mapNotNullTo(ArrayList<Uri>()) { item ->
            runCatching {
                val file = File(item.filePath)
                if (file.isFile) FileProvider.getUriForFile(context, "${context.packageName}.update", file) else null
            }.getOrNull()
        }
    }
    if (streams.isEmpty()) return 0
    val mime = items.map { if (it.mediaType.startsWith("audio")) "audio/*" else "video/*" }.distinct().singleOrNull() ?: "*/*"
    val send = if (streams.size == 1) {
        Intent(Intent.ACTION_SEND).putExtra(Intent.EXTRA_STREAM, streams.first())
    } else {
        Intent(Intent.ACTION_SEND_MULTIPLE).putParcelableArrayListExtra(Intent.EXTRA_STREAM, streams)
    }
    send.type = mime
    send.clipData = ClipData("离线下载", arrayOf(mime), ClipData.Item(streams.first())).apply {
        streams.drop(1).forEach { addItem(ClipData.Item(it)) }
    }
    send.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    return runCatching {
        context.startActivity(Intent.createChooser(send, "导出离线下载").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        streams.size
    }.getOrDefault(0)
}

internal class DownloadSelection {
    var ids by mutableStateOf<Set<String>?>(null)

    fun toggle(rows: List<DownloadItem>) {
        val current = ids.orEmpty()
        val jobs = rows.mapTo(mutableSetOf()) { it.jobId }
        ids = if (current.containsAll(jobs)) current - jobs else current + jobs
    }
}

@Composable
internal fun DownloadCheck(selected: Set<String>, rows: List<DownloadItem>) {
    val count = rows.count { it.jobId in selected }
    val state = when (count) {
        0 -> ToggleableState.Off
        rows.size -> ToggleableState.On
        else -> ToggleableState.Indeterminate
    }
    val accent = LocalAccent.current
    Box(
        Modifier.size(21.dp).semantics { toggleableState = state }
            .border(1.dp, if (count > 0) accent else MyDouyinColors.current.textTertiary, CircleShape),
        contentAlignment = Alignment.Center,
    ) {
        if (state == ToggleableState.On) PhoneIcon(PhoneIcons.Check, null, Modifier.size(15.dp), tint = accent)
        if (state == ToggleableState.Indeterminate) Box(Modifier.size(10.dp, 2.dp).background(accent))
    }
}

@Composable
internal fun DownloadBatchBar(vm: AppViewModel, selected: List<DownloadItem>, visible: List<DownloadItem>, selection: DownloadSelection) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var deleting by remember { mutableStateOf<List<DownloadItem>?>(null) }
    val exportable = selected.filter { it.canExport() }
    Column(Modifier.fillMaxWidth().background(MyDouyinColors.current.surface).padding(horizontal = 16.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            PhoneText("已选 ${selected.size} 集 · 共 ${formatBytes(selected.sumOf { it.diskBytes })}", style = PhoneTypography.cardTitleCompact)
            if (visible.isNotEmpty()) {
                val all = visible.all { it.jobId in selection.ids.orEmpty() }
                PhoneChip(if (all) "取消全选" else "全选", all, { selection.toggle(visible) })
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            DownloadAction.entries.forEach { action ->
                val targets = selected.filter(action::applies)
                if (targets.isNotEmpty()) PhoneChip(action.label, false, {
                    if (action == DownloadAction.DELETE) deleting = targets else {
                        vm.downloads.perform(action, targets)
                        selection.ids = null
                    }
                })
            }
            if (exportable.isNotEmpty()) PhoneChip("导出", false, {
                val targets = vm.downloads.items.filter { it.jobId in selection.ids.orEmpty() && it.canExport() }
                scope.launch {
                    val count = exportDownloads(context, targets)
                    val failed = targets.size - count
                    vm.showToast("已发起分享 $count 集" + if (failed > 0) "，$failed 集失败" else "")
                }
            })
        }
    }
    deleting?.let { targets ->
        PhoneConfirmSheet("删除所选下载？", "共 ${targets.size} 集，将释放 ${formatBytes(targets.sumOf { it.diskBytes })}", onConfirm = {
            vm.downloads.perform(DownloadAction.DELETE, targets)
            selection.ids = null
        }) { deleting = null }
    }
}
