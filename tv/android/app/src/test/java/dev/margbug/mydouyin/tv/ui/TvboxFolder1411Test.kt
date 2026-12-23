package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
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

/** A MyTV site's folders open one inside the other, and Back returns through each to where it started (#1411). */
@RunWith(RobolectricTestRunner::class)
class TvboxFolder1411Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val vms = mutableListOf<AppViewModel>()

    private fun folder(id: String, title: String) =
        MediaCard(Mode.TVBOX, id, title, extra = JsonObject(mapOf("folder" to JsonPrimitive(true))))

    private var lists = mapOf(
        "library" to listOf(MediaCard(Mode.TVBOX, "seed::0", "别的影片"), folder("seed::/m/@folder", "三体 第一季")),
        "folder:seed::/m/@folder" to listOf(folder("seed::{\"嘟嘟\":[]}", "夸父(2)"), folder("seed::dd", "嘟嘟(4)")),
        "folder:seed::dd" to listOf(MediaCard(Mode.TVBOX, "seed::1", "三体 4K"), MediaCard(Mode.TVBOX, "seed::2", "三体 1080P")),
    )

    @Before fun setUp() {
        core.route = { req, _ ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/tvbox/channels" -> PhoneTestCore.json("""{"channels":[{"id":"library","title":"片库","kind":"grid"}]}""")
                "/api/v1/modes/tvbox/feed" ->
                    PhoneTestCore.json(CoreJson.encodeToString(FeedPage.serializer(), FeedPage(items = lists.getValue(url.queryParameter("channel")!!))))
                else -> null
            }
        }
        core.start()
    }

    @After fun tearDown() {
        compose.runMain { vms.forEach { it.playback.close() } }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    private fun library(tv: Boolean): AppViewModel {
        val vm = core.readyVm(Mode.TVBOX).also { vms += it }
        if (!tv) compose.runMain { vm.setTouchRouting(true) }
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides tv) {
                Box(if (tv) Modifier.size(960.dp, 540.dp) else Modifier) { AppRoot(vm) }
            }
        }
        shows(vm, "library")
        return vm
    }

    private fun shows(vm: AppViewModel, channel: String) {
        core.await { vm.feeds[vm.feedKey(Mode.TVBOX, channel)]?.load is Load.Ready }
        compose.idleMain()
    }

    private fun back(vm: AppViewModel) {
        compose.runMain { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        compose.idleMain()
    }

    private fun focused(vm: AppViewModel) = (vm.focusedTarget as? FocusedTarget.Card)?.card?.title

    @Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
    @Test fun theRemoteWalksIntoFoldersAndBackOutToEachCard() {
        val vm = library(tv = true)
        fun press(key: Key) {
            compose.onRoot().performKeyInput { pressKey(key) }
            compose.idleMain()
        }
        compose.runMain { vm.intent(UiIntent.EnterContent) }
        compose.idleMain()
        press(Key.DirectionRight)
        assertEquals("三体 第一季", focused(vm))
        press(Key.DirectionCenter)
        shows(vm, "folder:seed::/m/@folder")
        assertEquals("夸父(2)", focused(vm))
        press(Key.DirectionRight)
        press(Key.DirectionCenter)
        shows(vm, "folder:seed::dd")
        press(Key.DirectionRight)
        assertEquals("三体 1080P", focused(vm))
        press(Key.DirectionCenter)
        assertEquals(RemoteState.DetailSheet, vm.remote)
        assertEquals("seed::2", vm.detail?.card?.id)

        back(vm)
        assertEquals(RemoteState.CreatorSheet, vm.remote)
        assertEquals("三体 1080P", focused(vm))
        back(vm)
        assertEquals("嘟嘟(4)", focused(vm))
        back(vm)
        assertEquals(RemoteState.BrowseContent, vm.remote)
        assertEquals("三体 第一季", focused(vm))
    }

    @Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
    @Test fun aPhonePlaysAFilmFromAFolderAndGoesBackThroughThem() {
        // The first card is the large one a phone has room for.
        lists = lists + ("library" to lists.getValue("library").drop(1))
        val vm = library(tv = false)
        fun tap(title: String) {
            compose.onAllNodesWithText(title, substring = true).onLast().performClick()
            compose.idleMain()
        }
        tap("三体 第一季")
        shows(vm, "folder:seed::/m/@folder")
        tap("嘟嘟(4)")
        shows(vm, "folder:seed::dd")
        tap("三体 4K")
        core.await { core.requests.any { it.first.requestUrl!!.encodedPath == "/api/v1/play" && "seed::1" in it.second } }
        val play = core.requests.first { it.first.requestUrl!!.encodedPath == "/api/v1/play" }.first
        assertEquals("the core shows a code and lists folders only for a client that says so", "1", play.getHeader("X-MyDouyin-TVBox"))

        // This core has no stream for it: the player closes onto the folder.
        core.await { vm.remote == RemoteState.CreatorSheet }
        assertEquals("seed::dd", vm.creator?.folder?.id)
        back(vm)
        assertEquals("seed::/m/@folder", vm.creator?.folder?.id)
        back(vm)
        assertEquals(RemoteState.BrowseContent, vm.remote)
    }
}
