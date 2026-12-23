package dev.margbug.mydouyin.tv.ui

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import dev.margbug.mydouyin.tv.core.CoreEvent
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** A netdisk code shows over the player on TVs and phones, each told how to go on from it (#1411). */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h740dp-xhdpi")
class TvboxQrOverlayTest {
    @get:Rule
    val composeRule = createComposeRule()

    private val png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

    @Test
    fun tellsTvAndPhoneHowToScan() {
        var tv by mutableStateOf(true)
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides tv) {
                TvboxQrOverlay(CoreEvent.TvboxQr(png, "网盘源需使用夸克APP扫码登录"), Modifier)
            }
        }
        composeRule.onNodeWithText("网盘源需使用夸克APP扫码登录").assertIsDisplayed()
        composeRule.onNodeWithText("扫码确认后自动继续播放，按返回键取消").assertIsDisplayed()
        tv = false
        composeRule.onNodeWithText("可截图后在网盘 App 里从相册识别", substring = true).assertIsDisplayed()
    }
}
