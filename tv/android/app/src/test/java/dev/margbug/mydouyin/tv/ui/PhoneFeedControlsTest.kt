package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.MutableState
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.click
import androidx.compose.ui.test.doubleClick
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.swipeUp
import dev.margbug.mydouyin.tv.player.TouchLock
import dev.margbug.mydouyin.tv.remote.RemoteState
import androidx.compose.ui.test.getBoundsInRoot
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.ui.phone.FEED_SCRUBBER_TOUCH_HEIGHT
import dev.margbug.mydouyin.tv.ui.phone.SHORT_PEEK_PROGRESS_TAG
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayActions
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.player.PlaybackController
import dev.margbug.mydouyin.tv.ui.phone.CONTROLS_HIDE_AFTER_MS
import dev.margbug.mydouyin.tv.ui.phone.PhoneOverlaySettingsPage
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

/** The phone feed's controls, 红果 刷剧's unless said: 自动隐藏控制栏 (#1118, #1522), the progress bar's two places (#1124), 锁屏 (#1119). */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PhoneFeedControlsTest {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val vms = mutableListOf<AppViewModel>()
    private val drama = MediaCard(Mode.HONGGUO, "1001", "短剧甲", isVertical = true, totalEpisodes = 2)
    private val clip = MediaCard(Mode.DOUYIN, "d0", "抖音短片", author = "作者0", isVertical = true, durationSec = 60)
    private var signedIn = false

    @Before fun start() {
        core.start()
        core.route = route@{ req, body ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/modes/hongguo/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"刷剧","kind":"short_feed"}]}""")
                "/api/v1/modes/hongguo/feed" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = listOf(drama))))
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}""")
                "/api/v1/modes/douyin/feed" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = listOf(clip))))
                "/api/v1/play" -> {
                    val r = CoreJson.decodeFromString<PlayRequest>(body)
                    if (r.source == Mode.DOUYIN) {
                        // As core's douyinActions: only a signed-in account can like.
                        return@route PhoneTestCore.json(CoreJson.encodeToString(PlaySession(
                            "s-${r.id}", Mode.DOUYIN, r.id, title = clip.title, streamUrl = core.server.url("/video.mp4").toString(),
                            isVertical = true, durationSec = 60, actions = PlayActions(canLike = signedIn, canCollect = signedIn),
                        )))
                    }
                    val session = PlaySession(
                        sessionId = "s-${r.episodeIndex}", source = r.source, id = r.id, title = drama.title,
                        streamUrl = core.server.url("/video.mp4").toString(), isVertical = true, durationSec = 60,
                        episodes = List(2) { Episode(index = it, id = "ep$it", title = "第${it + 1}集") },
                        currentEpisodeIndex = r.episodeIndex,
                    )
                    PhoneTestCore.json(CoreJson.encodeToString(session))
                }
                "/video.mp4" -> PhoneTestCore.json("", 404)
                else -> null
            }
        }
    }

    @After fun stop() {
        compose.runMain { vms.forEach { it.playback.close() } }
        core.stop()
    }

    /** 刷剧 playing, with the stream's own failure settled so only the test says whether it plays. */
    private fun bingeFeed(card: MediaCard = drama, setup: (AppViewModel) -> Unit = {}): AppViewModel {
        val vm = core.readyVm(card.source).also { vms += it }
        setup(vm)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.playback.session?.id == card.id }
        compose.runMain { vm.playback.onFirstFrameRendered() }
        compose.idleMain()
        playing(vm, true)
        return vm
    }

    @Suppress("UNCHECKED_CAST")
    private fun playing(vm: AppViewModel, on: Boolean) = compose.runMain {
        val field = PlaybackController::class.java.getDeclaredField("isPlaying\$delegate").apply { isAccessible = true }
        (field.get(vm.playback) as MutableState<Boolean>).value = on
    }

    private fun advance(ms: Long) {
        compose.mainClock.advanceTimeBy(ms)
        compose.idleMain()
    }

    private fun controlsShown() = compose.onAllNodes(hasText("播放设置")).fetchSemanticsNodes().isNotEmpty()

    // ------------------------------------------------------------------ 自动隐藏控制栏 (#1118)

    @Test fun theSwitchLivesInOverlaySettings() {
        val vm = core.readyVm(Mode.HONGGUO).also { vms += it }
        compose.setContent { PhoneOverlaySettingsPage(vm, onBack = {}, openPicker = {}) }
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasText("自动隐藏控制栏"))
        compose.onNodeWithText("自动隐藏控制栏").performClick()
        compose.runMain { assertTrue(vm.phoneOverlay.appearance.autoHideControls) }
    }

    @Test fun controlsStayWithAutoHideOff() {
        bingeFeed()
        advance(CONTROLS_HIDE_AFTER_MS * 2)
        assertTrue("off by default: the controls stay", controlsShown())
    }

    @Test fun controlsHideAfterTwoAndAHalfSecondsAndATouchRestartsTheCount() {
        val vm = bingeFeed { it.phoneOverlay.updateAppearance { a -> a.copy(autoHideControls = true) } }
        advance(2_000)
        assertTrue(controlsShown())
        // A finger landing anywhere, here one lifted off without a tap, counts the 2.5 s again.
        compose.onRoot().performTouchInput {
            down(center)
            cancel()
        }
        advance(2_000)
        assertTrue("4 s in, but only 2 s since the touch", controlsShown())
        advance(700)
        assertTrue("2.7 s after the touch they go", !controlsShown())
        compose.onNodeWithText("设置").assertDoesNotExist()

        // The tap that shows the controls (双击暂停, the default) brings them back, with the dock.
        compose.onRoot().performTouchInput { click(center) }
        advance(400)
        assertTrue(controlsShown())
        compose.onNodeWithText("设置").assertIsDisplayed()
        assertTrue("the tap did not pause", vm.playback.isPlaying)
    }

    @Test fun pausedScrubbingOrUnderASheetTheControlsStay() {
        val vm = bingeFeed { it.phoneOverlay.updateAppearance { a -> a.copy(autoHideControls = true) } }
        playing(vm, false)
        advance(CONTROLS_HIDE_AFTER_MS + 1_000)
        assertTrue("paused, they stay", controlsShown())

        playing(vm, true)
        val bar = compose.onNodeWithContentDescription("播放进度")
        bar.performTouchInput { down(centerLeft) }
        advance(CONTROLS_HIDE_AFTER_MS + 1_000)
        assertTrue("held on the progress bar, they stay", controlsShown())
        bar.performTouchInput { up() }

        compose.onNodeWithText("播放设置").performClick()
        advance(CONTROLS_HIDE_AFTER_MS + 1_000)
        compose.onNodeWithText("1.5×").assertIsDisplayed()
        compose.activity.onBackPressedDispatcher.onBackPressed()
        compose.idleMain()
        assertTrue("back from the sheet, they are still there", controlsShown())
        advance(CONTROLS_HIDE_AFTER_MS + 200)
        assertTrue("and go 2.5 s later", !controlsShown())
    }

    private fun authorShown() = compose.onAllNodes(hasText("@作者0")).fetchSemanticsNodes().isNotEmpty()

    private fun autoHidingDouyin() = bingeFeed(clip) { it.phoneOverlay.updateAppearance { a -> a.copy(autoHideControls = true) } }

    @Test fun signedOutDouyinHidesItsControls() {
        autoHidingDouyin()
        assertTrue(authorShown())
        advance(CONTROLS_HIDE_AFTER_MS + 200)
        assertTrue(!authorShown())
    }

    /** #1522: signed in, a tap pauses, so the tap on hidden controls brings them back first. */
    @Test fun signedInDouyinHidesItsControlsAndATapBringsThemBackBeforeItPauses() {
        signedIn = true
        val vm = autoHidingDouyin()
        fun tap() {
            compose.onRoot().performTouchInput { click(center) }
            advance(400)
        }
        fun paused() = compose.runMain { vm.playback.player?.playWhenReady == false }
        assertTrue(authorShown())
        advance(CONTROLS_HIDE_AFTER_MS + 200)
        assertTrue("2.7 s in they are gone", !authorShown())

        val before = paused()
        tap()
        assertTrue("a tap brings them back", authorShown())
        assertEquals("and does not pause", before, paused())
        advance(CONTROLS_HIDE_AFTER_MS)
        assertTrue("left alone they go again", !authorShown())

        tap()
        tap()
        assertEquals("shown, a tap pauses as before", !before, paused())
        playing(vm, false)
        advance(CONTROLS_HIDE_AFTER_MS + 200)
        assertTrue("paused, they stay", authorShown())
    }

    // ------------------------------------------------------------------ 进度条抬高 (#1124)

    @Test fun withControlsTheBarSitsBesideTheTimeAndHiddenAHairlineHugsTheBottom() {
        bingeFeed()
        val bar = compose.onNodeWithContentDescription("播放进度").getBoundsInRoot()
        val time = compose.onNodeWithText("00:00 / 01:00").getBoundsInRoot()
        assertTrue("a thumb-sized bar: ${(bar.bottom - bar.top)}", (bar.bottom - bar.top) >= FEED_SCRUBBER_TOUCH_HEIGHT)
        val timeMiddle = (time.top + time.bottom) / 2
        assertTrue("the time sits on the bar's row: $time vs $bar", timeMiddle > bar.top && timeMiddle < bar.bottom)
        assertTrue("the time follows the bar", time.left >= bar.right)
        compose.onNodeWithTag(SHORT_PEEK_PROGRESS_TAG).assertDoesNotExist()

        // 双击暂停 (the default): a tap hides the controls, leaving the hairline at the very bottom.
        compose.onRoot().performTouchInput { click(center) }
        advance(400)
        compose.onNodeWithContentDescription("播放进度").assertDoesNotExist()
        val peek = compose.onNodeWithTag(SHORT_PEEK_PROGRESS_TAG).assertExists().getBoundsInRoot()
        val root = compose.onRoot().getBoundsInRoot()
        assertEquals("flush with the bottom", root.bottom.value, peek.bottom.value, 0.5f)
        assertTrue("a hairline: ${(peek.bottom - peek.top)}", (peek.bottom - peek.top) <= 2.dp)

        compose.onRoot().performTouchInput { click(center) }
        advance(400)
        compose.onNodeWithContentDescription("播放进度").assertExists()
        compose.onNodeWithTag(SHORT_PEEK_PROGRESS_TAG).assertDoesNotExist()
    }

    // ------------------------------------------------------------------ 红果隐藏进度条 (#1500)

    private fun barShown() = compose.onAllNodesWithContentDescription("播放进度").fetchSemanticsNodes().isNotEmpty()

    @Test fun hiddenTheBarIsGoneWhilePlayingAndBackWhilePaused() {
        val vm = bingeFeed()
        val bar = compose.onNodeWithContentDescription("播放进度").getBoundsInRoot()
        val options = compose.onNodeWithText("播放设置").getBoundsInRoot()

        compose.onNodeWithText("播放设置").performClick()
        compose.idleMain()
        compose.onNodeWithText("隐藏进度条").performScrollTo().performClick()
        advance(600)
        assertTrue("the switch turns it on", vm.hongguoProgressHidden)
        assertTrue("playing, there is no bar", !barShown())
        assertTrue(controlsShown())
        assertEquals("the controls stay where they were", options, compose.onNodeWithText("播放设置").getBoundsInRoot())

        // A tap where the bar was reaches the picture: it hides the controls and seeks nowhere.
        val before = compose.runMain { vm.playback.positionMs() }
        compose.onRoot().performTouchInput { click(Offset(bar.right.toPx() / 2, (bar.top + bar.bottom).toPx() / 2)) }
        advance(400)
        assertTrue(!controlsShown())
        compose.onNodeWithTag(SHORT_PEEK_PROGRESS_TAG).assertDoesNotExist()
        compose.runMain { assertEquals(before, vm.playback.positionMs()) }
        compose.onRoot().performTouchInput { click(center) }
        advance(400)

        compose.onRoot().performTouchInput { doubleClick(center) }
        advance(400)
        assertTrue("paused, the bar is there to seek with", barShown())
        compose.onRoot().performTouchInput { doubleClick(center) }
        advance(400)
        assertTrue("and goes when it plays on", !barShown())

        val next = core.readyVm(Mode.HONGGUO).also { vms += it }
        assertTrue("kept for the next run", next.hongguoProgressHidden)
    }

    // ------------------------------------------------------------------ 锁屏 (#1119)

    private fun unlockKeyShown() = compose.onAllNodes(hasContentDescription("解锁屏幕")).fetchSemanticsNodes().isNotEmpty()

    @Test fun lockedFeedTakesNoTouchAndBackOnlyShowsTheUnlockKey() {
        val vm = bingeFeed()
        compose.onNodeWithText("锁屏").performClick()
        compose.idleMain()
        assertTrue("locking hides the controls", !controlsShown())
        compose.onNodeWithText("设置").assertDoesNotExist()
        compose.onNodeWithTag(SHORT_PEEK_PROGRESS_TAG).assertExists()
        assertTrue("with the unlock key for a moment", unlockKeyShown())
        advance(TouchLock.ICON_MS + 500)
        assertTrue(!unlockKeyShown())

        // A swipe up does not reach the next episode, and a tap only brings up the key.
        compose.onRoot().performTouchInput { swipeUp() }
        advance(600)
        compose.runMain { assertEquals(0, vm.playback.session?.currentEpisodeIndex) }
        compose.onRoot().performTouchInput { click(center) }
        advance(400)
        assertTrue(!controlsShown())
        assertTrue(unlockKeyShown())

        advance(TouchLock.ICON_MS + 500)
        compose.runMain { compose.activity.onBackPressedDispatcher.onBackPressed() }
        compose.idleMain()
        assertTrue("back stays on 刷剧", vm.remote is RemoteState.Browse && vm.page == Page.FEED)
        assertTrue("and shows the key", unlockKeyShown())

        compose.onNodeWithContentDescription("解锁屏幕").performClick()
        compose.idleMain()
        assertTrue("unlocking brings the controls back", controlsShown())
        compose.onNodeWithText("设置").assertIsDisplayed()
    }

    @Test fun leavingTheFeedUnlocksIt() {
        val vm = bingeFeed()
        compose.onNodeWithText("锁屏").performClick()
        compose.runMain { vm.showPage(Page.SETTINGS) }
        compose.idleMain()
        compose.runMain { vm.showPage(Page.FEED) }
        core.await { vm.playback.session?.id == drama.id }
        compose.idleMain()
        assertTrue("back on 刷剧 it is unlocked", controlsShown())
        assertTrue(!unlockKeyShown())
    }
}
