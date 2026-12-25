package dev.margbug.mydouyin.tv.player

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.lifecycle.viewModelScope
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.CoreStart
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.QualityOption
import dev.margbug.mydouyin.tv.core.RouteOption
import dev.margbug.mydouyin.tv.ui.AppRoot
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.CoreUi
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.awaitMain
import dev.margbug.mydouyin.tv.ui.runMain
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.cancel
import kotlinx.serialization.encodeToString
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/**
 * #1516: 懂片帝's 画质 and 线路 against a stub Core that, as the real one does, puts the quality asked for before the
 * route, goes on to 官方B when 官方V fails, and times out on MG.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class PluginLineSwitch1516Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val server = MockWebServer()
    private val plays = CopyOnWriteArrayList<PlayRequest>()
    private lateinit var vm: AppViewModel

    /** Holds the core's answer while closed. */
    @Volatile private var gate = CountDownLatch(0)

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val url = requireNotNull(request.requestUrl)
                if (url.encodedPath != "/api/v1/play") return MockResponse().addHeader("Connection", "close").setBody("{}")
                val req = CoreJson.decodeFromString<PlayRequest>(request.body.readUtf8())
                plays += req
                gate.await(20, TimeUnit.SECONDS)
                val line = req.quality.ifEmpty { req.routeId }.let { if (it == "official-v") "bytedance" else it }
                if (line == "mgzy") {
                    return MockResponse().addHeader("Connection", "close").setResponseCode(504)
                        .setBody("""{"error":{"code":"timeout","message":"请求超时","action":"retry"}}""")
                }
                val names = mapOf("bytevod-lv5" to "专享4K-Y", "bytevod-lv3" to "1080P-官方S", "bytedance" to "高清-官方B", "mgzy" to "MG资源网")
                val routes = mapOf("official-v" to "1080P-官方V", "bytevod-lv3" to "1080P-官方S", "bytevod-lv5" to "专享4K-Y")
                return MockResponse().addHeader("Connection", "close").setBody(CoreJson.encodeToString(PlaySession(
                    "session-${plays.size}", req.source, req.id, durationSec = 1440, streamUrl = url.resolve("/video.mp4").toString(),
                    qualities = names.map { (id, name) -> QualityOption(id, name, id == line) },
                    routes = routes.map { (id, name) -> RouteOption(id, name, id == line) },
                )))
            }
        }
        server.start()
        val app = compose.activity.application
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        vm = AppViewModel(app, startRuntime = { _, _ -> CoreStart.LibraryMissing("test") })
        await { vm.core != CoreUi.Starting }
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString())))
        }
        AppViewModel::class.java.getDeclaredMethod("setCore", CoreUi::class.java).apply {
            isAccessible = true
            invoke(vm, CoreUi.Ready)
        }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        compose.runMain { vm.play(PlayRequest(Mode.DONGPIAN, "av_1", routeId = "bytevod-lv3"), live = false) }
        await { playing() == "bytevod-lv3" }
    }

    @After fun tearDown() {
        gate.countDown()
        vm.viewModelScope.cancel()
        vm.playback.close()
        vm.client?.http?.connectionPool?.evictAll()
        server.shutdown()
    }

    private fun await(condition: () -> Boolean) = compose.awaitMain { condition() }

    private fun playing() = vm.playback.session?.qualities?.firstOrNull { it.active }?.id

    @Test fun aQualityBeingOpenedIsNamedAndARoutePickedAfterItOpens() {
        gate = CountDownLatch(1)
        compose.runMain { vm.switchQuality("bytevod-lv5") }
        await { plays.size == 2 }
        compose.onNodeWithText("正在切换到「专享4K-Y」…").assertExists()
        assertEquals("the one before plays on", "bytevod-lv3", playing())
        gate.countDown()
        await { playing() == "bytevod-lv5" && vm.streamSwitch == null }
        assertNull(vm.toast)

        compose.runMain { vm.switchRoute("bytevod-lv3") }
        await { playing() == "bytevod-lv3" && vm.streamSwitch == null }
        assertNull(vm.toast)
    }

    @Test fun aLineThatOpensAnotherOrFailsSaysSo() {
        compose.runMain { vm.switchRoute("official-v") }
        await { playing() == "bytedance" && vm.streamSwitch == null }
        assertEquals("「1080P-官方V」暂时放不了，已换到「高清-官方B」", vm.toast?.message)

        val before = vm.playback.session
        compose.runMain { vm.switchQuality("mgzy") }
        await { plays.last().quality == "mgzy" && vm.streamSwitch == null }
        assertEquals("没能切换到「MG资源网」：请求超时", vm.toast?.message)
        assertEquals("the one before plays on", before, vm.playback.session)
    }
}
