package dev.margbug.mydouyin.tv.player

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.requestFocus
import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.Row
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.DanmakuItem
import dev.margbug.mydouyin.tv.ui.phone.LiveChatList
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** #1398: a live room's chat comes in batches; the list shows the newest line whatever a batch brings. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w960dp-h540dp-land-television-mdpi")
class LiveChatFollows1398Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    private var items by mutableStateOf(emptyList<DanmakuItem>())
    private fun lines(range: IntRange) = range.map { DanmakuItem(text = "弹幕$it", user = "水友") }
    private fun assertShows(n: Int) = compose.onNodeWithText("水友：弹幕$n").assertIsDisplayed()

    @Test
    fun tvListKeepsToTheNewestLineAndLeavesTheFocusAlone() {
        items = lines(1..40)
        compose.setContent {
            Row {
                Box(Modifier.size(100.dp).testTag("video").focusable())
                TvLiveDanmakuSidebar(items, danmakuEnabled = true, modifier = Modifier.size(280.dp, 400.dp))
            }
        }
        compose.onNodeWithTag("video").requestFocus()
        assertShows(40) // on opening

        items = lines(1..60) // a batch longer than the screen
        assertShows(60)

        compose.onNodeWithTag(TV_LIVE_SIDEBAR_LIST_TAG).performScrollToIndex(0) // a mouse left it at the top
        items = lines(1..61)
        assertShows(61)

        items = lines(1..200)
        items = lines(30..229) // full: as many lines as before
        assertShows(229)
        compose.onNodeWithTag("video").assertIsFocused()
    }

    @Test
    fun phoneListFollowsBatchesButStaysWhereItIsScrolledUp() {
        items = lines(1..5)
        compose.setContent { Box(Modifier.size(320.dp, 400.dp)) { LiveChatList(items) } }
        items = lines(1..40)
        compose.onNodeWithText("弹幕40").assertIsDisplayed()

        compose.onNodeWithTag("live_chat_list").performScrollToIndex(0)
        items = lines(1..60)
        compose.onNodeWithText("弹幕1").assertIsDisplayed()
    }
}
