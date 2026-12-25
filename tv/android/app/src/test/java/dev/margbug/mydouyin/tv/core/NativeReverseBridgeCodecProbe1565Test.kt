package dev.margbug.mydouyin.tv.core

import android.os.Looper
import android.webkit.WebView
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.Implementation
import org.robolectric.annotation.Implements
import org.robolectric.shadows.ShadowWebSettings

/** Douyin's DRM query made decoders in the app's process on a TCL TV's WebView 66, which crashed there (#1565). */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], shadows = [NativeReverseBridgeCodecProbe1565Test.ScriptedWebView::class])
class NativeReverseBridgeCodecProbe1565Test {
    @Implements(WebView::class)
    class ScriptedWebView : CountingWebView() {
        val scripts = mutableListOf<String>()

        @Implementation
        override fun evaluateJavascript(script: String, callback: android.webkit.ValueCallback<String>?) {
            scripts += script
        }
    }

    /** What the hidden page runs by itself once it went to [url], on a WebView of Chrome [version]. */
    private fun scriptsOnceAt(url: String, version: String): List<String> = runBlocking {
        ShadowWebSettings.setDefaultUserAgent(
            "Mozilla/5.0 (Linux; Android 9; TCL Android TV; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/$version Safari/537.36",
        )
        val bridge = NativeReverseBridge(RuntimeEnvironment.getApplication(), CoreClient(CoreEndpoint("http://localhost/", "")), this)
        val view = bridge.loadedPage(url)
        val shadow = shadowOf(view) as ScriptedWebView
        shadow.scripts.clear()
        // Chrome 66 runs a script asked for here in the page before, where it does nothing.
        view.webViewClient.onPageStarted(view, url, null)
        assertEquals("no script before the page is there", emptyList<String>(), shadow.scripts)
        view.webViewClient.doUpdateVisitedHistory(view, url, false)
        bridge.stop()
        shadowOf(Looper.getMainLooper()).idle()
        shadow.scripts
    }

    @Test
    fun oldWebViewsAnswerDouyinsDrmQueryWithoutMakingDecoders() {
        val feed = "https://www.douyin.com/?recommend=1"
        assertEquals(listOf(NO_DRM_QUERY), scriptsOnceAt(feed, "66.0.3359.158"))
        assertEquals(listOf(NO_DRM_QUERY), scriptsOnceAt("https://live.douyin.com/", "76.0.3809.132"))
    }

    @Test
    fun otherPagesAndNewerWebViewsKeepTheirDrmQuery() {
        assertEquals(emptyList<String>(), scriptsOnceAt("https://www.douyin.com/?recommend=1", "77.0.3865.116"))
        assertEquals(emptyList<String>(), scriptsOnceAt("https://www.tiktok.com/", "66.0.3359.158"))
    }
}
