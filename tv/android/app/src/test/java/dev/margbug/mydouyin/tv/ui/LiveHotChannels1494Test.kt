package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.performClick
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreStart
import dev.margbug.mydouyin.tv.core.Mode
import java.util.concurrent.CopyOnWriteArrayList
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** #1494: MyLive on the TV lists each platform's popular rooms, Twitch's among them, with nothing followed. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w960dp-h540dp-land-television")
class LiveHotChannels1494Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()

    private lateinit var server: MockWebServer

    @Volatile private var twitchDown = false
    private val posted = CopyOnWriteArrayList<String>()

    private fun room(id: String, title: String, author: String, badge: String) =
        """{"source":"live","id":"$id","title":"$title","author":"$author","aspect":"16:9","badge":"$badge","isLive":true}"""

    @Before
    fun setUp() {
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val url = requireNotNull(request.requestUrl)
                if (request.method == "POST") posted.add(url.encodedPath)
                val ok = MockResponse().addHeader("Connection", "close")
                return when (url.encodedPath) {
                    "/api/v1/modes/live/channels" -> ok.setBody(
                        """{"channels":[{"id":"live","title":"开播中","kind":"live"},{"id":"twitch","title":"Twitch","kind":"live"},
                        {"id":"rec_huya","title":"虎牙热门","kind":"live"},{"id":"rec_douyu","title":"斗鱼热门","kind":"live"},
                        {"id":"rec_twitch","title":"Twitch热门","kind":"live"}]}""",
                    )
                    "/api/v1/modes/live/feed" -> when (url.queryParameter("channel") + "/" + url.queryParameter("cursor").orEmpty()) {
                        "rec_huya/" -> ok.setBody("""{"items":[${room("huya:998", "新主播", "楚河", "[虎牙] 直播中")}],"nextCursor":"p2","hasMore":true}""")
                        "rec_huya/p2" -> ok.setBody("""{"items":[${room("huya:7", "第二页", "七", "[虎牙] 直播中")}],"nextCursor":"p3","hasMore":true}""")
                        "rec_twitch/" -> if (twitchDown) {
                            ok.setResponseCode(502).setBody("""{"error":{"code":"need_proxy","message":"连不上 Twitch，请检查设置里的海外代理","action":"proxy"}}""")
                        } else {
                            ok.setBody("""{"items":[${room("twitch:strogo", "bo3", "StRoGo", "[Twitch] 直播中")}]}""")
                        }
                        else -> ok.setBody("""{"items":[]}""")
                    }
                    else -> ok.setBody("{}")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    private fun shown(text: String) =
        compose.onAllNodes(hasText(text, substring = true)).fetchSemanticsNodes().isNotEmpty()

    @Test
    fun popularRoomsOfEachPlatformListPageAndOpen() {
        val vm = AppViewModel(compose.activity.application, startRuntime = { _, _ -> CoreStart.LibraryMissing("test") })
        compose.awaitMain { vm.core != CoreUi.Starting }
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "t")))
        }
        compose.runMain { vm.selectMode(Mode.LIVE) }
        compose.awaitMain { vm.channels.valueOrNull != null }
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                vm.currentChannel()?.let { ChannelPane(vm, it) }
            }
        }
        fun open(id: String) = compose.runMain { vm.selectChannel(vm.channels.valueOrNull!!.first { it.id == id }) }

        // Nobody followed: the page says where rooms are.
        compose.awaitMain { shown("还没有开播的关注主播") && shown("Twitch热门") }

        open("rec_huya")
        compose.awaitMain { shown("新主播") && shown("第二页") }
        val key = vm.feedKey(Mode.LIVE, "rec_huya")
        compose.awaitMain { vm.feeds[key]?.load?.valueOrNull?.hasMore == false }
        assertEquals(listOf("huya:998", "huya:7"), vm.feeds[key]!!.load.valueOrNull!!.items.map { it.id })

        open("rec_douyu")
        compose.awaitMain { shown("暂时没有热门直播") }

        twitchDown = true
        open("rec_twitch")
        compose.awaitMain { shown("连不上 Twitch") && shown("用手机填写代理") }
        twitchDown = false
        compose.runMain { vm.reloadFeed() }
        compose.awaitMain { shown("StRoGo") || shown("bo3") }
        compose.onNode(hasClickAction() and hasText("直播")).performClick()
        compose.awaitMain { "/api/v1/play" in posted }
    }
}
