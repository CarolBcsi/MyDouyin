package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeDown
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.ErrorAction
import dev.margbug.mydouyin.tv.core.ErrorDetail
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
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
 * #1459: a 抖音 author's page loads every work Douyin gives, says how far it is, and never stops at the
 * first 18 without a word: a failed page offers 点击重试, and a list Douyin ends early says so.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "zh-rCN-w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class CreatorWorksPaging1459Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private var vm: AppViewModel? = null

    /** The works the author has, numbered from the newest, and how many of them Douyin's list gives. */
    @Volatile private var total = 50
    @Volatile private var listed = 50
    @Volatile private var failing = false
    @Volatile private var itemsError: ErrorDetail? = null
    @Volatile private var hold = CountDownLatch(0)

    private fun work(i: Int) = MediaCard(Mode.DOUYIN, "p$i", "作品$i", author = "作者", authorId = "sec", aspect = Aspect.VERTICAL, isVertical = true)

    private fun hero() = MediaCard(Mode.DOUYIN, "user:sec", "作者", authorId = "sec", extra = buildJsonObject {
        put("works", total)
        put("canFollow", true)
        put("followed", false)
    })

    private fun older(from: Int): FeedPage {
        val to = minOf(from + 18, listed)
        return FeedPage(items = (from until to).map(::work), nextCursor = if (to < listed) "older-$to" else "", hasMore = to < listed)
    }

    private fun newer(end: Int): FeedPage {
        val from = maxOf(end - 12, 0)
        return FeedPage(items = (from until end).map(::work), prevCursor = if (from > 0) "newer-$from" else "")
    }

    private fun author(cursor: String, at: Int?): FeedPage = when {
        itemsError != null -> FeedPage(hero = hero(), itemsError = itemsError)
        cursor.startsWith("older-") -> {
            hold.await(10, TimeUnit.SECONDS)
            older(cursor.removePrefix("older-").toInt())
        }
        cursor.startsWith("newer-") -> newer(cursor.removePrefix("newer-").toInt())
        at != null -> older(at).copy(hero = hero(), prevCursor = "newer-$at")
        else -> older(0).copy(hero = hero())
    }

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}""")
                "/api/v1/modes/douyin/feed" -> {
                    val cursor = url.queryParameter("cursor").orEmpty()
                    when {
                        url.queryParameter("channel") != "author:sec" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = listOf(work(40)))))
                        failing && cursor.isNotEmpty() -> PhoneTestCore.json("""{"error":{"code":"upstream","message":"抖音要求验证","action":"retry"}}""", code = 502)
                        else -> PhoneTestCore.json(CoreJson.encodeToString(author(cursor, url.queryParameter("filter")?.substringAfter("at=p", "")?.toIntOrNull())))
                    }
                }
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString(PlayRequest.serializer(), body).id
                    PhoneTestCore.json(CoreJson.encodeToString(PlaySession("s-$id", Mode.DOUYIN, id, author = "作者", authorId = "sec", streamUrl = core.server.url("/$id.mp4").toString(), isVertical = true)))
                }
                "/api/v1/auth/douyin/import" -> PhoneTestCore.json("""{"signedIn":true,"account":"我"}""")
                "/api/v1/play/interact" -> PhoneTestCore.json("""{"canFollow":true,"followed":true}""")
                else -> if (url.encodedPath.endsWith(".mp4")) PhoneTestCore.json("", code = 404) else null
            }
        }
    }

    @After fun tearDown() {
        hold.countDown()
        compose.runMain { vm?.playback?.close() }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    /** The author's page from the newest work, or with [playing] from the video on screen (#1399). */
    private fun openAuthor(playing: Boolean = false, empty: Boolean = false): AppViewModel {
        val vm = core.readyVm(Mode.DOUYIN).also { this.vm = it }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.playback.session?.id == "p40" }
        compose.runMain { if (playing) vm.openCurrentPlayerCreator() else vm.openCreator(work(0)) }
        core.await { if (empty) state()?.load?.valueOrNull != null else ids().isNotEmpty() }
        compose.idleMain()
        return vm
    }

    private fun state() = vm!!.feeds["douyin/author:sec"]
    private fun ids() = state()?.load?.valueOrNull?.items.orEmpty().map { it.id }
    private fun works(range: IntRange) = range.map { "p$it" }

    private fun grid() = compose.onNode(
        hasScrollToIndexAction() and SemanticsMatcher("scrolls down") { it.config.getOrNull(SemanticsProperties.VerticalScrollAxisRange) != null },
    )

    private fun scrollToEnd() {
        grid().performScrollToIndex(2 + ids().size)
        compose.idleMain()
    }

    private fun assertFooter(text: String) {
        grid().performScrollToNode(hasText(text, substring = true))
        compose.onNodeWithText(text, substring = true).assertExists()
    }

    @Test fun scrollingLoadsEveryPageToTheLastWork() {
        openAuthor()
        compose.onNodeWithText("作品").assertExists()
        compose.onNodeWithText(" 50").assertExists()
        scrollToEnd()
        core.await { ids().size == 36 }
        scrollToEnd()
        core.await { ids() == works(0..49) }
        assertFooter("没有更多作品了")
    }

    @Test fun aFailedPageSaysWhyAndLoadsAgainOnATap() {
        failing = true
        openAuthor()
        scrollToEnd()
        core.await { state()?.loadingMore == false && core.requests.any { it.first.requestUrl!!.queryParameter("cursor") == "older-18" } }
        compose.idleMain()
        assertFooter("抖音要求验证")
        compose.saveUiCapture("1459-failed")
        assertEquals("what is shown stays", works(0..17), ids())
        val asked = core.requests.size
        repeat(5) { compose.idleMain() }
        assertEquals("a failure is not asked again by itself", asked, core.requests.size)

        failing = false
        compose.onNodeWithText("点击重试").performClick()
        core.await { ids().size >= 36 }
    }

    /** The profile came and the works did not: that is no author without works, as a visitor was told. */
    @Test fun worksThatDidNotComeSayWhyAndLoadOnATap() {
        itemsError = ErrorDetail("upstream", "抖音网页还没准备好，请稍后重试", ErrorAction.RETRY)
        openAuthor(empty = true)
        compose.onNodeWithText("加载失败").assertExists()
        compose.onNodeWithText("抖音网页还没准备好", substring = true).assertExists()
        compose.onNodeWithText("暂无公开作品").assertDoesNotExist()
        compose.onNodeWithText("该用户暂无可播放的视频作品").assertDoesNotExist()
        compose.saveUiCapture("guest-works-error")

        itemsError = null
        compose.onNodeWithText("重试").performClick()
        core.await { ids().size >= 18 }
    }

    /** 抖音 keeps an author's recent works from a visitor: the page offers the login, and lists them after it. */
    @Test fun worksKeptForALoginOfferItAndLoadAfterIt() {
        itemsError = ErrorDetail("need_login", "登录后可以看全部", ErrorAction.LOGIN)
        val vm = openAuthor(empty = true)
        compose.onNodeWithText("登录后可看").assertExists()
        compose.onNodeWithText("网页登录").assertExists()
        compose.onNodeWithText("暂无公开作品").assertDoesNotExist()
        compose.saveUiCapture("guest-works-login")

        itemsError = null
        compose.runMain { vm.startLogin(Mode.DOUYIN, preferWeb = true) }
        compose.runMain { vm.finishWebLogin("sessionid=s") }
        core.await { ids().size >= 18 }
    }

    @Test fun followingTheAuthorWhileAPageLoadsKeepsThePage() {
        hold = CountDownLatch(1)
        val vm = openAuthor()
        compose.runMain { vm.loadMore(Mode.DOUYIN, "author:sec") }
        compose.runMain { vm.toggleCreatorFollow() }
        core.await { vm.creator?.followedOverride == true }
        hold.countDown()
        core.await { ids().size >= 36 }
        assertFalse(state()!!.loadingMore)
    }

    @Test fun aListDouyinEndsEarlySaysHowManyAreMissing() {
        total = 128
        listed = 18
        openAuthor()
        assertFooter("已加载 18 个，作者共 128 个作品")
        compose.saveUiCapture("1459-ended-early")
        listed = 36
        compose.onNodeWithText("重新加载").performClick()
        core.await { state()?.load?.valueOrNull?.hasMore == true }
    }

    @Test fun aPageOpenedAtTheVideoPlayingLoadsBothWaysToTheEnds() {
        total = 70
        listed = 70
        openAuthor(playing = true)
        core.await { ids().first() == "p28" }
        scrollToEnd()
        core.await { ids().last() == "p69" }
        assertTrue("the end of the older works is not the whole list yet", state()?.load?.valueOrNull?.prevCursor == "newer-28")
        repeat(3) {
            if (ids().first() == "p0") return@repeat
            val first = ids().first()
            grid().performScrollToIndex(2)
            grid().performTouchInput { swipeDown(startY = centerY, endY = centerY + 200f, durationMillis = 400) }
            core.await { ids().first() != first }
            compose.idleMain()
        }
        assertEquals(works(0..69), ids())
    }
}
