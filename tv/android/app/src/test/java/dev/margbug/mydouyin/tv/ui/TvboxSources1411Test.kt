package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isFocused
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.Detail
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.MediaSource
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.Route
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

/** A title several MyTV sites have: its page lists them, and another opens in place of the one shown (#1411). */
@RunWith(RobolectricTestRunner::class)
class TvboxSources1411Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val vms = mutableListOf<AppViewModel>()
    private val title = MediaCard(Mode.TVBOX, "search:site::三体", "三体")
    private val names = listOf("good" to "好源", "bad" to "坏源", "spare" to "备源")

    /** No site opened by itself, as the core then answers. */
    private var noneOpened = false

    private fun page(site: String) = Detail(
        card = if (site.isEmpty()) title else MediaCard(Mode.TVBOX, "$site::1", "三体"),
        routes = if (site.isEmpty()) emptyList() else listOf(Route("route-0", "线路一", List(2) { Episode(it, "$it", "$site 第${it + 1}集") })),
        sources = names.map { (key, name) -> MediaSource("$key::1", name, active = key == site) },
        notice = if (site.isEmpty()) "自动试过的片源都没有打开" else "",
    )

    @Before fun setUp() {
        core.route = { req, _ ->
            val url = req.requestUrl!!
            if (url.encodedPath != "/api/v1/modes/tvbox/detail") null
            else when (val id = url.queryParameter("id")!!) {
                title.id -> PhoneTestCore.json(CoreJson.encodeToString(Detail.serializer(), page(if (noneOpened) "" else "good")))
                "bad::1" -> PhoneTestCore.json("""{"error":{"code":"upstream","message":"源站失效"}}""", 502)
                else -> PhoneTestCore.json(CoreJson.encodeToString(Detail.serializer(), page(id.removeSuffix("::1"))))
            }
        }
        core.start()
    }

    @After fun tearDown() {
        compose.runMain { vms.forEach { it.playback.close() } }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    private fun open(tv: Boolean): AppViewModel {
        val vm = core.readyVm(Mode.TVBOX).also { vms += it }
        if (!tv) compose.runMain { vm.setTouchRouting(true) }
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides tv) {
                Box(if (tv) Modifier.size(960.dp, 540.dp) else Modifier) { AppRoot(vm) }
            }
        }
        compose.runMain { vm.openDetail(title) }
        core.await { vm.detail?.load is Load.Ready }
        compose.idleMain()
        return vm
    }

    private fun press(key: Key) {
        compose.onRoot().performKeyInput { pressKey(key) }
        compose.idleMain()
    }

    private fun focused() = compose.onNode(isFocused()).fetchSemanticsNode().let { node ->
        generateSequence(listOf(node)) { level -> level.flatMap { it.children }.ifEmpty { null } }.flatten()
            .firstNotNullOf { it.config.getOrNull(SemanticsProperties.Text)?.joinToString("") }
    }

    private fun shown(vm: AppViewModel) = vm.detail?.load?.valueOrNull?.card?.id

    @Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
    @Test fun theRemoteOpensAnotherSourceAndStaysOnTheRow() {
        val vm = open(tv = true)
        assertEquals("good::1", shown(vm))
        assertEquals("播放", focused())
        press(Key.DirectionDown)
        assertEquals("好源", focused())
        press(Key.DirectionRight)
        press(Key.DirectionCenter)
        core.await { vm.toast?.message?.contains("源站失效") == true }
        assertEquals("a source that fails leaves the page", "good::1", shown(vm))

        press(Key.DirectionRight)
        assertEquals("备源", focused())
        press(Key.DirectionCenter)
        core.await { shown(vm) == "spare::1" }
        compose.idleMain()
        assertEquals("备源", focused())
        assertTrue(vm.detail!!.load.valueOrNull!!.sources.single { it.active }.id == "spare::1")
        press(Key.DirectionDown)
        assertTrue(focused(), focused() == "正序" || focused().startsWith("spare 第"))
    }

    @Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
    @Test fun withNoSourceOpenTheRemoteStartsOnThem() {
        noneOpened = true
        val vm = open(tv = true)
        compose.onNodeWithText("自动试过的片源都没有打开").assertExists()
        compose.onAllNodesWithText("播放").assertCountEquals(0)
        assertEquals("好源", focused())
        press(Key.DirectionCenter)
        core.await { shown(vm) == "good::1" }
        compose.idleMain()
        assertEquals("好源", focused())
        press(Key.DirectionUp)
        assertEquals("播放", focused())
    }

    @Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
    @Test fun aPhonePicksASource() {
        val vm = open(tv = false)
        compose.onAllNodes(hasScrollToNodeAction()).onFirst().performScrollToNode(hasText("片源 (3)"))
        compose.onNodeWithText("备源").performClick()
        core.await { shown(vm) == "spare::1" }
    }
}
