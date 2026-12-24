package dev.margbug.mydouyin.tv.ui

import android.graphics.Bitmap
import android.graphics.Canvas
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.DpRect
import androidx.compose.ui.unit.height
import androidx.compose.ui.unit.width
import androidx.media3.common.VideoSize
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.DanmakuInfo
import dev.margbug.mydouyin.tv.core.DanmakuMode
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.player.CueTrack
import dev.margbug.mydouyin.tv.player.DANMAKU_LAYER_TAG
import dev.margbug.mydouyin.tv.remote.RemoteState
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
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowLooper

/**
 * #1458: on a phone in landscape a 9:16 video's danmaku fly across the whole screen from its top, and 显示区域
 * reaches down to the controls; upright they are where they were.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "sw390dp-w844dp-h390dp-land-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class LandscapeDanmaku1458Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private var vm: AppViewModel? = null

    private fun card(i: Int) = MediaCard(Mode.DOUYIN, "d$i", "抖音短片$i", author = "作者$i", aspect = Aspect.VERTICAL, isVertical = true, durationSec = 15)

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}""")
                "/api/v1/modes/douyin/feed" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = (0 until 3).map(::card))))
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString(PlayRequest.serializer(), body).id
                    PhoneTestCore.json(CoreJson.encodeToString(PlaySession(
                        "s-$id", Mode.DOUYIN, id, streamUrl = core.server.url("/$id.mp4").toString(), isVertical = true, durationSec = 15,
                        aspectRatio = 9f / 16f, danmaku = DanmakuInfo(supported = true, mode = DanmakuMode.VOD),
                    )))
                }
                "/api/v1/settings" -> if (req.method == "PUT") PhoneTestCore.json(body) else null
                else -> if (url.encodedPath.endsWith(".mp4")) PhoneTestCore.json("", code = 404) else null
            }
        }
    }

    @After fun tearDown() {
        compose.runMain { vm?.playback?.close() }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    private fun await(ready: () -> Boolean) = compose.waitUntil(60_000) {
        compose.mainClock.advanceTimeBy(100)
        ShadowLooper.idleMainLooper()
        ready()
    }

    /** 推荐, or with [fullScreen] a video opened from a list, with danmaku given [area] of the height. */
    private fun open(area: Float, fullScreen: Boolean = false): AppViewModel {
        val vm = core.readyVm(Mode.DOUYIN).also { this.vm = it }
        compose.runMain {
            if (fullScreen) vm.toggleDouyinRecommendGrid()
            vm.updateSettings { it.copy(danmakuArea = area) }
        }
        // The danmaku layer draws every frame, so the clock never idles on its own: drive it by hand.
        compose.mainClock.autoAdvance = false
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        if (fullScreen) compose.runMain { vm.openCard(card(0), listOf(card(0)), "douyin/recommend") }
        await { vm.playback.session?.id == "d0" && compose.onAllNodes(hasTestTag(DANMAKU_LAYER_TAG)).fetchSemanticsNodes().isNotEmpty() }
        assertEquals(fullScreen, vm.remote is RemoteState.ShortFeed)
        compose.runMain { vm.playback.onVideoSize(VideoSize(1080, 1920)) }
        settle()
        return vm
    }

    private fun settle() = repeat(3) {
        compose.mainClock.advanceTimeBy(100)
        ShadowLooper.idleMainLooper()
    }

    private fun layer(): DpRect = compose.onNodeWithTag(DANMAKU_LAYER_TAG).getUnclippedBoundsInRoot()

    private fun assertLayer(top: Float, height: Float) {
        val b = layer()
        assertEquals("left", 0f, b.left.value, 0.5f)
        assertEquals("width", compose.activity.resources.configuration.screenWidthDp.toFloat(), b.width.value, 0.5f)
        assertEquals("top", top, b.top.value, 0.5f)
        assertEquals("height", height, b.height.value, 1f)
    }

    @Test fun recommendInLandscapeFliesFromTheTopAcrossTheScreen() {
        val vm = open(area = 1f)
        assertLayer(top = 0f, height = 390f - 56f)
        // Rows to the controls: 334 dp of 14.5 sp text at 1.45 is fifteen. Robolectric never draws, so draw once.
        val lanes = compose.runMain {
            val root = compose.activity.window.decorView
            root.draw(Canvas(Bitmap.createBitmap(root.width, root.height, Bitmap.Config.ARGB_8888)))
            vm.playback.danmaku.laneCount
        }
        assertEquals(15, lanes)
    }

    @Test fun theAreaSettingSizesTheLandscapeLayer() {
        val vm = open(area = 0.5f)
        assertLayer(top = 0f, height = (390f - 56f) * 0.5f)
        compose.runMain { vm.updateSettings { it.copy(danmakuArea = 0.75f) } }
        settle()
        assertLayer(top = 0f, height = (390f - 56f) * 0.75f)
    }

    @Test fun aVideoOpenedFullScreenDoesTheSameAndStaysOffItsCaptions() {
        val vm = open(area = 1f, fullScreen = true)
        assertLayer(top = 0f, height = 390f - 56f)
        compose.runMain { showCaptions(vm) }
        settle()
        assertTrue("captions keep their place under the danmaku", layer().bottom.value <= 390f - 172f)
    }

    private fun showCaptions(vm: AppViewModel) {
        val field = vm.playback.javaClass.getDeclaredField("cues\$delegate").apply { isAccessible = true }
        @Suppress("UNCHECKED_CAST")
        (field.get(vm.playback) as androidx.compose.runtime.MutableState<CueTrack?>).value = CueTrack(emptyList(), bilingual = false)
    }

    @Test
    @Config(qualifiers = "sw390dp-w390dp-h844dp-port-xhdpi")
    fun uprightRecommendStaysUnderTheHeader() {
        open(area = 0.35f)
        assertLayer(top = 60f, height = (844f - 60f) * 0.35f)
    }

    @Test
    @Config(qualifiers = "sw390dp-w390dp-h844dp-port-xhdpi")
    fun uprightFullScreenIsAsItWas() {
        open(area = 1f, fullScreen = true)
        assertLayer(top = 0f, height = 844f)
    }
}
