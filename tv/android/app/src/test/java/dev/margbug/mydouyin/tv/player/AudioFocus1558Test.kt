package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.graphics.SurfaceTexture
import android.media.AudioManager
import android.media.MediaCodecInfo.CodecCapabilities
import android.media.MediaCodecInfo.CodecProfileLevel
import android.media.MediaFormat
import android.view.Surface
import androidx.annotation.OptIn
import androidx.media3.common.MimeTypes
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.mediacodec.MediaCodecUtil
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.TvSettings
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okio.Buffer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.MediaCodecInfoBuilder
import org.robolectric.shadows.ShadowLooper
import org.robolectric.shadows.ShadowMediaCodec
import org.robolectric.shadows.ShadowMediaCodecList

/**
 * #1558: on a Chromebook (Android 13) the feed moved on to the next video by itself and stood paused, as the
 * system took the audio focus back while the video started.
 */
@OptIn(UnstableApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [33])
class AudioFocus1558Test {
    private val context: Context = RuntimeEnvironment.getApplication()
    private val audio = shadowOf(context.getSystemService(Context.AUDIO_SERVICE) as AudioManager)
    private val server = MockWebServer()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private val clip = checkNotNull(javaClass.getResource("/hevc-l51-144x256.mp4")).readBytes()
    private lateinit var pb: PlaybackController

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest) =
                MockResponse().addHeader("Connection", "close").addHeader("Content-Type", "video/mp4").setBody(Buffer().write(clip))
        }
        server.start()
        val decoder = "c2.v4l2.hevc.decoder"
        val level = CodecProfileLevel().apply { profile = CodecProfileLevel.HEVCProfileMain; level = CodecProfileLevel.HEVCMainTierLevel51 }
        ShadowMediaCodecList.addCodec(MediaCodecInfoBuilder.newBuilder().setName(decoder).setCapabilities(
            MediaCodecInfoBuilder.CodecCapabilitiesBuilder.newBuilder()
                .setMediaFormat(MediaFormat.createVideoFormat(MimeTypes.VIDEO_H265, 1920, 1920))
                .setProfileLevels(arrayOf(level)).setColorFormats(intArrayOf(CodecCapabilities.COLOR_FormatYUV420Flexible)).build(),
        ).build())
        ShadowMediaCodec.addDecoder(decoder, ShadowMediaCodec.CodecConfig(100_000, 100_000) { input, output -> output.put(input) })
        val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString()))
        pb = PlaybackController(context, scope, { client }, { TvSettings() }, onEnded = {
            // What the feed does at a video's end with 自动连播 on (AppViewModel.playQueuedCard).
            pb.prepareSwitch()
            open("v2")
        }, showsTv = { false })
        open("v1")
        player.setVideoSurface(Surface(SurfaceTexture(0)))
    }

    @After fun tearDown() {
        pb.close()
        scope.cancel()
        ShadowLooper.idleMainLooper()
        server.shutdown()
        ShadowMediaCodec.clearCodecs()
        MediaCodecUtil.clearDecoderInfoCache()
    }

    private fun open(id: String) {
        val session = PlaySession(id, Mode.TIKTOK, id, streamUrl = server.url("/v.mp4").toString(), streamType = "mp4")
        pb.open(session, PlayRequest(session.source, session.id))
    }

    private val player get() = checkNotNull(pb.player)

    private fun waitFor(what: String, condition: () -> Boolean) {
        val deadline = System.nanoTime() + 30_000_000_000
        while (!condition()) {
            check(System.nanoTime() < deadline) { "timed out waiting: $what\n${report()}" }
            Thread.sleep(2)
            ShadowLooper.idleMainLooper(10, TimeUnit.MILLISECONDS)
        }
    }

    private fun pass(ms: Int) = repeat(ms / 10) {
        Thread.sleep(2)
        ShadowLooper.idleMainLooper(10, TimeUnit.MILLISECONDS)
    }

    private fun report(): String {
        pb.diagnostics.sample(player)
        return pb.diagnostics.report(context)
    }

    /** Times play was turned on again since [advanceAndLoseFocus]. */
    private var asks = 0

    /** The feed plays v1 to its end and moves on to v2 by itself, whose focus the system takes back. */
    private fun advanceAndLoseFocus() {
        waitFor("v2 playing") { pb.session?.id == "v2" && pb.isPlaying }
        player.addListener(object : Player.Listener {
            override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
                if (playWhenReady) asks++
            }
        })
        audio.lastAudioFocusRequest.listener.onAudioFocusChange(AudioManager.AUDIOFOCUS_LOSS)
        waitFor("paused") { "paused_by audio_focus_loss" in report() }
    }

    @Test fun theNextVideoPlaysOnWhenTheSystemTakesFocusBackAsItStarts() {
        advanceAndLoseFocus()
        waitFor("playing again") { pb.isPlaying }
        assertEquals("v2", pb.session?.id)
        assertEquals(1, asks)
    }

    @Test fun aSystemThatKeepsRefusingLeavesItPausedAfterThreeAsks() {
        waitFor("v2") { pb.session?.id == "v2" && pb.isPlaying }
        audio.setNextFocusRequestResponse(AudioManager.AUDIOFOCUS_REQUEST_FAILED)
        advanceAndLoseFocus()
        waitFor("three asks") { asks == 3 }
        pass(6_000)
        assertEquals(report(), 3, asks)
        assertFalse(report(), player.playWhenReady || pb.isPlaying)
    }

    @Test fun aPauseMeanwhileStays() {
        advanceAndLoseFocus()
        pb.playWhenReady(false)
        pass(6_000)
        assertEquals(report(), 0, asks)
        assertFalse(report(), player.playWhenReady)
    }

    @Test fun theSleepTimerMeanwhileStays() {
        advanceAndLoseFocus()
        pb.pauseForSleep()
        pass(6_000)
        assertEquals(report(), 0, asks)
        assertFalse(report(), player.playWhenReady)
    }
}
