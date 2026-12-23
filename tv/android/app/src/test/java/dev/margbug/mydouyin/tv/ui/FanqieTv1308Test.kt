package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.hasAnyDescendant
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.test.requestFocus
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.FilterOption
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.SearchResponse
import dev.margbug.mydouyin.tv.core.SearchSection
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

/**
 * #1308 on Android TV Fanqie:
 * 1) Returning from book detail / reader keeps the discover feed intact without auto-refresh,
 *    and an explicit D-pad focusable 「刷新」 button reloads on demand.
 * 2) Discover exposes D-pad category and filter rows (频道/分类/状态/评分).
 * 3) Search results render book rating badges and filter by 标签 and 评分.
 */
@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class FanqieTv1308Test {

    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()

    private val core = PhoneTestCore(compose)
    private val discoverLoads = AtomicInteger(0)
    private val seenDiscoverFilters = CopyOnWriteArrayList<String>()

    private fun bookCard(id: String, title: String, score: String, category: String, vararg tags: String) = MediaCard(
        source = Mode.FANQIE,
        id = id,
        title = title,
        author = "作者$id",
        subtitle = category,
        score = score,
        badge = tags.firstOrNull() ?: category,
        aspect = Aspect.PORTRAIT,
        extra = buildJsonObject {
            put("category", category)
            if (tags.isNotEmpty()) put("tags", JsonArray(tags.map(::JsonPrimitive)))
        },
    )

    private val discoverFilters = listOf(
        FilterGroup("gender", "频道", listOf(FilterOption("", "全部"), FilterOption("1", "男频"), FilterOption("0", "女频"))),
        FilterGroup("category", "分类", listOf(FilterOption("", "推荐"), FilterOption("7", "玄幻"), FilterOption("1", "都市"))),
        FilterGroup("status", "状态", listOf(FilterOption("", "全部"), FilterOption("0", "已完结"))),
        FilterGroup("score", "评分", listOf(FilterOption("", "全部"), FilterOption("9.0", "9.0分+"))),
    )

    @Before
    fun setUp() {
        discoverLoads.set(0)
        seenDiscoverFilters.clear()
        core.start()
        core.route = { req, _ ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes" -> PhoneTestCore.json(
                    """{"modes":[{"id":"fanqie","name":"MyFanqie","label":"番茄小说","ready":true,"capabilities":["search"]}]}""",
                )
                "/api/v1/modes/fanqie/channels" -> PhoneTestCore.json(
                    """{"channels":[{"id":"discover","title":"推荐","kind":"grid"},{"id":"shelf","title":"书架","kind":"grid"}]}""",
                )
                "/api/v1/modes/fanqie/feed" -> {
                    val ch = url.queryParameter("channel").orEmpty()
                    val filter = url.queryParameter("filter").orEmpty()
                    if (ch == "discover") {
                        seenDiscoverFilters += filter
                        val batch = discoverLoads.incrementAndGet()
                        val items = if (filter.contains("category=7")) {
                            listOf(bookCard("cat7-$batch", "玄幻分类好书$batch", "9.5", "玄幻", "玄幻"))
                        } else {
                            listOf(
                                bookCard("b1-$batch", "推荐第一本$batch", "9.2", "都市", "都市"),
                                bookCard("b2-$batch", "推荐第二本$batch", "8.6", "科幻", "科幻"),
                            )
                        }
                        PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = items, filters = discoverFilters)))
                    } else {
                        PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = emptyList())))
                    }
                }
                "/api/v1/modes/fanqie/detail" -> {
                    val id = url.queryParameter("id").orEmpty()
                    PhoneTestCore.json(
                        """{
                            "card":{"source":"fanqie","id":"$id","title":"书名$id","aspect":"3:4","score":"9.2"},
                            "description":"简介",
                            "routes":[{"id":"toc","name":"目录","episodes":[{"index":0,"id":"ch1","title":"第一章"}]}],
                            "canCollect":true
                        }""",
                    )
                }
                "/api/v1/modes/fanqie/chapter", "/api/v1/fanqie/chapter" -> PhoneTestCore.json(
                    """{"bookId":"b1-1","bookTitle":"推荐第一本1","itemId":"ch1","title":"第一章","index":0,"total":1,"paragraphs":["第一段内容。"]}""",
                )
                "/api/v1/modes/fanqie/progress", "/api/v1/fanqie/progress" -> PhoneTestCore.json("""{"ok":true}""")
                "/api/v1/search" -> if (url.queryParameter("q") == "长篇") {
                    val books = List(60) { i -> bookCard("l$i", "长篇$i", "9.%02d".format(i), if (i % 2 == 0) "玄幻" else "都市") }
                    PhoneTestCore.json(CoreJson.encodeToString(SearchResponse(listOf(SearchSection(Mode.FANQIE, label = "番茄小说", items = books)))))
                } else {
                    val resp = SearchResponse(
                        sections = listOf(
                            SearchSection(
                                source = Mode.FANQIE,
                                label = "番茄小说",
                                items = listOf(
                                    bookCard("s1", "神级玄幻高分", "9.4", "玄幻", "玄幻", "热血"),
                                    bookCard("s2", "都市高分日常", "9.1", "都市", "都市"),
                                    bookCard("s3", "玄幻低分测试", "7.9", "玄幻", "玄幻"),
                                ),
                            ),
                        ),
                    )
                    PhoneTestCore.json(CoreJson.encodeToString(resp))
                }
                else -> null
            }
        }
    }

    @After
    fun tearDown() {
        core.stop()
    }

    private fun pump() {
        repeat(4) {
            compose.idleMain()
            ShadowLooper.idleMainLooper()
        }
    }

    @Test
    fun returningFromReaderDoesNotAutoRefreshAndManualRefreshReloadsDiscover() {
        val vm = core.readyVm(Mode.FANQIE)
        core.setState(vm, "modes", listOf(ModeInfo(Mode.FANQIE, label = "番茄小说", ready = true, capabilities = listOf("search"))))
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        compose.runMain { vm.intent(UiIntent.EnterContent) }
        core.await { vm.feeds[vm.feedKey(Mode.FANQIE, "discover")]?.load is Load.Ready }
        pump()

        assertEquals(1, discoverLoads.get())
        compose.onNodeWithText("推荐第一本1").assertIsDisplayed()
        compose.onNodeWithText("9.2分").assertIsDisplayed()
        compose.onNodeWithText("刷新").assertIsDisplayed()

        // Open book detail (TvSurface wraps the cover + score badge) -> start reading -> back to detail -> back to discover.
        compose.onNodeWithText("9.2分").performClick()
        core.await { vm.remote == RemoteState.DetailSheet }
        core.await { vm.detail?.load is Load.Ready }
        pump()

        compose.runMain { vm.openReader(vm.detail!!.card, "ch1") }
        core.await { vm.remote is RemoteState.Reader && vm.reader?.chapter is Load.Ready }
        pump()

        compose.runMain { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        core.await { vm.remote == RemoteState.DetailSheet }
        pump()

        compose.runMain { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        core.await { vm.remote is RemoteState.Browse }
        pump()
        Thread.sleep(80)
        ShadowLooper.idleMainLooper()

        // Discover was NOT auto-refreshed: batch 1 stays on screen.
        assertEquals("returning from reader must not auto-refresh discover", 1, discoverLoads.get())
        compose.onNodeWithText("推荐第一本1").assertIsDisplayed()

        // Clicking manual 「刷新」 reloads discover to batch 2.
        compose.onNodeWithText("刷新").performClick()
        core.await { discoverLoads.get() == 2 && vm.feeds[vm.feedKey(Mode.FANQIE, "discover")]?.load?.valueOrNull?.items?.firstOrNull()?.id == "b1-2" }
        pump()
        compose.onNodeWithText("推荐第一本2").assertIsDisplayed()

        // Discover category filter row switches to 玄幻 category.
        compose.onNodeWithText("玄幻").performClick()
        core.await { seenDiscoverFilters.any { it.contains("category=7") } }
        pump()
        compose.onNodeWithText("玄幻分类好书3").assertIsDisplayed()
    }

    @Test
    fun tvSearchFiltersFanqieBooksByTagAndRating() {
        val vm = core.readyVm(Mode.FANQIE)
        core.setState(vm, "modes", listOf(ModeInfo(Mode.FANQIE, label = "番茄小说", ready = true, capabilities = listOf("search"))))
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        compose.runMain { vm.intent(UiIntent.EnterContent) }
        core.await { vm.feeds[vm.feedKey(Mode.FANQIE, "discover")]?.load is Load.Ready }
        pump()

        compose.runMain {
            vm.intent(UiIntent.EnterContent)
            vm.openModeSearch()
            vm.submitSearch("修仙")
        }
        core.await { vm.search.submission?.load is Load.Ready }
        pump()

        // Rating badges and filter rows render.
        compose.onNodeWithText("标签").assertIsDisplayed()
        compose.onNodeWithText("评分").assertIsDisplayed()
        compose.onNodeWithText("神级玄幻高分").assertIsDisplayed()
        compose.onNodeWithText("9.4分").assertIsDisplayed()
        compose.onNodeWithText("都市高分日常").assertIsDisplayed()

        // Filter by tag 「玄幻」 removes 都市 (first match is the filter pill in GridFilters above the cards).
        compose.onAllNodesWithText("玄幻").onFirst().performClick()
        pump()
        compose.onNodeWithText("神级玄幻高分").assertIsDisplayed()
        compose.onNodeWithText("玄幻低分测试").assertIsDisplayed()
        compose.onNodeWithText("都市高分日常").assertDoesNotExist()

        // Further filter by score 「9.0分+」 leaves only 9.4分 book.
        compose.onNodeWithText("9.0分+").performClick()
        pump()
        compose.onNodeWithText("神级玄幻高分").assertIsDisplayed()
        compose.onNodeWithText("玄幻低分测试").assertDoesNotExist()
    }

    /** #1429: a book opened from filtered results comes back to the same filters and books; a new search starts clean. */
    @Test
    fun tvSearchFiltersStayAfterOpeningABook() {
        val vm = core.readyVm(Mode.FANQIE)
        core.setState(vm, "modes", listOf(ModeInfo(Mode.FANQIE, label = "番茄小说", ready = true, capabilities = listOf("search"))))
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        compose.runMain {
            vm.intent(UiIntent.EnterContent)
            vm.openModeSearch()
            vm.submitSearch("修仙")
        }
        core.await { vm.search.submission?.load is Load.Ready }
        pump()
        compose.onAllNodesWithText("玄幻").onFirst().performClick()
        compose.onNodeWithText("9.0分+").performClick()
        pump()
        compose.onNodeWithText("都市高分日常").assertDoesNotExist()
        compose.onNodeWithText("玄幻低分测试").assertDoesNotExist()

        compose.onNodeWithText("9.4分").performClick()
        core.await { vm.remote == RemoteState.DetailSheet && vm.detail?.load is Load.Ready }
        pump()
        compose.runMain { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        core.await { vm.remote is RemoteState.Browse }
        pump()

        compose.onNodeWithText("神级玄幻高分").assertIsDisplayed()
        compose.onNodeWithText("都市高分日常").assertDoesNotExist()
        compose.onNodeWithText("玄幻低分测试").assertDoesNotExist()

        compose.runMain { vm.submitSearch("都市") }
        core.await { vm.search.submission?.let { it.query == "都市" && it.load is Load.Ready } == true }
        pump()
        compose.onNodeWithText("都市高分日常").assertIsDisplayed()
    }

    @Test
    fun tvSearchComesBackToTheBookOpenedFarDownAFilteredList() {
        val vm = core.readyVm(Mode.FANQIE)
        core.setState(vm, "modes", listOf(ModeInfo(Mode.FANQIE, label = "番茄小说", ready = true, capabilities = listOf("search"))))
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        compose.runMain {
            vm.intent(UiIntent.EnterContent)
            vm.openModeSearch()
            vm.submitSearch("长篇")
        }
        core.await { vm.search.submission?.load is Load.Ready }
        pump()
        compose.onAllNodesWithText("玄幻").onFirst().performClick()
        pump()
        val results = hasScrollToIndexAction() and hasAnyDescendant(hasText("「长篇」的结果", substring = true))
        compose.onNode(results).performScrollToIndex(12) // the header, the section title, then two books a row
        compose.onNodeWithText("9.40分").requestFocus().performKeyInput { pressKey(Key.DirectionCenter) }
        core.await { vm.remote == RemoteState.DetailSheet && vm.detail?.load is Load.Ready }
        pump()
        compose.runMain { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        core.await { vm.remote is RemoteState.Browse }
        pump()

        compose.onNodeWithText("9.40分").assertIsDisplayed().assertIsFocused()
        compose.onNodeWithText("9.41分").assertDoesNotExist()
    }
}
