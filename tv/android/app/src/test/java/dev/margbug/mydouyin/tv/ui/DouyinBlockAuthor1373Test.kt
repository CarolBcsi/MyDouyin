package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performImeAction
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTouchInput
import dev.margbug.mydouyin.tv.R
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.BlockedAuthor
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.DouyinFilter
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.ui.phone.PhoneAccountsProxyPage
import java.util.concurrent.atomic.AtomicReference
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
 * #1373: 不感兴趣 hides one video; 屏蔽作者 takes all of its author's out of 推荐 and App 推荐, what was
 * loaded included, and 设置 takes it back.
 */
@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "zh-rCN-w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class DouyinBlockAuthor1373Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val vms = mutableListOf<AppViewModel>()
    private val saved = AtomicReference(TvSettings())

    private fun card(id: String, author: String) = MediaCard(
        Mode.DOUYIN, id, "视频$id", author = author, authorId = "sec-$author", aspect = Aspect.VERTICAL, isVertical = true, durationSec = 15,
    )

    private var cards = listOf(card("a1", "官方号"), card("a2", "官方号"), card("b1", "别人"), card("a3", "官方号"), card("c1", "路人"))

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json(
                    """{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"},{"id":"app","title":"App 推荐","kind":"short_feed"}]}""",
                )
                "/api/v1/modes/douyin/feed" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = cards)))
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString(PlayRequest.serializer(), body).id
                    val c = cards.first { it.id == id }
                    val s = PlaySession(
                        "s-$id", Mode.DOUYIN, id, title = c.title, author = c.author, authorId = c.authorId,
                        streamUrl = core.server.url("/$id.mp4").toString(), isVertical = true, durationSec = 15,
                    )
                    PhoneTestCore.json(CoreJson.encodeToString(s))
                }
                "/api/v1/settings" -> {
                    if (req.method == "PUT") saved.set(CoreJson.decodeFromString(TvSettings.serializer(), body))
                    PhoneTestCore.json(CoreJson.encodeToString(saved.get()))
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

    private fun open(grid: Boolean): AppViewModel {
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        if (grid) compose.runMain { vm.toggleDouyinRecommendGrid() }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        return vm
    }

    private fun text(id: Int) = compose.activity.getString(id)

    private fun shown(vm: AppViewModel, channel: String) =
        vm.shownCards("douyin/$channel", vm.feeds["douyin/$channel"]!!.load.valueOrNull!!.items).map { it.id }

    @Test fun blockingFromTheMoreSheetPlaysOnFromTheNextAuthor() {
        val vm = open(grid = false)
        core.await { vm.playback.session?.id == "a1" }
        compose.runMain { vm.feeds["douyin/app"] = FeedState(Load.Ready(FeedPage(items = cards))) }

        compose.onNodeWithContentDescription("分享和更多").performClick()
        compose.onNodeWithText("不感兴趣").assertExists()
        compose.saveUiCapture("1373-android-more")
        compose.onNodeWithText(text(R.string.dy_block_author)).performClick()

        core.await { vm.playback.session?.id == "b1" }
        assertEquals(listOf(BlockedAuthor("sec-官方号", name = "官方号")), saved.get().douyinFilter.blockedAuthors)
        assertEquals(listOf("b1", "c1"), vm.playbackQueue?.cards?.map { it.id })
        assertEquals(listOf("b1", "c1"), shown(vm, "recommend"))
        assertEquals(listOf("b1", "c1"), shown(vm, "app"))
    }

    @Test fun blockingFromACardLeavesTheGridAtOnceAndNotInterestedOnlyTheOneVideo() {
        val vm = open(grid = true)
        compose.onNodeWithText("视频a1").performTouchInput { longClick() }
        compose.saveUiCapture("1373-android-card-menu")
        compose.onNodeWithText("不感兴趣").performClick()
        core.await { shown(vm, "recommend") == listOf("a2", "b1", "a3", "c1") }

        compose.onNodeWithText("视频a2").performTouchInput { longClick() }
        compose.onNodeWithText(text(R.string.dy_block_author) + " · 官方号").performClick()
        core.await { saved.get().douyinFilter.blockedAuthors.size == 1 }
        compose.onNodeWithText("视频a3").assertDoesNotExist()
        compose.onNodeWithText("视频b1").assertExists()
        compose.saveUiCapture("1373-android-blocked")
    }

    @Test fun settingsListTheBlockedAuthorsAndTakeThemBack() {
        saved.set(TvSettings(douyinFilter = DouyinFilter(listOf(BlockedAuthor("sec-官方号", name = "官方号")))))
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        core.await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        core.setState(vm, "settings", saved.get())
        compose.runMain { vm.setTouchRouting(true) } // as [AppRoot] does, not composed here
        assertEquals(listOf("b1", "c1"), shown(vm, "recommend"))
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { PhoneAccountsProxyPage(vm, {}, {}) } }
        val list = compose.onNode(hasScrollToNodeAction() and SemanticsMatcher.keyIsDefined(SemanticsProperties.VerticalScrollAxisRange))
        list.performScrollToNode(hasText(text(R.string.dy_blocked_authors)))
        compose.onNodeWithText(text(R.string.dy_blocked_authors)).performScrollTo().performClick()
        compose.onNodeWithText("官方号").performScrollTo()
        compose.saveUiCapture("1373-android-settings")
        compose.onNodeWithText("官方号").performClick()
        core.await { saved.get().douyinFilter.blockedAuthors.isEmpty() }
        core.await { shown(vm, "recommend") == cards.map { it.id } }
    }

    /** 推荐 of an ad, a shopping video, a plain one and two ads more. */
    private fun withAds() {
        cards = listOf("ad1" to "ad", "cart" to "commerce", "plain" to "", "ad2" to "ad").map { (id, mark) ->
            card(id, "官方号").copy(extra = buildJsonObject { if (mark.isNotEmpty()) put(mark, true) })
        }
    }

    private fun toggle(id: Int) {
        val list = compose.onNode(hasScrollToNodeAction() and SemanticsMatcher.keyIsDefined(SemanticsProperties.VerticalScrollAxisRange))
        list.performScrollToNode(hasText(text(id)))
        compose.onNodeWithText(text(id)).performScrollTo().performClick()
    }

    @Test fun skippingAdsFiltersWhatIsLoadedAndBlockingAnAuthorKeepsIt() {
        withAds()
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        core.await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        compose.runMain {
            vm.feeds["douyin/app"] = FeedState(Load.Ready(FeedPage(items = cards)))
            vm.feeds["douyin/picks"] = FeedState(Load.Ready(FeedPage(items = cards)))
        }
        assertEquals("off at first", cards.map { it.id }, shown(vm, "recommend"))
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { PhoneAccountsProxyPage(vm, {}, {}) } }
        compose.onNodeWithText(text(R.string.dy_skip_commerce)).assertDoesNotExist()
        compose.runMain { vm.setTouchRouting(true) }

        toggle(R.string.dy_skip_ads)
        core.await { saved.get().skipAds }
        for (channel in listOf("recommend", "app")) assertEquals(listOf("cart", "plain"), shown(vm, channel))
        assertEquals(cards.map { it.id }, shown(vm, "picks"))
        toggle(R.string.dy_skip_commerce)
        core.await { saved.get().douyinFilter.skipCommerce }
        assertEquals(listOf("plain"), shown(vm, "recommend"))
        toggle(R.string.dy_ads_in_picks)
        core.await { saved.get().douyinFilter.adsInPicks }
        assertEquals(listOf("plain"), shown(vm, "picks"))
        compose.saveUiCapture("ads-android-settings")

        compose.runMain { vm.blockDouyinAuthor(card("x", "别人")) }
        core.await { saved.get().douyinFilter.blockedAuthors.size == 1 }
        assertTrue(saved.get().douyinFilter.run { skipCommerce && adsInPicks })

        toggle(R.string.dy_skip_ads)
        core.await { !saved.get().skipAds }
        assertEquals("back at once", cards.map { it.id }, shown(vm, "recommend"))
    }

    /** #1479: words typed in 设置 leave 推荐, App 推荐 and 精选 at once, by caption and by author, and come back when removed. */
    @Test fun keywordsFilterWhatIsLoadedUntilTheyAreRemoved() {
        cards = listOf(card("k1", "路人").copy(title = "聊聊 Bitcoin 行情"), card("k2", "某某带货王"), card("k3", "路人").copy(title = "猫咪 #探店"), card("k4", "路人"))
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        core.await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        compose.runMain {
            for (channel in listOf("app", "picks", "follow")) vm.feeds["douyin/$channel"] = FeedState(Load.Ready(FeedPage(items = cards)))
            vm.setTouchRouting(true)
        }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { PhoneAccountsProxyPage(vm, {}, {}) } }
        toggle(R.string.dy_keywords)
        fun type(words: String) {
            compose.onNode(hasSetTextAction()).performScrollTo().performTextInput(words)
            compose.onNodeWithText("添加").performScrollTo().performClick()
        }
        type("bitcoin")
        core.await { saved.get().douyinFilter.keywords == listOf("bitcoin") }
        type("带货王")
        type("#探店")
        core.await { saved.get().douyinFilter.keywords.size == 3 }
        compose.saveUiCapture("1479-android-settings")
        for (channel in listOf("recommend", "app", "picks")) assertEquals(listOf("k4"), shown(vm, channel))
        assertEquals("关注 is what the viewer chose", cards.map { it.id }, shown(vm, "follow"))

        compose.onNodeWithContentDescription("移除屏蔽词 带货王").performScrollTo().performClick()
        core.await { saved.get().douyinFilter.keywords.size == 2 }
        assertEquals(listOf("k2", "k4"), shown(vm, "recommend"))
    }

    @Config(sdk = [35], qualifiers = "zh-rCN-w960dp-h540dp-land-mdpi")
    @Test fun theTvAddsAndRemovesAKeyword() {
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        compose.runMain { vm.openSettingsCategory(SettingsCategory.PLATFORM_ACCOUNTS) }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { SettingsPane(vm) } }
        compose.idleMain()
        val rows = compose.onAllNodes(hasScrollToNodeAction())[1]
        rows.performScrollToNode(hasText(text(R.string.dy_keywords)))
        compose.onNodeWithText(text(R.string.dy_keywords)).performClick()
        compose.onNodeWithContentDescription(text(R.string.dy_keywords)).performTextInput("广告")
        compose.saveUiCapture("1479-tv-typing")
        compose.onNodeWithContentDescription(text(R.string.dy_keywords)).performImeAction()
        core.await { saved.get().douyinFilter.keywords == listOf("广告") }
        val row = compose.activity.getString(R.string.dy_keyword, "广告")
        rows.performScrollToNode(hasText(row))
        compose.onNodeWithText(row).performClick()
        core.await { saved.get().douyinFilter.keywords.isEmpty() }
    }

    /** A backup restored on a TV can turn it on: its settings show and turn it off, and 推荐 is read again. */
    @Config(sdk = [35], qualifiers = "zh-rCN-w960dp-h540dp-land-mdpi")
    @Test fun theTvShowsAndTurnsOffWhatABackupTurnedOn() {
        withAds()
        saved.set(TvSettings(skipAds = true))
        val vm = core.readyVm(Mode.DOUYIN).also { vms += it }
        core.await { vm.feeds["douyin/recommend"]?.load is Load.Ready }
        core.setState(vm, "settings", saved.get())
        fun reads() = core.paths().count { it == "/api/v1/modes/douyin/feed" }
        val before = reads()
        compose.runMain { vm.openSettingsCategory(SettingsCategory.PLATFORM_ACCOUNTS) }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { SettingsPane(vm) } }
        compose.idleMain()
        val rows = compose.onAllNodes(hasScrollToNodeAction())[1]
        rows.performScrollToNode(hasText(text(R.string.dy_ads_in_picks)))
        rows.performScrollToNode(hasText(text(R.string.dy_skip_ads)))
        compose.saveUiCapture("ads-android-tv")
        compose.onNodeWithText(text(R.string.dy_skip_ads)).performClick()
        core.await { !saved.get().skipAds && reads() > before }
    }
}
