package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.core.Mode
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.SocketPolicy
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** #1536: a downloaded 红果 episode plays with the danmaku saved beside it, and asks the site for nothing. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class OfflineDanmaku1536Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private lateinit var vm: AppViewModel

    @Before fun start() {
        core.start()
        core.route = { req, _ ->
            val path = req.requestUrl!!.encodedPath
            when {
                path.endsWith("/file") -> MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE)
                path.endsWith("/danmaku") -> {
                    val job = path.split("/")[4]
                    val first = req.requestUrl!!.queryParameter("seg") == "0"
                    PhoneTestCore.json(if (first) """{"items":[{"timeSec":2,"text":"$job 的弹幕","color":"#FFFFFF","mode":1,"size":25}]}""" else """{"items":[]}""")
                }
                else -> null
            }
        }
    }

    @After fun stop() {
        compose.runMain { vm.playback.close() }
        core.stop()
    }

    private fun episode(index: Int, danmaku: Boolean = true) = DownloadItem(
        "dl-$index", Mode.HONGGUO, "1536", title = "短剧", episodeIndex = index, status = "completed",
        danmakuEndpoint = if (danmaku) "/api/v1/downloads/dl-$index/danmaku" else "",
    )

    @Test fun savedEpisodesPlayWithTheirOwnDanmaku() {
        // No UI: the danmaku layer draws every frame, so a composed player never lets the test clock idle.
        vm = core.readyVm(Mode.HONGGUO)
        val texts = { vm.playback.danmaku.loaded().map { it.text } }
        compose.runMain {
            listOf(episode(0), episode(1), episode(2, danmaku = false)).forEach(vm.downloads::onUpdated)
            vm.openDownload(episode(0))
        }
        core.await { texts() == listOf("dl-0 的弹幕") }
        assertTrue(vm.playback.session!!.danmaku.supported)

        compose.runMain { vm.onPlaybackEnded() }
        core.await { texts() == listOf("dl-1 的弹幕") }

        // Downloaded before danmaku were kept, or the site did not answer: plays on without them.
        compose.runMain { vm.onPlaybackEnded() }
        core.await { vm.playback.session?.currentEpisodeIndex == 2 }
        assertFalse(vm.playback.session!!.danmaku.supported)
        assertEquals(emptyList<String>(), texts())
        assertTrue(core.paths().none { it == "/api/v1/play" || it == "/api/v1/danmaku" })
    }
}
