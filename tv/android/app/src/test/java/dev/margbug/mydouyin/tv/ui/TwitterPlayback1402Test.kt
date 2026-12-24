package dev.margbug.mydouyin.tv.ui

import android.content.Context
import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.media.AudioManager
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTouchInput
import androidx.media3.common.VideoSize
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.FilterOption
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.ui.phone.LandscapeSwipe
import dev.margbug.mydouyin.tv.ui.phone.LandscapeSwipes
import dev.margbug.mydouyin.tv.ui.phone.PhoneOverlayPrefs
import dev.margbug.mydouyin.tv.ui.phone.StagePan
import dev.margbug.mydouyin.tv.ui.phone.StageStrip
import dev.margbug.mydouyin.tv.ui.phone.VIDEOLESS_PAGES_MAX
import dev.margbug.mydouyin.tv.ui.phone.VIDEO_WATERFALL_TAG
import dev.margbug.mydouyin.tv.ui.phone.classifyStagePan
import dev.margbug.mydouyin.tv.ui.phone.landscapeSwipePicker
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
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
 * #1402 on 推特's videos: landscape holds from swipe to swipe, each strip of a landscape picture swipes as the user
 * picked, and the avatar opens the author's videos.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "sw390dp-w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class TwitterPlayback1402Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val twitter = Mode.of("twitter")
    private val vms = mutableListOf<AppViewModel>()
    private val original = ActivityInfo.SCREEN_ORIENTATION_USER_PORTRAIT
    private var orientation by mutableStateOf<Int?>(null)

    /** What an author's page answers, by cursor. */
    private var authorPages: (String) -> FeedPage = { FeedPage() }

    private fun tweet(id: String, video: Boolean = true) = MediaCard(
        twitter, id, "推文 $id", author = "漫游者", authorId = "roamer",
        extra = buildJsonObject {
            if (video) put("playable", true) else put("contentKind", "gallery")
            put("authorToken", "42")
            put("posterAspect", if (id.last().digitToInt() % 2 == 0) 0.56 else 1.78)
        },
    )

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/twitter/channels" -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"主页","kind":"grid"}]}""")
                "/api/v1/modes/twitter/feed" -> {
                    val page = if (url.queryParameter("channel") == "home") FeedPage(items = (0..5).map { tweet("t$it") })
                    else authorPages(url.queryParameter("cursor").orEmpty())
                    PhoneTestCore.json(CoreJson.encodeToString(page))
                }
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString(PlayRequest.serializer(), body).id
                    PhoneTestCore.json(CoreJson.encodeToString(PlaySession("s-$id", twitter, id, title = "推文 $id", author = "漫游者", streamUrl = core.server.url("/$id.mp4").toString())))
                }
                else -> if (url.encodedPath.endsWith(".mp4")) PhoneTestCore.json("", 404) else null
            }
        }
    }

    @After fun tearDown() {
        compose.runMain { vms.forEach { it.playback.close() } }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    /** The first video of 主页, playing in the swipe player. */
    private fun play(): AppViewModel {
        val vm = core.readyVm(twitter).also { vms += it }
        compose.runMain {
            vm.updateSettings { it.copy(danmakuEnabled = false) }
            compose.activity.requestedOrientation = original
        }
        compose.setContent {
            val config = Configuration(LocalConfiguration.current).also { c -> orientation?.let { c.orientation = it } }
            CompositionLocalProvider(LocalIsTv provides false, LocalConfiguration provides config) { AppRoot(vm) }
        }
        core.await { vm.feeds["twitter/home"]?.load is Load.Ready }
        val cards = vm.feeds["twitter/home"]!!.load.valueOrNull!!.items
        compose.runMain { vm.openCard(cards[0], cards, "twitter/home") }
        core.await { vm.remote is RemoteState.ShortFeed && vm.playback.session?.id == "t0" }
        compose.runMain { vm.playback.onFirstFrameRendered() }
        compose.idleMain()
        return vm
    }

    private fun requested() = compose.runMain { compose.activity.requestedOrientation }

    private fun shows(vm: AppViewModel, id: String, width: Int, height: Int) {
        core.await { vm.playback.session?.id == id }
        compose.runMain { vm.playback.onVideoSize(VideoSize(width, height)) }
        compose.idleMain()
    }

    @Test fun landscapeHoldsFromSwipeToSwipeUntilShuPing() {
        val vm = play()
        shows(vm, "t0", 1080, 1920)
        assertEquals("an upright video leaves the phone as it was", original, requested())
        compose.onNodeWithText("横屏").performClick()
        compose.runMain { orientation = Configuration.ORIENTATION_LANDSCAPE }
        for ((id, width) in listOf("t1" to 1920, "t2" to 608, "t3" to 608)) {
            compose.runMain { vm.stepShortFeed(1) }
            shows(vm, id, width, 1080)
            assertEquals("$id stays in landscape", ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE, requested())
        }
        compose.onNodeWithText("竖屏").performClick()
        assertEquals(ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT, requested())
        compose.runMain { orientation = Configuration.ORIENTATION_PORTRAIT }
        compose.runMain { vm.stepShortFeed(1) }
        shows(vm, "t4", 608, 1080)
        assertEquals("the next upright video is upright again", original, requested())
    }

    @Test fun aWideVideoThatTurnedThePhoneKeepsItTurnedForTheNextUprightOne() {
        val vm = play()
        shows(vm, "t0", 1920, 1080)
        assertEquals(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE, requested())
        compose.runMain { orientation = Configuration.ORIENTATION_LANDSCAPE }
        compose.runMain { vm.stepShortFeed(1) }
        shows(vm, "t1", 1080, 1920)
        assertEquals(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE, requested())
    }

    private val audio get() = compose.activity.getSystemService(Context.AUDIO_SERVICE) as AudioManager

    /** Drags up a third of the stage at [xFraction] across and lifts. */
    private fun swipeUpAt(xFraction: Float) {
        compose.onRoot().performTouchInput {
            down(Offset(width * xFraction, height * 0.75f))
            moveBy(Offset(0f, -height / 12f))
            moveBy(Offset(0f, -height / 4f))
            up()
        }
        compose.idleMain()
    }

    @Test
    @Config(qualifiers = "w844dp-h390dp-land-xhdpi")
    fun eachStripOfALandscapePictureSwipesAsPicked() {
        val vm = play()
        compose.runMain { audio.setStreamVolume(AudioManager.STREAM_MUSIC, 5, 0) }
        fun volume() = audio.getStreamVolume(AudioManager.STREAM_MUSIC)
        fun pick(strip: StageStrip, swipe: LandscapeSwipe) =
            compose.runMain { landscapeSwipePicker(vm.phoneOverlay, strip).onSelect(swipe.name) }

        swipeUpAt(0.9f)
        assertTrue("the right sets volume until told otherwise", volume() > 5)

        val loud = volume()
        pick(StageStrip.RIGHT, LandscapeSwipe.NONE)
        swipeUpAt(0.9f)
        assertEquals("无效果 leaves the volume", loud, volume())
        assertEquals("and the video", "t0", vm.playbackQueue?.current?.id)

        pick(StageStrip.MIDDLE, LandscapeSwipe.VOLUME)
        compose.runMain { audio.setStreamVolume(AudioManager.STREAM_MUSIC, 5, 0) }
        swipeUpAt(0.5f)
        assertTrue("the middle sets volume now", volume() > 5)
        assertEquals("t0", vm.playbackQueue?.current?.id)

        pick(StageStrip.LEFT, LandscapeSwipe.STEP)
        swipeUpAt(0.1f)
        core.await { vm.playbackQueue?.current?.id == "t1" }

        val kept = PhoneOverlayPrefs(compose.activity.application.getSharedPreferences("browsing", Context.MODE_PRIVATE)).landscapeSwipes
        assertEquals(listOf(LandscapeSwipe.STEP, LandscapeSwipe.VOLUME, LandscapeSwipe.NONE), StageStrip.entries.map(kept::of))
    }

    @Test fun theLongPlayerSwipesTheSameWay() {
        fun pan(x: Float, swipes: LandscapeSwipes = LandscapeSwipes()) = classifyStagePan(0f, 50f, x, live = false, swipes)
        assertEquals(listOf(StagePan.BRIGHTNESS, StagePan.VERTICAL, StagePan.VOLUME), listOf(0.1f, 0.5f, 0.9f).map { pan(it) })
        val picked = LandscapeSwipes(mapOf(StageStrip.LEFT to LandscapeSwipe.VOLUME, StageStrip.MIDDLE to LandscapeSwipe.BRIGHTNESS, StageStrip.RIGHT to LandscapeSwipe.NONE))
        assertEquals(listOf(StagePan.VOLUME, StagePan.BRIGHTNESS, StagePan.NONE), listOf(0.1f, 0.5f, 0.9f).map { pan(it, picked) })
    }

    private fun authorRequests() = core.requests.map { it.first.requestUrl!! }.filter { it.queryParameter("channel") == "author:roamer:42" }

    @Test fun theAvatarOpensTheAuthorsVideosAndATapPlaysOnThroughThem() {
        authorPages = { cursor ->
            when (cursor) {
                "" -> FeedPage(items = (0..3).map { tweet("a$it") }, nextCursor = "2", hasMore = true)
                "2" -> FeedPage(nextCursor = "3", hasMore = true)
                "3" -> FeedPage(items = (4..9).map { tweet("a$it") })
                else -> error(cursor)
            }
        }
        val vm = play()
        compose.onNodeWithContentDescription("作者主页").performClick()
        core.await { vm.remote == RemoteState.CreatorSheet && vm.feeds["twitter/author:roamer:42"]?.load is Load.Ready }
        compose.onNodeWithTag(VIDEO_WATERFALL_TAG).assertIsDisplayed()
        compose.onNodeWithText("全部视频").assertExists()
        compose.saveUiCapture("1402-android-author")
        assertTrue(authorRequests().all { it.queryParameter("filter") == "tab=video" })

        compose.onNode(hasTestTag(VIDEO_WATERFALL_TAG) and hasScrollAction()).performScrollToNode(hasText("推文 a3"))
        core.await { vm.feeds["twitter/author:roamer:42"]?.load?.valueOrNull?.items?.size == 10 }
        compose.onNodeWithText("推文 a3").performClick()
        core.await { vm.remote is RemoteState.ShortFeed && vm.playback.session?.id == "a3" }
        compose.runMain { vm.stepShortFeed(1) }
        core.await { vm.playback.session?.id == "a4" }
    }

    @Test fun theAuthorsOtherPostsAreOneTabAway() {
        val tabs = listOf(FilterGroup("tab", "内容", listOf(FilterOption("video", "视频"), FilterOption("post", "全部帖子"))))
        authorPages = { FeedPage(items = listOf(tweet("a1"), tweet("a2", video = false)).take(if (authorRequests().last().queryParameter("filter") == "tab=post") 2 else 1), filters = tabs) }
        val vm = play()
        compose.runMain { vm.openCurrentPlayerCreator() }
        core.await { compose.onAllNodesWithText("全部帖子").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("推文 a2").assertDoesNotExist()
        compose.onNodeWithText("全部帖子").performClick()
        core.await { compose.onAllNodesWithText("推文 a2").fetchSemanticsNodes().isNotEmpty() }
    }

    @Test fun anAuthorWithoutVideosIsNotReadToTheEnd() {
        authorPages = { cursor -> FeedPage(nextCursor = "${(cursor.toIntOrNull() ?: 1) + 1}", hasMore = true) }
        val vm = play()
        compose.runMain { vm.openCurrentPlayerCreator() }
        core.await { authorRequests().size == 1 + VIDEOLESS_PAGES_MAX }
        repeat(5) { compose.idleMain() }
        assertEquals(1 + VIDEOLESS_PAGES_MAX, authorRequests().size)
        compose.onNodeWithText("加载更多作品").performClick()
        core.await { authorRequests().size == 2 + VIDEOLESS_PAGES_MAX }
    }
}
