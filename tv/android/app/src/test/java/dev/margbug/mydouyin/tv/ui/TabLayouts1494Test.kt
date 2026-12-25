package dev.margbug.mydouyin.tv.ui

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import dev.margbug.mydouyin.tv.core.ChannelKind
import dev.margbug.mydouyin.tv.core.ChannelTab
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.ui.phone.PhoneSettingsScreen
import dev.margbug.mydouyin.tv.ui.phone.SettingsSubpage
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** #1494: each platform's top tabs in the user's order, any but the last one hidden. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class TabLayouts1494Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)

    @Volatile private var saved = TvSettings()
    @Volatile private var biliTabs = listOf("home" to "首页", "hot" to "热门", "pgc" to "番剧")
    private val tvboxTabs = listOf("discover" to "shelves", "disk" to "disk", "sources" to "sources")

    @Before fun setUp() {
        core.route = { req, body ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/settings" -> {
                    if (req.method == "PUT") saved = CoreJson.decodeFromString(TvSettings.serializer(), body)
                    PhoneTestCore.json(CoreJson.encodeToString(TvSettings.serializer(), saved))
                }
                "/api/v1/modes/bili/channels" -> PhoneTestCore.json(
                    """{"channels":[${biliTabs.joinToString(",") { (id, title) -> """{"id":"$id","title":"$title","kind":"grid"}""" }}]}""",
                )
                "/api/v1/modes/tvbox/channels" -> {
                    fun list(tabs: List<Pair<String, String>>) =
                        tabs.joinToString(",", "[", "]") { (id, kind) -> """{"id":"$id","title":"$id","kind":"$kind"}""" }
                    val shown = tvboxTabs.filterNot { saved.hideTvboxDisk && it.first == "disk" }
                    PhoneTestCore.json("""{"channels":${list(shown)},"all":${list(tvboxTabs)}}""")
                }
                else -> null
            }
        }
        core.start()
    }

    @After fun tearDown() = core.stop()

    private fun ids(vm: AppViewModel) = vm.channels.valueOrNull.orEmpty().map { it.id }

    private fun openPage(vm: AppViewModel) {
        compose.setContent { PhoneSettingsScreen(vm) }
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasText(SettingsSubpage.TABS.title))
        compose.onNodeWithText(SettingsSubpage.TABS.title).performClick()
        core.await { vm.tabCatalog[vm.mode] is Load.Ready }
    }

    private fun tap(description: String) {
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasContentDescription(description))
        compose.onNodeWithContentDescription(description).performClick()
    }

    private fun flip(title: String) = compose.onNodeWithText(title).performClick()

    @Test fun movingAndHidingTabsShowsAtOnceAndOutlivesARestart() {
        val vm = core.readyVm(Mode.BILI)
        core.await { ids(vm) == listOf("home", "hot", "pgc") && vm.channelId == "home" }
        openPage(vm)

        tap("上移番剧")
        tap("上移番剧")
        assertEquals(listOf("pgc", "home", "hot"), ids(vm))
        assertEquals("the page being read stays", "home", vm.channelId)

        flip("首页")
        assertEquals(listOf("pgc", "hot"), ids(vm))
        assertEquals("off the hidden tab to the first one shown", "pgc", vm.channelId)

        // A tab the core adds later goes last.
        biliTabs = listOf("home" to "首页", "new" to "新栏目", "hot" to "热门", "pgc" to "番剧")
        val again = core.readyVm(Mode.BILI)
        core.await { ids(again) == listOf("pgc", "hot", "new") && again.channelId == "pgc" }
    }

    @Test fun theLastTabStaysAndTheDefaultOrderComesBack() {
        val vm = core.readyVm(Mode.BILI)
        core.await { ids(vm).size == 3 }
        openPage(vm)
        tap("下移首页")
        flip("首页")
        flip("热门")
        flip("番剧")
        assertEquals("the last one stays", listOf("pgc"), ids(vm))
        assertEquals("至少保留一个顶栏标签", vm.toast?.message)

        flip("首页")
        flip("恢复默认顺序")
        assertEquals("hidden ones stay hidden", listOf("home", "pgc"), ids(vm))
    }

    @Test fun myTvsDiskTabKeepsItsOwnSettingAndCountsTowardsTheLastOne() {
        val vm = core.readyVm(Mode.TVBOX)
        core.await { ids(vm).size == 3 }
        openPage(vm)
        flip("disk")
        core.await { saved.hideTvboxDisk && ids(vm) == listOf("discover", "sources") }
        flip("sources")
        flip("discover")
        assertEquals(listOf("discover"), ids(vm))
        // 片源 is off the bar, yet the pages that send the user there still open it.
        compose.runMain { vm.openSources() }
        assertEquals("sources", vm.currentChannel()?.id)
    }

    @Test fun tabsThatDidNotLoadKeepTheirPlaceAndAModeNeverOpensWithNone() {
        val tabs = listOf("a", "b", "c").map { ChannelTab(it, it, ChannelKind.GRID) }
        val moved = TabLayout(order = listOf("a", "b", "c")).moved(tabs.filter { it.id != "b" }, "c", -1)
        assertEquals(listOf("c", "b", "a"), moved.order)
        assertEquals(tabs.take(1), TabLayout(hidden = listOf("a")).shown(tabs.take(1)))
        assertEquals(TabLayout(), TabLayout().moved(tabs, "a", -1))
    }

    @Test fun aDamagedLayoutIsTheDefault() {
        val prefs = compose.activity.getSharedPreferences("damaged", Context.MODE_PRIVATE)
        prefs.edit().putString("tabLayouts", "{oops").commit()
        assertTrue(TabLayouts(prefs).of(Mode.BILI) == TabLayout())
    }
}
