package dev.margbug.mydouyin.tv.player

import android.app.Application
import android.content.Context
import android.net.Uri
import android.os.Looper
import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.audio.AudioProcessor
import androidx.media3.common.audio.BaseAudioProcessor
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.ByteArrayDataSource
import androidx.media3.datasource.DataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.analytics.AnalyticsListener
import androidx.media3.exoplayer.audio.DefaultAudioSink
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import java.nio.ByteBuffer
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.sin
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** An IPTV channel whose sound is MPEG Layer II plays with sound on a phone with no decoder for it. */
@OptIn(UnstableApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class)
class Mp2Audio1535Test {
    private class Capture : BaseAudioProcessor() {
        val left = ArrayList<Short>()
        val right = ArrayList<Short>()

        override fun onConfigure(inputAudioFormat: AudioProcessor.AudioFormat): AudioProcessor.AudioFormat = inputAudioFormat

        @Synchronized
        override fun queueInput(inputBuffer: ByteBuffer) {
            val out = replaceOutputBuffer(inputBuffer.remaining())
            while (inputBuffer.hasRemaining()) {
                val l = inputBuffer.short
                val r = inputBuffer.short
                left += l
                right += r
                out.putShort(l).putShort(r)
            }
            out.flip()
        }

        @Synchronized
        fun size() = left.size
    }

    @Test
    fun anMp2ChannelPlaysItsSound() {
        val app = RuntimeEnvironment.getApplication()
        val stream = javaClass.getResourceAsStream("/mp2-48k-256k.ts")!!.readBytes()
        val heard = Capture()
        val renderers = object : TvRenderersFactory(app, false, false) {
            override fun buildAudioSink(context: Context, enableFloatOutput: Boolean, enablePlaybackParams: Boolean) =
                DefaultAudioSink.Builder(context).setAudioProcessors(arrayOf(heard)).build()
        }
        var decoder: String? = null
        var error: PlaybackException? = null
        val player = ExoPlayer.Builder(app, renderers).build()
        player.addAnalyticsListener(object : AnalyticsListener {
            override fun onAudioDecoderInitialized(eventTime: AnalyticsListener.EventTime, decoderName: String, initializedTimestampMs: Long, initializationDurationMs: Long) {
                decoder = decoderName
            }

            override fun onPlayerError(eventTime: AnalyticsListener.EventTime, e: PlaybackException) {
                error = e
            }
        })
        player.setMediaSource(
            ProgressiveMediaSource.Factory(DataSource.Factory { ByteArrayDataSource(stream) }).createMediaSource(MediaItem.fromUri(Uri.parse("test://channel.ts"))),
        )
        player.prepare()
        player.play()
        val deadline = System.nanoTime() + 20_000_000_000
        while (heard.size() < SECOND / 5 && error == null && System.nanoTime() < deadline) {
            shadowOf(Looper.getMainLooper()).idle()
            Thread.sleep(5)
        }
        val audio = player.currentTracks.groups.single { it.type == C.TRACK_TYPE_AUDIO }
        player.release()

        assertNull(error)
        assertTrue(audio.isSelected)
        assertEquals("MyDouyin MP2", decoder)
        // The fixture is half-scale tones: 440 Hz on the left, 1000 Hz on the right.
        assertEquals(0.5, tone(heard.left, 440), 0.02)
        assertEquals(0.0, tone(heard.left, 1000), 0.01)
        assertEquals(0.5, tone(heard.right, 1000), 0.02)
        assertEquals(0.0, tone(heard.right, 440), 0.01)
    }

    /** The amplitude of [hz] in a tenth of a second of [samples], after the encoder's lead-in. */
    private fun tone(samples: List<Short>, hz: Int): Double {
        val n = SECOND / 10
        var re = 0.0
        var im = 0.0
        for (i in 0 until n) {
            val angle = 2 * PI * hz * i / SECOND
            re += samples[SECOND / 20 + i] * cos(angle)
            im += samples[SECOND / 20 + i] * sin(angle)
        }
        return hypot(re, im) * 2 / n / 32768
    }

    private companion object {
        const val SECOND = 48_000
    }
}
