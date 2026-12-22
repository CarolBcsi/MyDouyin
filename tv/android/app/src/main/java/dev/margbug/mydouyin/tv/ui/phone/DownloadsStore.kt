package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreException
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.core.DownloadRequest
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

internal enum class DownloadPhase(val label: String) {
    ACTIVE("正在下载"),
    COMPLETED("已完成"),
    FAILED("有失败"),
}

internal val DownloadItem.phase: DownloadPhase
    get() = when (status) {
        "completed" -> DownloadPhase.COMPLETED
        "failed", "canceled" -> DownloadPhase.FAILED
        else -> DownloadPhase.ACTIVE
    }

/** [item] replaces the job with its id in place, or goes first when it is new. */
internal fun List<DownloadItem>.upsert(item: DownloadItem): List<DownloadItem> {
    val i = indexOfFirst { it.jobId == item.jobId }
    return if (i < 0) listOf(item) + this else toMutableList().also { it[i] = item }
}

/**
 * The core's offline downloads (`/api/v1/downloads`), kept current by `download.updated` events
 * ([onUpdated]); the 离线下载 tab reads [items] and runs cancel, retry and delete through here.
 */
internal class DownloadsStore(
    private val scope: CoroutineScope,
    private val client: () -> CoreClient?,
    private val notify: (String) -> Unit,
) {
    var items by mutableStateOf<List<DownloadItem>>(emptyList())
        private set
    var expanded by mutableStateOf(emptySet<String>())
    var loading by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)
        private set

    fun refresh() {
        val c = client() ?: return
        if (loading) return
        loading = true
        scope.launch {
            runCatching { c.downloads() }
                .onSuccess { items = it; error = null }
                .onFailure { if (it is CancellationException) throw it; error = messageOf(it) }
            loading = false
        }
    }

    fun onUpdated(item: DownloadItem) {
        items = items.upsert(item)
    }

    /**
     * Adds [requests] to the core's queue one by one, leaving out any already queued, downloading or done (#1068),
     * and says how many went in.
     */
    fun enqueue(requests: List<DownloadRequest>) {
        val c = client() ?: return notify("离线下载暂不可用")
        val fresh = requests.filter { r ->
            items.none { it.source == r.source && it.id == r.id && it.episodeIndex == r.episodeIndex && it.phase != DownloadPhase.FAILED }
        }
        if (fresh.isEmpty()) return notify(if (requests.size == 1) "已在离线下载中" else "所选剧集已在离线下载中")
        scope.launch {
            var added = 0
            for (request in fresh) {
                try {
                    onUpdated(c.enqueueDownload(request))
                    added++
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                }
            }
            val failed = fresh.size - added
            notify(
                when {
                    added == 0 -> "加入离线下载失败，请稍后重试"
                    requests.size == 1 -> "已加入离线下载"
                    failed > 0 -> "已加入 $added 集到下载队列，$failed 集失败"
                    else -> "已加入 $added 集到下载队列"
                },
            )
        }
    }

    fun cancel(item: DownloadItem) = run("已取消下载") { c -> onUpdated(c.cancelDownload(item.jobId)) }

    fun retry(targets: List<DownloadItem>) {
        val c = client() ?: return notify("离线下载暂不可用")
        scope.launch {
            var retried = 0
            var failed = 0
            for (target in targets) {
                if (items.none { it.jobId == target.jobId && it.phase == DownloadPhase.FAILED }) continue
                try {
                    onUpdated(c.retryDownload(target.jobId))
                    retried++
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    failed++
                }
            }
            notify("已重试 $retried 集" + if (failed > 0) "，$failed 集失败" else "")
        }
    }

    /**
     * Deletes [targets], one download or a drama's finished episodes (#1145), each with its files on disk. Each one
     * leaves the list as the core confirms it, or says it has no such job any more, so a failure midway keeps only
     * what is still there.
     */
    fun delete(targets: List<DownloadItem>) {
        val c = client() ?: return
        scope.launch {
            var failure: Throwable? = null
            var deleted = 0
            for (target in targets) {
                try {
                    c.deleteDownload(target.jobId)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    if (!(e is CoreException && e.status == 404)) {
                        failure = e
                        continue
                    }
                }
                items = items.filterNot { it.jobId == target.jobId }
                deleted++
            }
            notify(
                when {
                    failure == null -> if (targets.size == 1) "已删除" else "已删除整部剧 $deleted 集"
                    deleted == 0 -> "操作失败：${messageOf(failure)}"
                    else -> "已删除 $deleted 集，${targets.size - deleted} 集删除失败"
                },
            )
        }
    }

    private fun run(done: String, action: suspend (CoreClient) -> Unit) {
        val c = client() ?: return
        scope.launch {
            runCatching { action(c) }
                .onSuccess { notify(done) }
                .onFailure { if (it is CancellationException) throw it; notify("操作失败：${messageOf(it)}") }
        }
    }

    private fun messageOf(e: Throwable): String = (e as? CoreException)?.detail?.message ?: e.message.orEmpty()
}
