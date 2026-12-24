package dev.margbug.mydouyin.tv.ui.phone

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.Detail
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.ui.AppRoot
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.PhoneTestCore
import dev.margbug.mydouyin.tv.ui.runMain
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** #758: a video tapped in 相关视频 takes the stage at once, and a second tap does not start it over. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class RelatedVideoSwitch758Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private lateinit var vm: AppViewModel
    private val first = MediaCard(Mode.YOUTUBE, "first", "正在看的视频")
    private val related = listOf(MediaCard(Mode.YOUTUBE, "relA", "相关视频甲"), MediaCard(Mode.YOUTUBE, "relB", "相关视频乙"))
    private val plays = CopyOnWriteArrayList<String>()
    /** Holds back the answer for every video but the first. */
    private val answer = CountDownLatch(1)
    @Volatile private var fails = false

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/modes/youtube/detail" -> PhoneTestCore.json(CoreJson.encodeToString(Detail(card = first, related = related)))
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString<PlayRequest>(body).id
                    plays += id
                    if (id != first.id) answer.await(30, TimeUnit.SECONDS)
                    if (fails) PhoneTestCore.json("""{"error":{"code":"upstream","message":"解析失败"}}""", 502)
                    else PhoneTestCore.json(CoreJson.encodeToString(PlaySession("s-$id", Mode.YOUTUBE, id, title = "会话 $id", streamUrl = "")))
                }
                else -> null
            }
        }
        vm = core.readyVm(Mode.YOUTUBE)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        compose.runMain { vm.openCardForPhone(first) }
        core.await { vm.playback.session?.id == first.id }
        core.await { compose.onAllNodes(hasTestTag(OVERVIEW_TAG)).fetchSemanticsNodes().isNotEmpty() }
        core.await {
            runCatching { compose.onNode(hasTestTag(OVERVIEW_TAG) and hasScrollToNodeAction()).performScrollToNode(hasText("相关视频乙")) }.isSuccess
        }
    }

    @After fun tearDown() {
        answer.countDown()
        compose.runMain { vm.playback.close() }
        core.stop()
    }

    @Test fun aTapShowsTheNextVideoAtOnceAndASecondTapIsIgnored() {
        compose.onNodeWithText("相关视频甲").performClick()
        core.await { plays.contains("relA") }
        compose.onNodeWithText("正在切换视频…").assertIsDisplayed()
        assertEquals("the stage names it above its row in the list", 2, compose.onAllNodesWithText("相关视频甲").fetchSemanticsNodes().size)

        compose.onAllNodesWithText("相关视频甲")[1].performClick()
        compose.waitForIdle()
        answer.countDown()
        core.await { vm.playback.session?.id == "relA" }
        assertEquals(listOf("first", "relA"), plays)
        assertNull(vm.playback.switchingTo)
        compose.onNodeWithText("正在切换视频…").assertDoesNotExist()
    }

    @Test fun anotherVideoTappedMeanwhileTakesOver() {
        compose.onNodeWithText("相关视频甲").performClick()
        core.await { plays.contains("relA") }
        compose.onNodeWithText("相关视频乙").performClick()
        core.await { plays.contains("relB") }
        assertEquals("relB", vm.playback.switchingTo?.id)
        answer.countDown()
        core.await { vm.playback.session?.id == "relB" }
    }

    @Test fun aVideoThatFailsToOpenCanBeRetried() {
        fails = true
        answer.countDown()
        compose.onNodeWithText("相关视频甲").performClick()
        core.await { vm.playback.error != null }
        fails = false
        compose.onNodeWithText("重试").performClick()
        core.await { vm.playback.session?.id == "relA" }
        assertEquals(related.map { it.id }, vm.playbackQueue?.cards?.map { it.id })
    }
}
