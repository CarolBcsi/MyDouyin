package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import dev.margbug.mydouyin.tv.core.CoreEvent
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.core.DownloadsResponse
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.Shelf
import dev.margbug.mydouyin.tv.ui.phone.DownloadPhase
import dev.margbug.mydouyin.tv.ui.phone.phase
import dev.margbug.mydouyin.tv.ui.phone.downloadGroups
import dev.margbug.mydouyin.tv.ui.phone.upsert
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PhoneLibraryUiTest {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)

    private fun feed(vararg cards: MediaCard) = PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = cards.toList())))

    @Before
    fun setUp() {
        core.route = { req, _ ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/bili/channels" -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"推荐","kind":"grid"}]}""")
                "/api/v1/modes/hongguo/feed" -> feed(MediaCard(Mode.HONGGUO, "hg1", "重生之我在红果追剧", totalEpisodes = 80))
                "/api/v1/modes/bili/feed" -> if (url.queryParameter("channel") == "mine") {
                    PhoneTestCore.json("""{"error":{"code":"need_login","message":"请先登录","action":"login"}}""", 401)
                } else feed()
                "/api/v1/modes/renren/feed" -> feed(MediaCard(Mode.RENREN, "rr1", "漫长的季节"))
                "/api/v1/modes/fanqie/feed" -> feed(MediaCard(Mode.FANQIE, "fq1", "诡秘之主", author = "爱潜水的乌贼", badge = "有更新"))
                "/api/v1/modes/ximalaya/feed" -> feed(MediaCard(Mode.XIMALAYA, "xm1", "三国演义评书", totalEpisodes = 120))
                "/api/v1/downloads" -> PhoneTestCore.json(
                    CoreJson.encodeToString(
                        DownloadsResponse(
                            listOf(
                                DownloadItem("j1", Mode.BILI, "BV1", "进行中的视频", status = "downloading", progress = 0.4),
                                DownloadItem("j2", Mode.BILI, "BV2", "已经下完的视频", status = "completed", bytesTotal = 3L shl 20, filePath = "/x/a.mp4", streamType = "progressive"),
                            ),
                        ),
                    ),
                )
                else -> null
            }
        }
        core.start()
    }

    @After fun tearDown() = core.stop()

    private fun openLibrary(): AppViewModel {
        val vm = core.readyVm(Mode.BILI)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.channels is Load.Ready }
        compose.onAllNodesWithText("片库").onFirst().performClick()
        compose.idleMain()
        return vm
    }

    @Test
    fun collectionsFetchEveryPlatformShelfAndHintTheSignedOutOne() {
        val vm = openLibrary()
        compose.onNodeWithText("收藏追剧").performClick()
        core.await { core.paths().containsAll(listOf("/api/v1/modes/hongguo/feed", "/api/v1/modes/bili/feed", "/api/v1/modes/renren/feed")) }
        core.await { compose.onAllNodes(hasText("重生之我在红果追剧")).fetchSemanticsNodes().isNotEmpty() }

        compose.onNodeWithText("重生之我在红果追剧").assertIsDisplayed()
        compose.onNodeWithText("漫长的季节").assertIsDisplayed()
        compose.onNodeWithText("哔哩哔哩 未登录，登录后显示我的收藏").assertIsDisplayed()
        // What the shelf brought counts as collected, so a long press offers to remove it.
        assertTrue(vm.isCardCollected(MediaCard(Mode.HONGGUO, "hg1")))
    }

    /** #1366: a `mine` page also lists what was watched; only what was collected belongs under 收藏追剧 and 书架订阅. */
    @Test
    fun shelvesLeaveOutWhatWasOnlyWatched() {
        fun shelf(id: String, mode: Mode, card: String) = Shelf(id, id, items = listOf(MediaCard(mode, card, card)))
        fun mine(vararg shelves: Shelf) = PhoneTestCore.json(CoreJson.encodeToString(FeedPage(shelves = shelves.toList())))
        val before = core.route
        core.route = { req, body ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/modes/hongguo/feed" -> feed()
                "/api/v1/modes/bili/feed" -> mine(
                    shelf("history", Mode.BILI, "B站看过"), shelf("later", Mode.BILI, "B站稍后再看"),
                    shelf("fav", Mode.BILI, "B站收藏"), shelf("collections", Mode.BILI, "B站合集"),
                )
                "/api/v1/modes/renren/feed" -> mine(shelf("favorites", Mode.RENREN, "人人追剧"), shelf("history", Mode.RENREN, "人人看过"))
                "/api/v1/modes/ximalaya/feed" -> mine(shelf("subs", Mode.XIMALAYA, "喜马订阅"), shelf("history", Mode.XIMALAYA, "喜马听过"))
                "/api/v1/play/interact" -> PhoneTestCore.json("""{"collected":false}""")
                else -> before(req, body)
            }
        }
        val vm = openLibrary()
        compose.onNodeWithText("收藏追剧").performClick()
        core.await { compose.onAllNodes(hasText("人人追剧")).fetchSemanticsNodes().isNotEmpty() }
        listOf("B站收藏", "B站合集").forEach { compose.onNodeWithText(it).assertExists() }
        listOf("B站看过", "B站稍后再看", "人人看过").forEach { compose.onNodeWithText(it).assertDoesNotExist() }
        assertFalse(vm.isCardCollected(MediaCard(Mode.BILI, "B站看过")))

        compose.runMain { vm.toggleCollectCard(MediaCard(Mode.BILI, "B站收藏", "B站收藏")) }
        core.await { "/api/v1/play/interact" in core.paths() }
        compose.idleMain()
        compose.onNodeWithText("B站收藏").assertDoesNotExist()

        compose.onNodeWithText("书架订阅").performClick()
        core.await { compose.onAllNodes(hasText("喜马订阅")).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("喜马听过").assertDoesNotExist()
        compose.onNodeWithText("有更新").assertIsDisplayed()
    }

    @Test
    fun nothingCollectedShowsTheEmptyStateNotTheHistory() {
        val before = core.route
        core.route = { req, body ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/modes/hongguo/feed", "/api/v1/modes/renren/feed" -> feed()
                "/api/v1/modes/bili/feed" -> PhoneTestCore.json(
                    CoreJson.encodeToString(FeedPage(shelves = listOf(Shelf("history", "历史记录", items = listOf(MediaCard(Mode.BILI, "BV1", "看过的视频")))))),
                )
                else -> before(req, body)
            }
        }
        openLibrary()
        compose.onNodeWithText("收藏追剧").performClick()
        core.await { compose.onAllNodes(hasText("暂无收藏追剧")).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("看过的视频").assertDoesNotExist()
    }

    @Test
    fun librarySearchLoadsTheShelvesNotOpenedYet() {
        openLibrary()
        compose.onNode(hasSetTextAction()).performTextInput("诡秘")
        core.await { "/api/v1/modes/fanqie/feed" in core.paths() }
        core.await { compose.onAllNodes(hasText("诡秘之主")).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("诡秘之主").assertIsDisplayed()
    }

    @Test
    fun downloadsTabGroupsJobsAndFollowsDownloadEvents() {
        val vm = openLibrary()
        compose.onNodeWithText("离线下载").performClick()
        core.await { vm.downloads.items.size == 2 }
        compose.onNodeWithText("40%").assertIsDisplayed()
        compose.onNodeWithText("已下载 · 3.0 MB").assertIsDisplayed()

        // `download.updated` is how the core reports progress and completion.
        val done = CoreEvent.parse("""{"type":"download.updated","payload":{"jobId":"j1","source":"bili","id":"BV1","title":"进行中的视频","status":"completed","bytesTotal":1048576}}""")
        compose.runMain { vm.downloads.onUpdated((done as CoreEvent.DownloadUpdated).download) }
        compose.onNodeWithText("已下载 · 1.0 MB").assertIsDisplayed()
    }

    @Test
    fun downloadGroupsAndUpsertKeepOrderAndPhase() {
        val a = DownloadItem("a", Mode.BILI, status = "queued")
        val b = DownloadItem("b", Mode.BILI, status = "failed")
        val list = listOf(a, b).upsert(a.copy(status = "canceled")).upsert(DownloadItem("c", Mode.BILI, status = "completed"))
        assertEquals(listOf("c", "a", "b"), list.map { it.jobId })
        assertEquals(listOf(DownloadPhase.COMPLETED, DownloadPhase.FAILED, DownloadPhase.FAILED), downloadGroups(list).map { it.items.single().phase })
    }

    @Test
    fun addWebdavSourceSendsItsCredentials() {
        openLibrary()
        compose.onNodeWithText("影视源").performClick()
        compose.onNodeWithText("+ 添加订阅/网盘").performClick()
        compose.onNodeWithText("WebDAV 网盘").performClick()
        val fields = compose.onAllNodes(hasSetTextAction())
        // The library search bar is first; the sheet's name, URL, user and password follow.
        fields[2].performTextInput("https://dav.example.com/")
        fields[3].performTextInput("alice")
        fields[4].performTextInput("secret")
        compose.onNodeWithText("添加").performClick()
        core.await { core.requests.any { it.first.method == "POST" && it.first.requestUrl!!.encodedPath == "/api/v1/tvbox/sources" } }
        val body = core.requests.first { it.first.method == "POST" && it.first.requestUrl!!.encodedPath == "/api/v1/tvbox/sources" }.second
        listOf("\"kind\":\"disk\"", "\"type\":\"webdav\"", "\"username\":\"alice\"", "\"password\":\"secret\"").forEach {
            assertTrue(body, body.contains(it))
        }
    }
}
