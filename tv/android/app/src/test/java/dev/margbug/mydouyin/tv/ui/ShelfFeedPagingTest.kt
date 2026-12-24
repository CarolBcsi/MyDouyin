package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.performScrollToNode
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.Shelf
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/** 懂片帝's 推荐 pages by whole shelves: the next page's go below the ones shown, on a phone and a TV. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ShelfFeedPagingTest {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)

    @Before fun setUp() = core.start()

    @After fun tearDown() = core.stop()

    private fun shelf(title: String, vararg ids: String) =
        Shelf(title, title, Aspect.POSTER, ids.map { MediaCard(Mode.DONGPIAN, it, "影片$it", aspect = Aspect.POSTER) })

    private val first = FeedPage(
        shelves = List(5) { shelf("栏目$it", "a$it", "b$it") } + shelf("高分电影", "h1", "h2"),
        nextCursor = "offset6",
        hasMore = true,
    )
    private val second = FeedPage(shelves = listOf(shelf("高分电影", "h2", "h3"), shelf("冷门好片", "c1")))

    private fun openHome(isTv: Boolean): AppViewModel {
        core.route = { req, _ ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/modes/dongpian/channels" -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"推荐","kind":"shelves"}]}""")
                "/api/v1/modes/dongpian/feed" -> PhoneTestCore.json(
                    CoreJson.encodeToString(if (req.requestUrl!!.queryParameter("cursor").isNullOrEmpty()) first else second),
                )
                else -> null
            }
        }
        val vm = core.readyVm(Mode.DONGPIAN)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides isTv) { AppRoot(vm) } }
        core.await { page(vm) != null }
        return vm
    }

    private fun page(vm: AppViewModel) = vm.feeds[vm.feedKey(Mode.DONGPIAN, "home")]?.load?.valueOrNull

    private fun assertPaged(vm: AppViewModel) {
        core.await { page(vm)!!.shelves.size == 7 }
        val page = page(vm)!!
        assertEquals(listOf("h1", "h2", "h3"), page.shelves[5].items.map { it.id })
        assertEquals("冷门好片", page.shelves[6].title)
        assertFalse(page.hasMore)
        assertEquals(2, core.paths().count { it == "/api/v1/modes/dongpian/feed" })
    }

    @Test
    fun phoneShowsTheNextPagesShelves() {
        val vm = openHome(isTv = false)
        assertPaged(vm)
        compose.onAllNodes(hasScrollToNodeAction()).onFirst().performScrollToNode(hasText("冷门好片"))
        compose.onAllNodesWithText("冷门好片").onFirst().assertIsDisplayed()
    }

    @Test
    @Config(qualifiers = "w960dp-h540dp-land-xhdpi")
    fun tvLoadsTheNextPagesShelvesNearTheEnd() {
        val vm = openHome(isTv = true)
        // The other vertical list is the sidebar's one mode.
        val rows = compose.onNode(SemanticsMatcher("the shelves") { (it.config.getOrNull(SemanticsProperties.CollectionInfo)?.rowCount ?: 0) > 1 })
        rows.performScrollToNode(hasText("高分电影"))
        assertPaged(vm)
        rows.performScrollToNode(hasText("冷门好片"))
    }
}
