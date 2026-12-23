package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayActions
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.RouteOption
import dev.margbug.mydouyin.tv.player.TV_AUDIO_STAGE_TAG
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class LocalBookmarks1195Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val film = MediaCard(Mode.TVBOX, "film", "海边的夏天", author = "港湾影院")
    private val clip = MediaCard(Mode.BILI, "BV1", "城市里的小鸟", author = "自然笔记")
    @Volatile private var cards = listOf(film, clip)

    @After fun stop() = core.stop()

    private fun ready(): AppViewModel {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/hub/bookmarks" -> {
                    if (req.method == "DELETE") cards = cards.filterNot { it.id == url.queryParameter("id") }
                    if (req.method == "PUT") cards = cards + CoreJson.decodeFromString(MediaCard.serializer(), body)
                    PhoneTestCore.json(CoreJson.encodeToString(cards))
                }
                "/api/v1/hub/history" -> PhoneTestCore.json("""{"items":[${CoreJson.encodeToString(clip)}]}""")
                else -> null
            }
        }
        return core.readyVm(Mode.BILI)
    }

    private fun open(tv: Boolean): AppViewModel {
        val vm = ready()
        compose.runMain {
            if (tv) vm.chooseThemeMode(dev.margbug.mydouyin.tv.ui.theme.AppThemeMode.DARK)
            vm.showPage(Page.HISTORY)
            vm.intent(UiIntent.EnterContent)
        }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides tv) { AppRoot(vm) } }
        core.await { vm.history is Load.Ready }
        val entry = compose.onNodeWithText("本地收藏")
        if (tv) entry.performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.RequestFocus)
            .performKeyInput { pressKey(Key.DirectionCenter) } else entry.performClick()
        core.await { compose.onAllNodesWithText(film.title).fetchSemanticsNodes().isNotEmpty() }
        compose.saveUiCapture(if (tv) "bookmarks-tv" else "bookmarks-phone")
        return vm
    }

    @Test fun phoneFiltersAndRemovesFromLibrary() {
        val vm = open(false)
        compose.onNode(hasText(vm.modeInfo(Mode.BILI).label) and isSelectable()).performClick()
        compose.onNodeWithText(film.title).assertDoesNotExist()
        compose.onNodeWithText(clip.title).performTouchInput { longClick() }
        compose.onNodeWithText("取消本地收藏").performClick()
        core.await { cards == listOf(film) && !vm.bookmarked(clip) }
        compose.onNodeWithText("返回片库").performClick()
        compose.onNodeWithText(clip.title).performTouchInput { longClick() }
        compose.onNodeWithText("加入本地收藏").performClick()
        core.await { cards == listOf(film, clip) && vm.bookmarked(clip) }
    }

    @Test @Config(qualifiers = "w960dp-h540dp-land-television-xhdpi")
    fun tvTogglesPlayingLiveChannelWithoutPlatformCollect() {
        val vm = ready()
        val session = PlaySession("live", Mode.TVBOX, "channel", "新闻", isLive = true, streamUrl = core.server.url("/live").toString())
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { AppRoot(vm) } }
        try {
            compose.runMain {
                vm.intent(UiIntent.PlayLong(live = true))
                vm.playback.applyOpenedState(session, PlayRequest(Mode.TVBOX, session.id), startAtSec = 0)
                vm.onKey(KeyInput(RemoteKey.MENU))
            }
            fun press(label: String) {
                compose.onNodeWithText(label).requestFocus().performKeyInput { pressKey(Key.DirectionCenter) }
            }
            press("互动")
            press("加入本地收藏")
            core.await { cards.any { it.id == session.id && it.isLive } && vm.bookmarked(cards.last()) }
            press("取消本地收藏")
            core.await { cards == listOf(film, clip) }
        } finally {
            compose.runMain { vm.playback.close() }
        }
    }

    /** #1403: a station's player says it can be saved, and MENU then OK saves it. */
    @Test @Config(qualifiers = "w960dp-h540dp-land-television-xhdpi")
    fun tvRadioStageOffersTheBookmarkAndMenuLandsOnIt() {
        val vm = ready()
        val radio = Mode.of("radio")
        val station = PlaySession(
            "s-cnr1", radio, "cnr1", "CNR-1 中国之声", isLive = true, streamUrl = core.server.url("/live").toString(),
            routes = listOf(RouteOption("main", "主线路", active = true), RouteOption("backup", "备用线路")),
            actions = PlayActions(canCollect = true),
        )
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { AppRoot(vm) } }
        try {
            compose.runMain {
                vm.intent(UiIntent.PlayLong(live = true))
                vm.playback.applyOpenedState(station, PlayRequest(radio, station.id), startAtSec = 0)
            }
            fun onStage(label: String) = compose.onNode(hasText(label, substring = true) and hasAnyAncestor(hasTestTag(TV_AUDIO_STAGE_TAG)), useUnmergedTree = true)
            onStage("加入本地收藏").assertIsDisplayed()
            compose.saveUiCapture("radio-tv-stage")

            compose.runMain { vm.onKey(KeyInput(RemoteKey.MENU)) }
            compose.waitForIdle()
            compose.saveUiCapture("radio-tv-menu")
            compose.onNode(hasText("加入本地收藏") and isFocused()).performKeyInput { pressKey(Key.DirectionCenter) }
            core.await { cards.any { it.source == radio && it.id == station.id && it.isLive } && vm.bookmarked(cards.last()) }
            onStage("取消本地收藏").assertIsDisplayed()

            compose.onNode(hasText("取消本地收藏") and isFocused()).performKeyInput { pressKey(Key.DirectionCenter) }
            core.await { cards == listOf(film, clip) }
        } finally {
            compose.runMain { vm.playback.close() }
        }
    }

    @Test @Config(qualifiers = "w960dp-h540dp-land-television-xhdpi")
    fun tvOpensFilmWithRemote() {
        val vm = open(true)
        compose.onNode(hasText(vm.modeInfo(Mode.TVBOX).label) and hasAnySibling(hasText("全部"))).requestFocus()
            .performKeyInput { pressKey(Key.DirectionCenter) }
        compose.onNodeWithText(clip.title).assertDoesNotExist()
        compose.onRoot().performKeyInput { pressKey(Key.DirectionDown) }
        core.await { (vm.focusedTarget as? FocusedTarget.Card)?.card?.id == film.id }
        compose.onRoot().performKeyInput { pressKey(Key.DirectionCenter) }
        core.await { core.paths().any { it.endsWith("/tvbox/detail") } }
        assertFilterStaysOnReturn(vm)
    }

    @Test fun phoneFilterStaysAfterOpeningAFilm() {
        val vm = open(false)
        compose.onNode(hasText(vm.modeInfo(Mode.TVBOX).label) and isSelectable()).performClick()
        compose.runMain { vm.openDetail(film) }
        core.await { vm.remote == RemoteState.DetailSheet }
        assertFilterStaysOnReturn(vm)
    }

    /** #1429: opening a record took the picked source with it. */
    private fun assertFilterStaysOnReturn(vm: AppViewModel) {
        compose.idleMain()
        compose.runMain { vm.onKey(KeyInput(RemoteKey.BACK)) }
        core.await { vm.remote is RemoteState.Browse && compose.onAllNodesWithText(film.title).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText(clip.title).assertDoesNotExist()
    }
}
