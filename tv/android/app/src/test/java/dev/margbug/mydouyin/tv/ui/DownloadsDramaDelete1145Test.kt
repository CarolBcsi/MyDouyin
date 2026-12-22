package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.core.DownloadsResponse
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.phone.DELETE_DRAMA_LABEL
import dev.margbug.mydouyin.tv.ui.phone.downloadDeletePrompt
import dev.margbug.mydouyin.tv.ui.phone.downloadGroups
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** #1145: a drama's finished offline episodes are one group, deleted together from its heading after a confirm. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class DownloadsDramaDelete1145Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)

    private fun done(job: String, mode: Mode, id: String, title: String, ep: Int) = DownloadItem(
        job, mode, id, title, episodeIndex = ep, status = "completed", bytesTotal = 1L shl 20,
        filePath = "/x/$job.mp4", streamType = "progressive",
    )

    private val items = listOf(
        done("h1", Mode.HONGGUO, "hg9", "整剧删除测试剧", 0),
        done("h2", Mode.HONGGUO, "hg9", "整剧删除测试剧", 1),
        DownloadItem("h3", Mode.HONGGUO, "hg9", "整剧删除测试剧", episodeIndex = 2, status = "downloading", progress = 0.3),
        done("t1", Mode.TVBOX, "tv5", "影视连续剧", 0),
        done("t2", Mode.TVBOX, "tv5", "影视连续剧", 1),
        done("b1", Mode.BILI, "BV1", "单个视频", 0),
    )

    @Before fun setUp() {
        core.route = { req, _ ->
            val path = req.requestUrl!!.encodedPath
            when {
                path == "/api/v1/modes/bili/channels" -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"推荐","kind":"grid"}]}""")
                path == "/api/v1/downloads" -> PhoneTestCore.json(CoreJson.encodeToString(DownloadsResponse(items)))
                // h2 went already, say from another device: the core no longer knows it.
                req.method == "DELETE" && path == "/api/v1/downloads/h2" ->
                    PhoneTestCore.json("""{"error":{"code":"not_found","message":"没有这个下载"}}""", 404)
                req.method == "DELETE" && path.startsWith("/api/v1/downloads/") -> PhoneTestCore.json("""{"ok":true}""")
                else -> null
            }
        }
        core.start()
    }

    @After fun tearDown() = core.stop()

    private fun deletes() = core.requests.filter { it.first.method == "DELETE" }.map { it.first.requestUrl!!.pathSegments.last() }

    @Test fun dramasIncludeActiveJobsButDeleteOnlyFinishedEpisodes() {
        val groups = downloadGroups(items)
        val dramas = groups.filter { it.drama }
        assertEquals(listOf(listOf("h1", "h2", "h3"), listOf("t1", "t2")), dramas.map { g -> g.items.map { it.jobId } })
        assertEquals("已下载 2 集 · 共 2.0 MB", dramas.first().subtitle)
        assertEquals("下载中 1 集", dramas.first().pending)
        assertEquals("b1", groups.single { !it.drama }.items.single().jobId)

        val (title, message) = downloadDeletePrompt(dramas.first().items.filter { it.status == "completed" })
        assertEquals("删除整部剧「整剧删除测试剧」？", title)
        assertEquals("已下载的 2 集（共 2.0 MB）会从本机删除，正在下载的集不受影响", message)
        assertEquals("删除「单个视频」？" to "下载的文件会从本机删除", downloadDeletePrompt(listOf(items.last())))
    }

    @Test fun expansionSurvivesProgressAndTabsAndFiltersShowOnlyMatchingEpisodes() {
        val vm = core.readyVm(Mode.BILI)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.channels is Load.Ready }
        compose.onAllNodesWithText("片库").onFirst().performClick()
        compose.onNodeWithText("离线下载").performClick()
        core.await { vm.downloads.items.size == items.size }
        assertTrue(compose.onAllNodesWithText("第 1 集").fetchSemanticsNodes().isEmpty())
        fun top(title: String) = compose.onNodeWithText(title).fetchSemanticsNode().boundsInRoot.top
        compose.onNodeWithText("剧名").performClick()
        assertTrue(top("单个视频") < top("整剧删除测试剧"))
        compose.onNodeWithText("占用空间").performClick()
        assertTrue(top("单个视频") > top("整剧删除测试剧"))
        compose.onNodeWithText("最近更新").performClick()
        compose.runMain { vm.downloads.onUpdated(items[2].copy(updatedAt = "2026-12-22")) }
        compose.onNodeWithText("整剧删除测试剧").performClick()
        compose.runMain { vm.downloads.onUpdated(items[2].copy(progress = 0.76, updatedAt = "2026-12-22")) }
        compose.onNodeWithText("76%").assertExists()
        compose.onNodeWithText("继续观看").performClick()
        compose.onNodeWithText("离线下载").performClick()
        compose.onNodeWithText("第 1 集").assertExists()
        compose.onNodeWithText("正在下载").performClick()
        compose.onNodeWithText("第 3 集").assertExists()
        assertTrue(compose.onAllNodesWithText("第 1 集").fetchSemanticsNodes().isEmpty())
        compose.onNodeWithText("有失败").performClick()
        compose.onNodeWithText("暂无匹配的下载").assertExists()
    }

    @Test fun deletingAWholeDramaAsksFirstThenDeletesItsFinishedEpisodesOnly() {
        val vm = core.readyVm(Mode.BILI)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.channels is Load.Ready }
        compose.onAllNodesWithText("片库").onFirst().performClick()
        compose.onNodeWithText("离线下载").performClick()
        core.await { vm.downloads.items.size == items.size }
        compose.idleMain()

        assertEquals("one per drama group", 2, compose.onAllNodesWithContentDescription(DELETE_DRAMA_LABEL).fetchSemanticsNodes().size)
        compose.onAllNodes(hasContentDescription(DELETE_DRAMA_LABEL) and hasClickAction()).onFirst().performClick()
        compose.idleMain()
        compose.onNodeWithText("删除整部剧「整剧删除测试剧」？").assertExists()
        assertTrue("nothing goes before the confirm", deletes().isEmpty())

        compose.onNode(hasText("删除") and hasClickAction()).performClick()
        core.await { vm.toast?.message == "已删除整部剧 2 集" }
        assertEquals("the episode still downloading is left alone", listOf("h1", "h2"), deletes())
        assertEquals(listOf("h3", "t1", "t2", "b1"), vm.downloads.items.map { it.jobId })
        compose.idleMain()
        compose.onNodeWithText("整剧删除测试剧").assertExists()
        assertEquals(1, compose.onAllNodesWithContentDescription(DELETE_DRAMA_LABEL).fetchSemanticsNodes().size)
    }
}
