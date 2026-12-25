package dev.margbug.mydouyin.tv.player

import dev.margbug.mydouyin.tv.ui.runMain
import android.content.Context
import android.content.pm.ActivityInfo
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.media3.common.VideoSize
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.PREF_TV_SHORT_PROGRESS_HIDDEN
import dev.margbug.mydouyin.tv.ui.SettingsPane
import dev.margbug.mydouyin.tv.ui.TouchScreenOrientation
import dev.margbug.mydouyin.tv.ui.TvPlayerClockMode
import dev.margbug.mydouyin.tv.ui.loadTouchOrientation
import dev.margbug.mydouyin.tv.ui.loadTvPlayerClockMode
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-xhdpi")
class PlayerClockAndOrientationTest {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private lateinit var vm: AppViewModel

    @Before fun setup() {
        val app = compose.activity.application
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        vm = AppViewModel(app, startRuntime = { _, _ -> dev.margbug.mydouyin.tv.core.CoreStart.LibraryMissing("test") })
    }

    @After fun close() = vm.playback.close()

    @Test fun settingsCycleAndPersistIndependentlyForTouchAndTv() {
        val prefs = compose.activity.getSharedPreferences("browsing", Context.MODE_PRIVATE)
        assertEquals(TouchScreenOrientation.AUTO, vm.touchOrientation)
        assertEquals(TvPlayerClockMode.WITH_CONTROLS, vm.tvPlayerClockMode)
        var tv by mutableStateOf(false)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides tv) { SettingsPane(vm) } }
        val list = compose.onNode(hasScrollToIndexAction() and SemanticsMatcher.keyIsDefined(SemanticsProperties.VerticalScrollAxisRange))
        list.performScrollToNode(hasText("屏幕方向"))
        compose.onNodeWithText("播放时间显示").assertDoesNotExist()
        for (pref in listOf(TouchScreenOrientation.PORTRAIT, TouchScreenOrientation.LANDSCAPE, TouchScreenOrientation.AUTO)) {
            compose.onNodeWithText("屏幕方向").assertIsDisplayed().performClick()
            // Touch settings pick from an option sheet.
            compose.onNodeWithText(pref.label).performClick()
            compose.onNodeWithText(pref.label).assertIsDisplayed()
            assertEquals(pref, loadTouchOrientation(prefs))
        }
        compose.runMain { tv = true }
        list.performScrollToNode(hasText("播放时间显示"))
        compose.onNodeWithText("屏幕方向").assertDoesNotExist()
        for (mode in listOf(TvPlayerClockMode.ALWAYS, TvPlayerClockMode.OFF, TvPlayerClockMode.WITH_CONTROLS)) {
            compose.onNodeWithText("播放时间显示").assertIsDisplayed().performClick()
            compose.onNodeWithText(mode.label).assertIsDisplayed()
            assertEquals(mode, loadTvPlayerClockMode(prefs))
        }
        // #1157: the TV short feed's bottom progress line can stay hidden.
        list.performScrollToNode(hasText("短视频底部进度条"))
        compose.onNodeWithText("显示").assertIsDisplayed()
        compose.onNodeWithText("短视频底部进度条").performClick()
        compose.onNodeWithText("隐藏").assertIsDisplayed()
        assertEquals(true, prefs.getBoolean(PREF_TV_SHORT_PROGRESS_HIDDEN, false))
        compose.runMain { tv = false }
        compose.onNodeWithText("短视频底部进度条").assertDoesNotExist()
    }

    private fun play(source: Mode, id: String) {
        if (source == Mode.DOUYIN) vm.intent(UiIntent.PlayShort) else vm.intent(UiIntent.PlayLong(live = false))
        val session = PlaySession(id, source, id, streamUrl = "", title = "长标题".repeat(50))
        vm.playback.applyOpenedState(session, PlayRequest(source, id))
        vm.playback.onVideoSize(if (source == Mode.DOUYIN) VideoSize(720, 1280) else VideoSize(1280, 720))
    }

    private fun renderPlayer(tv: Boolean) {
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides tv) {
                when (val state = vm.remote) {
                    is RemoteState.LongPlayer -> LongPlayerScreen(vm, state)
                    is RemoteState.ShortFeed -> ShortFeedScreen(vm, state)
                    else -> Unit
                }
            }
        }
    }

    private fun checkOrientation(expected: Int) = compose.runMain {
        assertEquals(expected, compose.activity.requestedOrientation)
    }

    @Test fun rotationButtonOnlyOverridesTheCurrentVideo() {
        vm.chooseTouchOrientation(TouchScreenOrientation.LANDSCAPE)
        play(Mode.DOUYIN, "1")
        renderPlayer(tv = false)
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.onNodeWithText("竖屏").performClick()
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT)
        compose.runMain { play(Mode.DOUYIN, "2") }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.runMain {
            vm.chooseTouchOrientation(TouchScreenOrientation.PORTRAIT)
            play(Mode.BILI, "3")
        }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT)
        compose.runMain { vm.playback.manualLandscape = true }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.runMain {
            val nextPart = checkNotNull(vm.playback.session).copy(sessionId = "part-2", currentEpisodeIndex = 1)
            vm.playback.applyOpenedState(nextPart, PlayRequest(Mode.BILI, "3", episodeIndex = 1))
        }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT)
        compose.runMain { vm.playback.manualLandscape = true }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.runMain { vm.intent(UiIntent.ClosePlayer) }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT)
    }

    @Test fun rotationButtonOverridesOnlyTheOpenHongguoDrama() {
        vm.chooseTouchOrientation(TouchScreenOrientation.LANDSCAPE)
        val episodes = List(2) { Episode(it, "ep-$it") }
        fun open(id: String, index: Int) {
            val session = PlaySession(
                "$id-$index", Mode.HONGGUO, id, streamUrl = "", isVertical = true,
                episodes = episodes, currentEpisodeIndex = index,
            )
            vm.playback.applyOpenedState(session, PlayRequest(Mode.HONGGUO, id, episodeIndex = index))
        }
        vm.intent(UiIntent.PlayShort)
        open("a", 0)
        renderPlayer(tv = false)
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.onNodeWithText("竖屏").performClick()
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT)
        compose.runMain { open("a", 1) }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT)
        compose.runMain { open("b", 1) }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.onNodeWithText("竖屏").performClick()
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT)
        compose.runMain { vm.intent(UiIntent.ClosePlayer) }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.runMain {
            vm.intent(UiIntent.PlayShort)
            open("b", 1)
        }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
    }

    /** #1542: a MyTV drama in full screen dropped back to portrait at every next episode. */
    @Test fun aDramaInFullScreenStaysLandscapeForItsNextEpisodes() {
        fun open(asked: String, opened: String, index: Int) {
            val session = PlaySession("$opened-$index", Mode.TVBOX, opened, streamUrl = "", episodes = List(3) { Episode(it, "$it") }, currentEpisodeIndex = index)
            vm.playback.applyOpenedState(session, PlayRequest(Mode.TVBOX, asked, episodeIndex = index))
        }
        vm.intent(UiIntent.PlayLong(live = false))
        open("a::1", "a::1", 0)
        renderPlayer(tv = false)
        compose.runMain { vm.playback.manualLandscape = true }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.runMain { open("a::1", "a::1", 1) }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        // The site failed and the core opened the episode on another one.
        compose.runMain { open("a::1", "b::9", 2) }
        checkOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)
        compose.runMain { open("c::3", "c::3", 0) }
        assertEquals("another title starts as titles do", null, vm.playback.manualLandscape)
    }

    @Test @Config(sdk = [23, 28])
    fun tvPlayersShowClockInTopRightWithRoomForTheTitle() {
        play(Mode.BILI, "1")
        renderPlayer(tv = true)
        val time = Regex("([01]\\d|2[0-3]):[0-5]\\d")
        val clock = compose.onNode(SemanticsMatcher("HH:mm") { node ->
            node.config.getOrElse(SemanticsProperties.Text) { emptyList() }.any { it.text.matches(time) }
        })
        val bounds = clock.assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        val title = compose.onNodeWithText("长标题", substring = true).fetchSemanticsNode().boundsInRoot
        assertTrue(title.right < bounds.left)
        assertTrue(bounds.top <= title.bottom)
        compose.runMain { play(Mode.DOUYIN, "2") }
        assertEquals(bounds.topRight, clock.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.topRight)
        compose.runMain { vm.chooseTvPlayerClockMode(TvPlayerClockMode.OFF) }
        clock.assertDoesNotExist()
    }
}
