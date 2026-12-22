package dev.margbug.mydouyin.tv.ui

import android.content.Intent
import android.net.Uri
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.core.DownloadsResponse
import dev.margbug.mydouyin.tv.core.Mode
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import java.io.File

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class DownloadsBatch1382Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val jobs = listOf("completed", "queued", "failed", "canceled", "completed").mapIndexed { i, status ->
        DownloadItem("j$i", Mode.HONGGUO, if (i < 3) "a" else "b", if (i < 3) "春" else "夏",
            episodeIndex = i, status = status, bytesTotal = 1L shl 20,
            bytesDone = if (status == "failed" || status == "canceled") 524_288L else 0L)
    }

    private fun open(): AppViewModel {
        val items = jobs.map { job ->
            val file = File(compose.activity.filesDir, "core/downloads/${job.jobId}.mp4")
            file.parentFile!!.mkdirs()
            file.createNewFile()
            job.copy(filePath = file.path)
        }
        core.route = { req, _ ->
            val path = req.requestUrl!!.encodedPath
            when {
                path == "/api/v1/modes/bili/channels" -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"推荐","kind":"grid"}]}""")
                path == "/api/v1/downloads" -> PhoneTestCore.json(CoreJson.encodeToString(DownloadsResponse(items)))
                path.endsWith("/j2/retry") -> PhoneTestCore.json("""{"error":{"message":"失败"}}""", 500)
                path.endsWith("/retry") -> PhoneTestCore.json(CoreJson.encodeToString(jobs[3].copy(status = "queued")))
                path.endsWith("/cancel") -> PhoneTestCore.json(CoreJson.encodeToString(jobs[1].copy(status = "canceled")))
                req.method == "DELETE" -> PhoneTestCore.json("""{"ok":true}""")
                else -> null
            }
        }
        core.start()
        val vm = core.readyVm(Mode.BILI)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.channels is Load.Ready }
        compose.onAllNodesWithText("片库").onFirst().performClick()
        click("离线下载")
        core.await { vm.downloads.items.size == items.size }
        return vm
    }

    @After fun stop() = core.stop()
    private fun click(text: String) = compose.onNodeWithText(text).performClick()
    private fun actions() = core.requests.map { it.first.requestUrl!!.encodedPath }.filter { it.startsWith("/api/v1/downloads/") }
        .map { it.substringAfter("/downloads/") }

    @Test fun selectDramaThenDeleteAcrossFiltersRechecksStateAndExitsOnBack() {
        val vm = open()
        compose.onNodeWithText("春").performTouchInput { longClick() }
        compose.onNodeWithText("已选 3 集 · 共 1.0 MB").assertExists()
        compose.runMain { compose.activity.onBackPressedDispatcher.onBackPressed() }
        click("有失败")
        click("批量")
        click("全选")
        compose.onNodeWithText("已选 2 集 · 共 0 B").assertExists()
        click("已完成")
        click("夏")
        click("删除")
        compose.onNodeWithText("共 3 集，将释放 1.0 MB").assertExists()
        assertTrue(actions().isEmpty())
        compose.runMain { vm.downloads.onUpdated(jobs[2].copy(status = "downloading")) }
        compose.onAllNodesWithText("删除").onLast().performClick()
        core.await { vm.downloads.items.size == 3 }
        assertEquals(listOf("j3", "j4"), actions())
    }

    @Test fun oneTapActionsReportPartialFailureAndOnlyCancelRemainingActiveJobs() {
        val vm = open()
        click("全部重试")
        core.await { vm.toast?.message == "已重试 1 集，1 集失败" }
        compose.runMain { vm.downloads.onUpdated(jobs[3].copy(status = "completed")) }
        click("全部取消")
        core.await { vm.toast?.message == "已取消 1 集" }
        assertEquals(listOf("j2/retry", "j3/retry", "j1/cancel"), actions())
    }

    @Test fun sharesOnlyCompletedFilesWithReadGrants() {
        val vm = open()
        compose.runMain { vm.downloads.onUpdated(jobs.first().copy(jobId = "gone", episodeIndex = 5)) }
        click("批量")
        click("全选")
        compose.onNodeWithText("已选 6 集 · 共 3.0 MB").assertExists()
        compose.runMain { vm.downloads.refresh() }
        core.await { vm.downloads.items.size == jobs.size }
        compose.onNodeWithText("已选 5 集 · 共 2.0 MB").assertExists()
        click("导出")
        core.await { vm.toast?.message == "已发起分享 2 集" }
        val chooser = shadowOf(compose.activity).nextStartedActivity
        val send = chooser.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)!!
        assertEquals(Intent.ACTION_SEND_MULTIPLE, send.action)
        assertEquals(listOf("j0.mp4", "j4.mp4"), send.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java)!!.map { it.lastPathSegment })
        assertTrue(send.flags and Intent.FLAG_GRANT_READ_URI_PERMISSION != 0)
    }
}
