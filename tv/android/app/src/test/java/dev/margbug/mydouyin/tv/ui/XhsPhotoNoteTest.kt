package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.remote.OpenAction
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.remote.openActionFor
import dev.margbug.mydouyin.tv.ui.phone.PhoneCardAction
import dev.margbug.mydouyin.tv.ui.phone.phoneCardActionsFor
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowLooper

/**
 * A 小红书 note opens on the note itself, its comments under the text (#1484): a photo note on its pictures and
 * without asking the core to play (#1100), a video note in the swipe player, as a 抖音 video does.
 */
@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w412dp-h900dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class XhsPhotoNoteTest {

    @get:Rule
    val composeRule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var server: MockWebServer
    private val paths = CopyOnWriteArrayList<String>()
    private val authorChannels = CopyOnWriteArrayList<String>()
    private val xhs = Mode.of("xhs")

    private fun note(kind: String) = MediaCard(
        source = xhs, id = if (kind == "gallery") "n1" else "v1", title = "春日穿搭", cover = "http://127.0.0.1/cover.jpg",
        extra = buildJsonObject { put("contentKind", kind) },
    )

    @Before
    fun setUp() {
        paths.clear()
        authorChannels.clear()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val url = request.requestUrl ?: return MockResponse().addHeader("Connection", "close").setResponseCode(404)
                paths += url.encodedPath
                return when (url.encodedPath) {
                    "/api/v1/modes" -> MockResponse().addHeader("Connection", "close").setBody(
                        """{"modes":[{"id":"xhs","name":"MyXHS","label":"小红书","ready":true,"isPlugin":true,"layout":"waterfall",
                           "capabilities":["home","catalog","detail","comments","comment_post","interact"]}]}""",
                    )
                    "/api/v1/modes/xhs/detail" -> if (url.queryParameter("id") != "n1") MockResponse().addHeader("Connection", "close").setResponseCode(404) else MockResponse().addHeader("Connection", "close").setBody(
                        """{"card":{"source":"xhs","id":"n1","title":"春日穿搭","author":"小红","authorId":"u1",
                             "extra":{"contentKind":"gallery","authorToken":"tk=","likeCount":10,"collectCount":3,"commentCount":7,"pubTime":"2026-12-01","location":"北京"}},
                           "canCollect":true,"canFollow":true,"tags":["春日","OOTD"],
                           "postBody":{"title":"春日穿搭","images":["http://127.0.0.1/a.jpg","http://127.0.0.1/b.jpg"],
                             "blocks":[{"kind":"image","imageIndex":0,"ratio":0.75},{"kind":"image","imageIndex":1},
                                       {"kind":"paragraph","runs":[{"text":"第一行正文 #春日"}]}]}}""",
                    )
                    "/api/v1/modes/xhs/feed" -> {
                        authorChannels += url.queryParameter("channel").orEmpty()
                        MockResponse().addHeader("Connection", "close").setBody(
                            """{"hero":{"source":"xhs","id":"author:u1","title":"小红","authorId":"u1"},
                               "items":[{"source":"xhs","id":"n2","title":"小红的另一篇","authorId":"u1","extra":{"contentKind":"gallery"}}]}""",
                        )
                    }
                    "/api/v1/play" -> MockResponse().addHeader("Connection", "close").setBody(
                        """{"sessionId":"s1","source":"xhs","id":"v1","title":"春日穿搭","author":"小红","authorId":"u1","authorToken":"tk=","actions":{"canLike":true,"likeCount":10,"commentCount":7},"description":"视频的正文 #跳舞","streamUrl":"http://127.0.0.1/v.mp4"}""",
                    )
                    "/api/v1/play/interact" -> MockResponse().addHeader("Connection", "close").setBody(
                        """{"canLike":true,"liked":true,"likeCount":11,"canCollect":true,"favoriteCount":3,"canFollow":true,"commentCount":7}""",
                    )
                    "/api/v1/modes/xhs/comments" -> MockResponse().addHeader("Connection", "close").setBody(
                        when {
                            request.method == "POST" -> """{"id":"mine","author":"我","text":"我也喜欢"}"""
                            url.queryParameter("replyId") == "c1" -> """{"items":[{"id":"r1","author":"乙","text":"同意楼上"}],"hasMore":false}"""
                            url.queryParameter("cursor") == "p2" -> """{"items":[{"id":"c2","author":"丙","text":"第二页评论"}],"hasMore":false,"canPost":true}"""
                            else -> """{"items":[{"id":"c1","author":"甲","text":"好看","replyCount":1}],"nextCursor":"p2","hasMore":true,"canPost":true}"""
                        },
                    )
                    else -> MockResponse().addHeader("Connection", "close").setBody("{}")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    private fun createReadyVm(): AppViewModel {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        val sleepScope = TestScope(StandardTestDispatcher())
        val vm = AppViewModel(app, sleepScope = sleepScope, sleepClockMs = { sleepScope.testScheduler.currentTime })
        val deadline = System.currentTimeMillis() + 60_000
        while (vm.core == CoreUi.Starting && System.currentTimeMillis() < deadline) {
            Thread.sleep(10)
            ShadowLooper.idleMainLooper()
        }
        val endpoint = CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "test-token", remoteWebUrl = "http://192.168.1.50:43218/")
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(endpoint))
        }
        AppViewModel::class.java.declaredMethods.first { it.name == "setCore" }.apply {
            isAccessible = true
            invoke(vm, CoreUi.Ready)
        }
        return vm
    }

    private fun pumpFrames() {
        repeat(4) {
            composeRule.idleMain()
            ShadowLooper.idleMainLooper()
        }
    }

    @Test
    fun aPhotoNoteRoutesToTheNotePage() {
        val photo = note("gallery")
        assertEquals(PhoneCardRoute.DYNAMIC_POST, phoneCardRouteFor(photo))
        assertEquals(OpenAction.DYNAMIC_POST, openActionFor(photo))
        val actions = phoneCardActionsFor(photo, canDislike = false, fromHistory = false)
        assertFalse("长按菜单不再提供会报 502 的「立即播放」", PhoneCardAction.PLAY in actions)
        assertTrue(PhoneCardAction.COLLECT in actions)

        val videoActions = phoneCardActionsFor(note("video"), canDislike = false, fromHistory = false, videoNote = true)
        assertTrue(PhoneCardAction.PLAY in videoActions)
        assertFalse("视频笔记没有追剧详情页可看", PhoneCardAction.DETAIL in videoActions)
    }

    @Test
    fun onlyACommunitysVideosSkipTheDetailPage() {
        // MyXHS sends no kind for a video note, Instagram "video".
        val video = MediaCard(source = xhs, id = "v1")
        for (layout in listOf("waterfall", "timeline")) {
            assertEquals(PhoneCardRoute.SHORT_FEED, phoneCardRouteFor(video, ModeInfo(xhs, layout = layout)))
            assertEquals(PhoneCardRoute.SHORT_FEED, phoneCardRouteFor(note("video"), ModeInfo(xhs, layout = layout)))
        }
        assertEquals(PhoneCardRoute.DETAIL, phoneCardRouteFor(MediaCard(Mode.of("emby"), "m1"), ModeInfo(Mode.of("emby"), isPlugin = true)))
        assertEquals("电视端不变", OpenAction.DETAIL, openActionFor(video))
    }

    @Test
    fun aPhotoNoteShowsItsPicturesTextAndCommentsAtOnce() {
        val vm = showXhs()
        composeRule.runMain { vm.openCard(note("gallery")) }
        waitFor { vm.dynamicPost?.body != null && "/api/v1/modes/xhs/comments" in paths }
        pumpFrames()
        composeRule.saveUiCapture("xhs-photo-note")

        composeRule.onNodeWithContentDescription("笔记图片 1/2").assertIsDisplayed()
        composeRule.onNodeWithText("1/2").assertIsDisplayed()
        composeRule.onNodeWithText("春日穿搭").assertIsDisplayed()
        composeRule.onNodeWithText("第一行正文 #春日").assertIsDisplayed()
        composeRule.onNodeWithText("OOTD").assertIsDisplayed()
        composeRule.onNodeWithText("春日").assertDoesNotExist()
        composeRule.onNodeWithText("小红").assertIsDisplayed()
        composeRule.onNodeWithContentDescription("评论输入框").assertIsDisplayed()
        assertFalse("图文笔记不应请求视频流", paths.any { it.startsWith("/api/v1/play") })

        // Like it, open a thread's replies and post a comment, all on the page.
        composeRule.onNodeWithText("10").performClick()
        waitFor { "/api/v1/play/interact" in paths && vm.dynamicPost?.actions?.liked == true }
        composeRule.onNodeWithText("11").assertExists()
        val page = composeRule.onNode(SemanticsMatcher.keyIsDefined(SemanticsProperties.VerticalScrollAxisRange))
        page.performScrollToNode(hasText("热门评论 7"))
        page.performScrollToNode(hasText("第二页评论"))
        page.performScrollToNode(hasText("展开 1 条回复"))
        composeRule.saveUiCapture("xhs-photo-note-comments")
        composeRule.onNodeWithText("展开 1 条回复").performClick()
        waitFor { composeRule.onAllNodesWithText("同意楼上").fetchSemanticsNodes().isNotEmpty() }
        composeRule.onNodeWithContentDescription("评论输入框").performTextInput("我也喜欢")
        composeRule.onNodeWithText("发送").performClick()
        waitFor { composeRule.onAllNodesWithText("我也喜欢").fetchSemanticsNodes().isNotEmpty() }
    }

    @Test
    fun aVideoNoteOpensInTheSwipePlayerLikeADouyinVideo() {
        val vm = showXhs()
        val video = MediaCard(source = xhs, id = "v1", title = "跳舞日常")
        val second = MediaCard(source = xhs, id = "v2", title = "第二条")
        composeRule.runMain { vm.openCard(video, listOf(note("gallery"), video, second)) }
        waitFor { vm.playback.session?.id == "v1" }
        pumpFrames()
        composeRule.saveUiCapture("xhs-video-note")

        assertTrue(vm.remote is RemoteState.ShortFeed)
        assertEquals("上下滑只在视频笔记之间切换", listOf("v1", "v2"), vm.playbackQueue?.cards?.map { it.id })
        for (film in listOf("开始观看", "主演")) composeRule.onNodeWithText(film, substring = true).assertDoesNotExist()
        composeRule.onNodeWithContentDescription("点赞").assertIsDisplayed()

        composeRule.onNodeWithContentDescription("评论").performClick()
        waitFor { composeRule.onAllNodesWithText("好看").fetchSemanticsNodes().isNotEmpty() }
        composeRule.onNodeWithText("评论 7").assertExists()
        composeRule.onNodeWithContentDescription("评论输入框").assertExists()
        composeRule.saveUiCapture("xhs-video-note-comments")
        composeRule.runMain { vm.playback.close() }
    }

    /** 查看详情 and 立即播放 lead to the same player: a note has no film page. */
    @Test
    fun everyWayToAVideoNoteEndsInTheSwipePlayer() {
        val vm = showXhs()
        val video = MediaCard(source = xhs, id = "v1", title = "跳舞日常")
        for (open in listOf<() -> Unit>({ vm.openDetail(video) }, { vm.playCardImmediately(video) })) {
            composeRule.runMain(open)
            waitFor { vm.playback.session?.id == "v1" }
            assertTrue(vm.remote is RemoteState.ShortFeed)
            composeRule.runMain { vm.intent(UiIntent.ClosePlayer) }
            waitFor { vm.remote !is RemoteState.ShortFeed }
        }
    }

    private fun showXhs(): AppViewModel {
        val vm = createReadyVm()
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides false) {
                Box(Modifier.size(412.dp, 900.dp)) { AppRoot(vm) }
            }
        }
        composeRule.runMain { vm.reloadModes() }
        waitFor { "comments" in vm.modeInfo(xhs).capabilities }
        return vm
    }

    private fun waitFor(ready: () -> Boolean) = composeRule.waitUntil(timeoutMillis = 60_000) {
        ShadowLooper.idleMainLooper()
        ready()
    }

    private fun assertAuthorsWorksShown() {
        waitFor { composeRule.onAllNodesWithText("小红的另一篇").fetchSemanticsNodes().isNotEmpty() }
        assertEquals("the author's page is asked for with the site's token", listOf("author:u1:tk="), authorChannels.filter { it.startsWith("author:") })
        assertFalse("the author's page is not a search for their name", "/api/v1/search" in paths)
    }

    @Test
    fun aPhotoNotesAuthorOpensTheirOwnNotes() {
        val vm = showXhs()
        composeRule.runMain { vm.openCard(note("gallery")) }
        waitFor { vm.dynamicPost?.body != null }
        pumpFrames()
        composeRule.onNodeWithText("小红").performClick()
        assertAuthorsWorksShown()
    }

    /** A note opened from 历史 has no token on its card: the playing session brings it. */
    @Test
    fun aVideoNotesAuthorOpensTheirOwnNotes() {
        val vm = showXhs()
        composeRule.runMain { vm.play(PlayRequest(xhs, "v1"), live = false) }
        waitFor { vm.playback.session?.id == "v1" }
        composeRule.runMain { vm.openCurrentPlayerCreator() }
        assertAuthorsWorksShown()
    }
}
