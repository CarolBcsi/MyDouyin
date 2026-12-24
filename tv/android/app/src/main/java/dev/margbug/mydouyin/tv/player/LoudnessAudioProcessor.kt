package dev.margbug.mydouyin.tv.player

import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.Player
import androidx.media3.common.Timeline
import androidx.media3.common.audio.AudioProcessor.AudioFormat
import androidx.media3.common.audio.BaseAudioProcessor
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.hls.HlsManifest
import java.nio.ByteBuffer
import kotlin.math.abs
import kotlin.math.exp
import kotlin.math.roundToInt
import kotlin.math.tanh

@OptIn(UnstableApi::class)
internal class LoudnessAudioProcessor : BaseAudioProcessor() {
    @Volatile var targetGain = 1f

    /** How much louder a live room plays by its own loudness, as on Douyin's web (#1289); 1 for none. */
    @Volatile var roomGain = 1f
    private var room = 1f // roomGain, a tenth of a second behind
    private var peak = 0f
    private var peakHold = 0
    private var frame = FloatArray(0)

    /** Takes [roomGain] from the playlist [player] is on, each time it loads. */
    fun follow(player: Player) = player.addListener(object : Player.Listener {
        override fun onTimelineChanged(timeline: Timeline, reason: Int) {
            roomGain = liveRoomGain((player.currentManifest as? HlsManifest)?.mediaPlaylist?.tags.orEmpty())
        }
    })

    // Stay in the PCM chain at unity so a settings change needs no sink rebuild.
    override fun onConfigure(inputAudioFormat: AudioFormat): AudioFormat = when (inputAudioFormat.encoding) {
        C.ENCODING_PCM_16BIT, C.ENCODING_PCM_FLOAT -> inputAudioFormat
        else -> AudioFormat.NOT_SET
    }

    override fun queueInput(inputBuffer: ByteBuffer) {
        // Media3 polls with EMPTY_BUFFER, which is also the initial output buffer.
        if (!inputBuffer.hasRemaining()) return

        val gain = targetGain
        val position = inputBuffer.position()
        val limit = inputBuffer.limit()
        var output = replaceOutputBuffer(limit - position)
        if (output === inputBuffer) {
            // Reusing our own previous output cleared its range. Restore it and force a distinct buffer.
            inputBuffer.limit(limit)
            inputBuffer.position(position)
            output = replaceOutputBuffer(inputBuffer.capacity() + 1)
        }
        when {
            roomGain > 1f || room > 1.001f -> raiseRoom(inputBuffer, output, gain)
            abs(gain - 1f) < 0.01f -> output.put(inputBuffer)
            inputAudioFormat.encoding == C.ENCODING_PCM_16BIT -> {
                while (inputBuffer.hasRemaining()) {
                    val sample = inputBuffer.short * (gain / 32768f)
                    output.putShort((softLimit(sample) * 32768f).roundToInt().toShort())
                }
            }
            inputAudioFormat.encoding == C.ENCODING_PCM_FLOAT -> {
                while (inputBuffer.hasRemaining()) output.putFloat(softLimit(inputBuffer.float * gain))
            }
            else -> output.put(inputBuffer)
        }
        output.flip()
    }

    /** The gain can be tenfold: a peak turns whole frames down, as frameGain in internal/media/loudness.go. */
    private fun raiseRoom(input: ByteBuffer, output: ByteBuffer, gain: Float) {
        val rate = inputAudioFormat.sampleRate.toFloat()
        val pcm16 = inputAudioFormat.encoding == C.ENCODING_PCM_16BIT
        if (frame.size != inputAudioFormat.channelCount) frame = FloatArray(inputAudioFormat.channelCount)
        val step = 1f - exp(-1f / (rate * 0.1f))
        val release = exp(-1f / (rate * 0.25f))
        val target = roomGain
        while (input.remaining() >= inputAudioFormat.bytesPerFrame) {
            var loudest = 0f
            for (c in frame.indices) {
                frame[c] = if (pcm16) input.short / 32768f else input.float
                loudest = maxOf(loudest, abs(frame[c]))
            }
            if (loudest >= peak) {
                peak = loudest
                peakHold = (rate * 0.05f).toInt()
            } else if (peakHold > 0) {
                peakHold--
            } else {
                peak *= release
            }
            room += (target - room) * step
            val g = minOf(gain * room, if (peak > 0f) CEILING / peak else Float.MAX_VALUE)
            for (v in frame) {
                val y = softLimit(v * g)
                if (pcm16) output.putShort((y * 32768f).roundToInt().toShort()) else output.putFloat(y)
            }
        }
    }

    // Same -1 dBFS knee and -0.1 dBFS asymptote as internal/media/loudness.go.
    private fun softLimit(sample: Float): Float {
        val knee = 0.98855f - CEILING
        val magnitude = abs(sample)
        if (magnitude <= CEILING) return sample
        val limited = CEILING + knee * tanh((magnitude - CEILING) / knee)
        return if (sample < 0f) -limited else limited
    }

    private companion object {
        const val CEILING = 0.89125f
    }
}

/** The gain the core tells in a live playlist's [tags] (internal/media/live_level.go), up to its most. */
internal fun liveRoomGain(tags: List<String>): Float =
    tags.firstNotNullOfOrNull { it.substringAfter("#EXT-X-MYDOUYIN-GAIN:", "").toFloatOrNull() }
        ?.takeIf { it.isFinite() }?.coerceIn(1f, 11f) ?: 1f
