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
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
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
 * #1490: on a Sharp TV (MStar, Android 6) every video loaded and stood at 已暂停, without an error, and OK
 * only made the word blink. Media3 does exactly that while the system refuses it audio focus.
 */
@OptIn(UnstableApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [23])
class TvAudioFocus1490Test {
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
        val decoder = "OMX.MS.HEVC.Decoder"
        val level = CodecProfileLevel().apply { profile = CodecProfileLevel.HEVCProfileMain; level = CodecProfileLevel.HEVCMainTierLevel51 }
        ShadowMediaCodecList.addCodec(MediaCodecInfoBuilder.newBuilder().setName(decoder).setCapabilities(
            MediaCodecInfoBuilder.CodecCapabilitiesBuilder.newBuilder()
                .setMediaFormat(MediaFormat.createVideoFormat(MimeTypes.VIDEO_H265, 1920, 1920))
                .setProfileLevels(arrayOf(level)).setColorFormats(intArrayOf(CodecCapabilities.COLOR_FormatYUV420Flexible)).build(),
        ).build())
        ShadowMediaCodec.addDecoder(decoder, ShadowMediaCodec.CodecConfig(100_000, 100_000) { input, output -> output.put(input) })
    }

    @After fun tearDown() {
        pb.close()
        scope.cancel()
        ShadowLooper.idleMainLooper()
        server.shutdown()
        ShadowMediaCodec.clearCodecs()
        MediaCodecUtil.clearDecoderInfoCache()
    }

    private var showsTv = false

    private fun open(isTv: Boolean) {
        showsTv = isTv
        val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString()))
        pb = PlaybackController(context, scope, { client }, { TvSettings() }, {}, showsTv = { showsTv })
        val session = PlaySession("s1", Mode.BILI, "BV1", streamUrl = server.url("/v.mp4").toString(), streamType = "mp4")
        pb.open(session, PlayRequest(session.source, session.id))
        player.setVideoSurface(Surface(SurfaceTexture(0)))
        // The clip lasts a second.
        player.repeatMode = Player.REPEAT_MODE_ONE
    }

    private val player get() = checkNotNull(pb.player)

    private fun step() {
        Thread.sleep(2)
        ShadowLooper.idleMainLooper(10, TimeUnit.MILLISECONDS)
    }

    private fun waitFor(what: String, condition: () -> Boolean) {
        val deadline = System.nanoTime() + 30_000_000_000
        while (!condition()) {
            check(System.nanoTime() < deadline) { "timed out waiting: $what\n${report()}" }
            step()
        }
    }

    private fun play(ms: Int) = repeat(ms / 10) { step() }

    private fun report(): String {
        pb.diagnostics.sample(player)
        return pb.diagnostics.report(context)
    }

    private fun systemSends(change: Int) = audio.lastAudioFocusRequest.listener.onAudioFocusChange(change)

    @Test fun aTvThatRefusesFocusPlaysAnywayAndOkStillPauses() {
        audio.setNextFocusRequestResponse(AudioManager.AUDIOFOCUS_REQUEST_FAILED)
        open(isTv = true)
        waitFor("playing") { pb.isPlaying }
        play(500)
        assertTrue(report(), pb.isPlaying)
        assertTrue(report(), "音频焦点  系统不给，已不再申请" in report() && "audio_focus_given_up" in report())

        pb.togglePlayPause()
        play(500)
        assertFalse("OK pauses", player.playWhenReady || pb.isPlaying)
        pb.togglePlayPause()
        waitFor("playing after OK") { pb.isPlaying }
    }

    @Test fun aTvThatTakesFocusBackAsTheSoundStartsPlaysAnyway() {
        open(isTv = true)
        waitFor("playing") { pb.isPlaying }
        systemSends(AudioManager.AUDIOFOCUS_LOSS)
        waitFor("focus given up") { "audio_focus_given_up" in report() }
        play(500)
        assertTrue(report(), pb.isPlaying)
    }

    @Test fun okPlaysOnATvThatHoldsTheSoundBackForAMomentWithoutEnd() {
        open(isTv = true)
        waitFor("playing") { pb.isPlaying }
        systemSends(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT)
        waitFor("held") { !pb.isPlaying }
        assertTrue(report(), "suppressionReason=TRANSIENT_AUDIO_FOCUS_LOSS" in report() && "音频焦点  被暂时收走" in report())
        pb.togglePlayPause()
        waitFor("playing after one OK") { pb.isPlaying }
    }

    /** An AOSP box with a touchscreen flag passes for a phone until its remote is used (#489). */
    @Test fun aBoxTakenForAPhonePlaysOnceItsRemoteMakesItATv() {
        audio.setNextFocusRequestResponse(AudioManager.AUDIOFOCUS_REQUEST_FAILED)
        open(isTv = false)
        waitFor("refused") { player.playbackState == Player.STATE_READY && !player.playWhenReady }
        showsTv = true
        pb.togglePlayPause()
        waitFor("playing after OK") { pb.isPlaying }
    }

    @Test fun anotherAppTakingFocusLaterStillPausesATv() {
        open(isTv = true)
        waitFor("playing") { pb.isPlaying }
        play(TvAudioFocus.SETTLE_MS.toInt() + 500)
        systemSends(AudioManager.AUDIOFOCUS_LOSS)
        waitFor("paused") { !player.playWhenReady }
        play(500)
        assertFalse(report(), pb.isPlaying)
        assertFalse(report(), "audio_focus_given_up" in report())
        pb.togglePlayPause()
        waitFor("playing after OK") { pb.isPlaying }
    }

    /** What the TV did before, and what a phone in a call has to do. The report now names the cause. */
    @Test fun aPhoneRefusedFocusStaysPausedAndTheReportSaysWhy() {
        audio.setNextFocusRequestResponse(AudioManager.AUDIOFOCUS_REQUEST_FAILED)
        open(isTv = false)
        waitFor("ready and paused") { player.playbackState == Player.STATE_READY && !player.playWhenReady }
        pb.togglePlayPause()
        waitFor("refused again") { !player.playWhenReady }
        play(500)
        assertFalse(report(), pb.isPlaying)
        assertTrue(report(), "playbackState=READY  playWhenReady=false (AUDIO_FOCUS_LOSS)  suppressionReason=NONE" in report())
        assertTrue(report(), "音频焦点  被拒绝或收走" in report() && "paused_by audio_focus_loss" in report())
    }
}
