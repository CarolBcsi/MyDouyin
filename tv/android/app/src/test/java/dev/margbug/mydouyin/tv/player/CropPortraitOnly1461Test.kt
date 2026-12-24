package dev.margbug.mydouyin.tv.player

import android.view.View
import android.view.ViewGroup
import androidx.activity.ComponentActivity
import androidx.annotation.OptIn
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.media3.common.C
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.PlayerView
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.VideoScaleMode
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppRoot
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.PhoneTestCore
import dev.margbug.mydouyin.tv.ui.idleMain
import dev.margbug.mydouyin.tv.ui.runMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

/** #1461: 铺满裁剪 crops portrait videos only; a landscape one is shown whole. */
@OptIn(UnstableApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "sw412dp-w412dp-h915dp-port-xhdpi")
class CropPortraitOnly1461Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private lateinit var vm: AppViewModel

    @Before fun setUp() {
        core.start()
        core.route = { req, body -> if (req.method == "PUT") PhoneTestCore.json(body) else null }
        vm = core.readyVm(Mode.DOUYIN)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
    }

    @After fun tearDown() {
        compose.runMain { vm.playback.close() }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    /** Opens a video the core calls vertical or not, which has reported no size yet. */
    private fun open(scale: VideoScaleMode, vertical: Boolean) {
        val s = PlaySession("s", Mode.DOUYIN, "v", streamUrl = "", isVertical = vertical, aspectRatio = if (vertical) 9f / 16f else 16f / 9f)
        compose.runMain {
            vm.updateSettings { it.copy(shortVideoScale = scale, danmakuEnabled = false) }
            vm.intent(UiIntent.PlayShort)
            vm.playback.applyOpenedState(s, PlayRequest(s.source, s.id), origin = MediaCard(s.source, s.id, isVertical = vertical))
        }
        compose.idleMain()
    }

    /** The size the player reports: Media3 has already swapped a video turned 90° or 270° by its metadata. */
    private fun size(width: Int, height: Int) {
        compose.runMain { vm.playback.onVideoSize(VideoSize(width, height)) }
        compose.idleMain()
    }

    private fun playerView(root: View): PlayerView? = root as? PlayerView
        ?: (root as? ViewGroup)?.let { g -> (0 until g.childCount).firstNotNullOfOrNull { playerView(g.getChildAt(it)) } }

    private fun assertShown(cropped: Boolean) = compose.runMain {
        val view = checkNotNull(playerView(compose.activity.window.decorView))
        assertEquals(if (cropped) AspectRatioFrameLayout.RESIZE_MODE_FILL else AspectRatioFrameLayout.RESIZE_MODE_FIT, view.resizeMode)
        assertEquals(if (cropped) C.VIDEO_SCALING_MODE_SCALE_TO_FIT_WITH_CROPPING else C.VIDEO_SCALING_MODE_SCALE_TO_FIT, vm.playback.videoScaling)
        val stage = 412f / 915f
        assertEquals(if (cropped) stage else vm.playback.videoAspect, view.width.toFloat() / view.height, 0.01f)
    }

    @Test fun aPortraitVideoFillsTheScreenFromTheStart() {
        open(VideoScaleMode.CROP_ZOOM, vertical = true)
        // Its codec opens cropping, before any size is reported (#1204).
        assertShown(cropped = true)
        size(1080, 1920)
        assertShown(cropped = true)
        size(1080, 1080)
        assertShown(cropped = true)
    }

    @Test fun aLandscapeVideoIsShownWhole() {
        open(VideoScaleMode.CROP_ZOOM, vertical = false)
        assertShown(cropped = false)
        size(1920, 1080)
        assertShown(cropped = false)
        assertEquals("the setting stays", VideoScaleMode.CROP_ZOOM, vm.settings.shortVideoScale)
    }

    @Test fun theSizeReportedOverrulesTheCore() {
        // A file stored 1080×1920 and turned 90° is reported as it is seen, 1920×1080.
        open(VideoScaleMode.CROP_ZOOM, vertical = true)
        size(1920, 1080)
        assertShown(cropped = false)
        // And one stored 1920×1080 turned 270° as 1080×1920. No size at all changes nothing.
        size(1080, 1920)
        assertShown(cropped = true)
        size(0, 0)
        assertShown(cropped = true)
    }

    @Test fun theOtherModesTreatALandscapeVideoAsBefore() {
        open(VideoScaleMode.FIT_CENTER, vertical = false)
        size(1920, 1080)
        assertShown(cropped = false)
        compose.runMain { vm.updateSettings { it.copy(shortVideoScale = VideoScaleMode.STRETCH_FILL) } }
        compose.idleMain()
        compose.runMain {
            assertEquals(AspectRatioFrameLayout.RESIZE_MODE_FILL, playerView(compose.activity.window.decorView)?.resizeMode)
            assertEquals(C.VIDEO_SCALING_MODE_SCALE_TO_FIT, vm.playback.videoScaling)
        }
    }
}
