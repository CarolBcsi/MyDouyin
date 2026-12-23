package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeDown
import dev.margbug.mydouyin.tv.R
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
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
 * #1399: on touch screens the author's page opens at the video playing, marked, with newer works above and
 * older below, neither moving what is on screen; the TV's page still opens at the newest.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "zh-rCN-w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class CreatorPlayingWork1399Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private var vm: AppViewModel? = null
    @Volatile private var newer = CountDownLatch(0)
    @Volatile private var deleted = false

    private fun work(i: Int) = MediaCard(Mode.DOUYIN, "p$i", "作品$i", author = "作者", authorId = "sec", aspect = Aspect.VERTICAL, isVertical = true)

    private fun works(range: IntRange, next: String = "", prev: String = "", hero: Boolean = false) = FeedPage(
        hero = if (hero) MediaCard(Mode.DOUYIN, "user:sec", "作者", authorId = "sec") else null,
        items = range.map(::work), nextCursor = next, hasMore = next.isNotEmpty(), prevCursor = prev,
    )

    /** The author's works are numbered from the newest; p500 is the one playing. */
    private fun author(cursor: String, at: Boolean): FeedPage = when {
        cursor == "newer" -> {
            newer.await(10, TimeUnit.SECONDS)
            works(488..499, prev = "newer2")
        }
        cursor == "newer2" -> works(476..487)
        cursor == "older" -> works(518..535)
        at && !deleted -> works(500..517, next = "older", prev = "newer", hero = true)
        else -> works(0..17, next = "p18", hero = true)
    }

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}""")
                "/api/v1/modes/douyin/feed" -> {
                    val page = if (url.queryParameter("channel") == "author:sec") {
                        author(url.queryParameter("cursor").orEmpty(), "at" in url.queryParameter("filter").orEmpty())
                    } else {
                        FeedPage(items = listOf(work(500)))
                    }
                    PhoneTestCore.json(CoreJson.encodeToString(page))
                }
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString(PlayRequest.serializer(), body).id
                    PhoneTestCore.json(CoreJson.encodeToString(PlaySession("s-$id", Mode.DOUYIN, id, author = "作者", authorId = "sec", streamUrl = core.server.url("/$id.mp4").toString(), isVertical = true)))
                }
                else -> if (url.encodedPath.endsWith(".mp4")) PhoneTestCore.json("", code = 404) else null
            }
        }
    }

    @After fun tearDown() {
        newer.countDown()
        compose.runMain { vm?.playback?.close() }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    private fun openAuthor(tv: Boolean = false): AppViewModel {
        val vm = core.readyVm(Mode.DOUYIN).also { this.vm = it }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides tv) { AppRoot(vm) } }
        core.await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        if (tv) compose.runMain { vm.openCard(work(500), listOf(work(500)), "douyin/recommend") }
        core.await { vm.playback.session?.id == "p500" }
        compose.runMain { vm.openCurrentPlayerCreator() }
        core.await { items().isNotEmpty() }
        compose.idleMain()
        return vm
    }

    private fun items() = vm!!.feeds["douyin/author:sec"]?.load?.valueOrNull?.items.orEmpty()

    private fun authorRequests() = core.requests.map { it.first.requestUrl!! }.filter { it.queryParameter("channel") == "author:sec" }

    /** Where on screen a work is, in dp from the top; null off it. */
    private fun y(i: Int): Float? = compose.onAllNodesWithText("作品$i").fetchSemanticsNodes().firstOrNull()
        ?.boundsInRoot?.takeIf { it.height > 0 }?.let { it.center.y / compose.activity.resources.displayMetrics.density }

    private fun text(id: Int) = compose.activity.getString(id)
    private fun grid() = compose.onNode(hasScrollToIndexAction() and SemanticsMatcher("scrolls down") { it.config.getOrNull(SemanticsProperties.VerticalScrollAxisRange) != null })

    @Test fun opensAtTheVideoMarkedWithNewerWorksAboveAndOlderBelow() {
        openAuthor()
        core.await { items().size == 30 }
        compose.idleMain()
        assertEquals("at=p500", authorRequests().first().queryParameter("filter"))
        assertEquals("the video is mid-screen", 422f, y(500)!!, 90f)
        assertNotNull(y(497))
        assertNotNull(y(503))
        compose.onNodeWithText(text(R.string.dy_playing_work)).assertExists()
        assertTrue("the next batch waits for a scroll", authorRequests().none { it.queryParameter("cursor") == "newer2" })
        compose.saveUiCapture("1399-android-author")

        grid().performScrollToIndex(2 + 28)
        core.await { items().last().id == "p535" }

        compose.onNodeWithText(text(R.string.dy_newest_works)).performClick()
        core.await { items().firstOrNull()?.id == "p0" }
        compose.idleMain()
        assertNotNull(y(0))
        assertTrue(compose.onAllNodesWithText(text(R.string.dy_newest_works)).fetchSemanticsNodes().isEmpty())
    }

    @Test fun newerWorksDoNotMoveWhatTheReaderScrolledTo() {
        newer = CountDownLatch(1)
        openAuthor()
        grid().performTouchInput { swipeDown(startY = centerY, endY = centerY + 40f, durationMillis = 400) }
        compose.idleMain()
        val before = y(503)!!
        newer.countDown()
        core.await { items().size >= 30 }
        compose.idleMain()
        assertEquals(before, y(503)!!, 1f)

        // And again for a batch the reader's own scroll up asks for.
        grid().performTouchInput { swipeDown(startY = centerY, endY = centerY + 600f, durationMillis = 1_000) }
        core.await { items().first().id == "p476" }
        compose.idleMain()
        assertNotNull("still among the works scrolled to", (488..499).firstNotNullOfOrNull(::y))
    }

    @Test fun newerWorksArrivingWhileOlderOnesLoadLoseNeither() {
        newer = CountDownLatch(1)
        val vm = openAuthor()
        compose.runMain { vm.loadMore(Mode.DOUYIN, "author:sec") }
        newer.countDown()
        core.await { items().map { it.id } == (488..535).map { "p$it" } }
        assertTrue(vm.feeds["douyin/author:sec"]?.loadingMore == false)
    }

    @Test fun aDeletedVideoShowsTheNewest() {
        deleted = true
        openAuthor()
        assertNotNull(y(0))
        assertTrue(compose.onAllNodesWithText(text(R.string.dy_playing_work)).fetchSemanticsNodes().isEmpty())
        assertTrue(compose.onAllNodesWithText(text(R.string.dy_newest_works)).fetchSemanticsNodes().isEmpty())
    }

    @Config(sdk = [35], qualifiers = "zh-rCN-w1280dp-h800dp-land-mdpi")
    @Test fun tabletsOpenAtTheVideoToo() {
        openAuthor()
        core.await { items().first().id == "p488" }
        compose.idleMain()
        assertEquals(400f, y(500)!!, 200f)
        compose.onNodeWithText(text(R.string.dy_newest_works)).assertExists()
        compose.saveUiCapture("1399-android-author-tablet")
    }

    @Config(sdk = [35], qualifiers = "zh-rCN-w960dp-h540dp-land-mdpi")
    @Test fun theTvPageStillOpensAtTheNewest() {
        openAuthor(tv = true)
        assertTrue(authorRequests().none { "at" in it.queryParameter("filter").orEmpty() })
        assertEquals("p0", items().first().id)
        assertTrue(compose.onAllNodesWithText(text(R.string.dy_newest_works)).fetchSemanticsNodes().isEmpty())
    }
}
