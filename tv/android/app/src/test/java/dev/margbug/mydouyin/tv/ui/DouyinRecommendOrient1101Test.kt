package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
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
import org.robolectric.shadows.ShadowLooper

/**
 * #1101: 推荐画幅 keeps Douyin 推荐 to portrait (or landscape) videos, swipe feed and grid alike, pages past a
 * page it leaves empty and stops after DOUYIN_FILTERED_RUN_CAP cards in a row. 不限 by default, kept across launches.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class DouyinRecommendOrient1101Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val vms = mutableListOf<AppViewModel>()

    private fun video(id: String, w: Int, h: Int) = MediaCard(
        Mode.DOUYIN, id, "抖音$id", author = "作者", aspect = if (w > h) Aspect.LANDSCAPE else Aspect.VERTICAL, isVertical = h >= w, durationSec = 15,
        extra = buildJsonObject {
            if (w > 0) put("videoWidth", w)
            if (h > 0) put("videoHeight", h)
        },
    )
    private fun wide(i: Int) = video("w$i", 1920, 1080)
    private fun tall(i: Int) = video("t$i", 1080, 1920)

    /** 推荐 by cursor; [endless] answers every page with landscape videos only. */
    private var endless = false
    private val recommend = mapOf(
        "" to FeedPage(items = listOf(wide(0), tall(1), wide(2), tall(3)), nextCursor = "p2", hasMore = true),
        "p2" to FeedPage(items = listOf(wide(4), wide(5)), nextCursor = "p3", hasMore = true),
        "p3" to FeedPage(items = listOf(tall(6), video("u7", 0, 0))),
    )

    private fun page(cursor: String): FeedPage = if (!endless) recommend.getValue(cursor) else {
        val n = cursor.toIntOrNull() ?: 0
        FeedPage(items = List(10) { wide(n * 10 + it) }, nextCursor = "${n + 1}", hasMore = true)
    }

    private fun cursors() = core.requests.filter {
        it.first.requestUrl!!.encodedPath == "/api/v1/modes/douyin/feed" && it.first.requestUrl!!.queryParameter("channel") == "recommend"
    }.map { it.first.requestUrl!!.queryParameter("cursor").orEmpty() }

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}""")
                "/api/v1/modes/douyin/feed" -> PhoneTestCore.json(CoreJson.encodeToString(page(url.queryParameter("cursor").orEmpty())))
                "/api/v1/play" -> {
                    val req = CoreJson.decodeFromString(PlayRequest.serializer(), body)
                    val s = PlaySession("s-${req.id}", Mode.DOUYIN, req.id, streamUrl = core.server.url("/${req.id}.mp4").toString(), isVertical = true, durationSec = 15)
                    PhoneTestCore.json(CoreJson.encodeToString(s))
                }
                else -> if (url.encodedPath.endsWith(".mp4")) PhoneTestCore.json("", code = 404) else null
            }
        }
    }

    @After fun tearDown() {
        compose.runMain { vms.forEach { it.playback.close() } }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    private fun open(orient: DouyinRecommendOrient): AppViewModel {
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        compose.runMain { vm.updateDouyinRecommendOrient(orient) }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        return vm
    }

    private fun queueIds(vm: AppViewModel) = vm.playbackQueue?.cards.orEmpty().map { it.id }

    @Test fun aVideosShapeIsItsOwnSizeAndLiveOrUnknownOrSquareAlwaysStay() {
        val p = DouyinRecommendOrient.PORTRAIT
        val l = DouyinRecommendOrient.LANDSCAPE
        assertTrue(p.rejects(wide(0)))
        assertFalse(p.rejects(tall(0)))
        assertTrue(l.rejects(tall(0)))
        assertFalse(l.rejects(wide(0)))
        for (keep in listOf(video("u", 0, 0), video("sq", 1080, 1080), wide(9).copy(isLive = true))) {
            assertFalse(p.rejects(keep) || l.rejects(keep) || DouyinRecommendOrient.ALL.rejects(keep))
        }
    }

    @Test fun portraitOnlyPlaysPortraitVideosAndPagesPastAPageOfLandscapeOnly() {
        val vm = open(DouyinRecommendOrient.PORTRAIT)
        core.await { vm.embeddedFeedKey == "douyin/recommend" && vm.playback.session?.id == "t1" }
        assertEquals(listOf("t1", "t3"), queueIds(vm))

        // The next page is landscape only: the feed fetches on by itself and the swipe lands on a portrait video.
        compose.runMain { vm.stepShortFeed(1) }
        core.await { queueIds(vm) == listOf("t1", "t3", "t6", "u7") }
        assertEquals(listOf("", "p2", "p3"), cursors())
        compose.runMain { vm.stepShortFeed(1) }
        core.await { vm.playback.session?.id == "t6" }
    }

    @Test fun theGridLeavesTheOtherShapeOutUntilSetBackToAll() {
        val vm = open(DouyinRecommendOrient.LANDSCAPE)
        compose.runMain {
            assertEquals(listOf("w0", "w2"), vm.shownCards("douyin/recommend", recommend.getValue("").items).map { it.id })
            assertEquals("App 推荐 as 推荐", listOf("w0", "w2"), vm.shownCards("douyin/app", recommend.getValue("").items).map { it.id })
            vm.updateDouyinRecommendOrient(DouyinRecommendOrient.ALL)
            assertEquals(4, vm.shownCards("douyin/recommend", recommend.getValue("").items).size)
            assertEquals("another tab is untouched", 4, vm.shownCards("douyin/picks", recommend.getValue("").items).size)
        }
    }

    @Test fun pagesLeftEmptyStopFetchingAfterTheCap() {
        endless = true
        open(DouyinRecommendOrient.PORTRAIT)
        core.await { cursors().size >= DOUYIN_FILTERED_RUN_CAP / 10 }
        repeat(30) {
            ShadowLooper.idleMainLooper()
            Thread.sleep(10)
        }
        compose.idleMain()
        assertEquals("three pages of ten landscape videos, then it waits", listOf("", "1", "2"), cursors())
    }

    @Test fun theChoiceOutlivesTheViewModel() {
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        assertEquals(DouyinRecommendOrient.ALL, vm.douyinRecommendOrient)
        compose.runMain { vm.updateDouyinRecommendOrient(DouyinRecommendOrient.PORTRAIT) }
        assertEquals(DouyinRecommendOrient.PORTRAIT, core.readyVm(Mode.DOUYIN).also { vms += it }.douyinRecommendOrient)
        compose.runMain { vm.updateDouyinRecommendOrient(DouyinRecommendOrient.ALL) }
        assertEquals(DouyinRecommendOrient.ALL, core.readyVm(Mode.DOUYIN).also { vms += it }.douyinRecommendOrient)
    }
}
