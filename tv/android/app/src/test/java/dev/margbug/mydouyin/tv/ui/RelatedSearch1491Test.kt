package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performImeAction
import androidx.compose.ui.test.performTextInput
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

/** #1491: search opened from a Douyin video offers what the core found related to that video. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class RelatedSearch1491Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private lateinit var vm: AppViewModel

    private val related = listOf(listOf("坦克300改装", "越野", "阿强"), listOf("葱油鸡", "十三月"))

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val path = req.requestUrl!!.encodedPath
            when (path) {
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}""")
                "/api/v1/modes/douyin/feed" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = related.mapIndexed { i, words ->
                    MediaCard(
                        Mode.DOUYIN, "d$i", "短片$i", aspect = Aspect.VERTICAL, isVertical = true, durationSec = 15,
                        extra = JsonObject(mapOf("relatedSearches" to JsonArray(words.map(::JsonPrimitive)))),
                    )
                })))
                "/api/v1/search/suggest" -> PhoneTestCore.json("""{"hot":["热搜词"]}""")
                "/api/v1/play" -> {
                    val r = CoreJson.decodeFromString(PlayRequest.serializer(), body)
                    PhoneTestCore.json(CoreJson.encodeToString(PlaySession(
                        "s-${r.id}", Mode.DOUYIN, r.id, streamUrl = core.server.url("/${r.id}.mp4").toString(), isVertical = true, durationSec = 15,
                    )))
                }
                else -> if (path.endsWith(".mp4")) PhoneTestCore.json("", code = 404) else null
            }
        }
        vm = core.readyVm(Mode.DOUYIN)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.embeddedFeedKey == "douyin/recommend" && vm.playback.session?.id == "d0" }
    }

    @After fun tearDown() {
        compose.runMain { vm.playback.close() }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    @Test fun anEmptySearchLooksForTheFirstWordAndAChipForItsOwn() {
        compose.onNodeWithContentDescription("搜索").performClick()
        core.await { vm.page == Page.SEARCH && vm.search.suggest.hot.isNotEmpty() }
        compose.onNodeWithText("当前视频相关").assertIsDisplayed()
        assertEquals("nothing is typed for the user", "", vm.search.text)

        // The likeliest word stands in the empty box, and its keyboard's 搜索 looks for it.
        compose.onNode(hasSetTextAction()).performClick()
        compose.onNode(hasSetTextAction()).performImeAction()
        core.await { vm.search.submission?.query == "坦克300改装" }
        assertEquals(Mode.DOUYIN, vm.search.submission?.mode)

        compose.runMain { vm.setSearchText("") }
        compose.idleMain()
        compose.onNodeWithText("阿强").performClick()
        core.await { vm.search.submission?.query == "阿强" }
    }

    @Test fun typedWordsAndOtherPlatformsLeaveTheVideoOut() {
        compose.onNodeWithContentDescription("搜索").performClick()
        core.await { vm.page == Page.SEARCH }
        compose.onNode(hasSetTextAction()).performTextInput("猫")
        compose.idleMain()
        compose.onNodeWithText("当前视频相关").assertDoesNotExist()
        compose.onNode(hasSetTextAction()).performImeAction()
        core.await { vm.search.submission?.query == "猫" }
        compose.runMain {
            vm.setSearchText("")
            vm.openModeSearch(Mode.BILI)
        }
        compose.idleMain()
        compose.onNodeWithText("当前视频相关").assertDoesNotExist()
        compose.runMain { vm.openModeSearch(Mode.DOUYIN) }
        compose.idleMain()
        compose.onNodeWithText("当前视频相关").assertIsDisplayed()
    }

    @Test fun theNextVideoBringsItsOwnWordsAndASearchFromElsewhereNone() {
        compose.runMain { vm.stepShortFeed(1) }
        core.await { vm.playback.session?.id == "d1" }
        compose.onNodeWithContentDescription("搜索").performClick()
        compose.idleMain()
        assertEquals(related[1], vm.search.related)
        compose.runMain {
            vm.showPage(Page.SETTINGS)
            vm.openModeSearch(Mode.DOUYIN)
        }
        compose.idleMain()
        assertEquals(emptyList<String>(), vm.search.related)
    }

    @Test @Config(qualifiers = "w1280dp-h800dp-land-xhdpi")
    fun theTabletsSearchOffersThemToo() {
        compose.runMain { vm.openModeSearch() }
        compose.idleMain()
        compose.onNodeWithText("当前视频相关").assertIsDisplayed()
        compose.onNode(hasSetTextAction()).performImeAction()
        core.await { vm.search.submission?.query == "坦克300改装" }
    }
}
