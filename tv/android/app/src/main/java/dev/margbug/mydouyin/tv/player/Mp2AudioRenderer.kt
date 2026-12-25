package dev.margbug.mydouyin.tv.player

import android.os.Handler
import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.util.UnstableApi
import androidx.media3.common.util.Util
import androidx.media3.decoder.CryptoConfig
import androidx.media3.decoder.DecoderException
import androidx.media3.decoder.DecoderInputBuffer
import androidx.media3.decoder.SimpleDecoder
import androidx.media3.decoder.SimpleDecoderOutputBuffer
import androidx.media3.exoplayer.audio.AudioRendererEventListener
import androidx.media3.exoplayer.audio.AudioSink
import androidx.media3.exoplayer.audio.DecoderAudioRenderer
import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.pow
import kotlin.math.roundToInt

/**
 * Plays MPEG Layer II sound, which IPTV channels still carry and most phones have no decoder for: the
 * picture played without any sound (#1535). It stands behind the system's renderer, which keeps every
 * format the device decodes itself.
 */
@OptIn(UnstableApi::class)
internal class Mp2AudioRenderer(
    handler: Handler?, listener: AudioRendererEventListener?, sink: AudioSink,
) : DecoderAudioRenderer<Mp2Decoder>(handler, listener, sink) {
    override fun getName() = "Mp2AudioRenderer"

    override fun supportsFormatInternal(format: Format): Int = when {
        format.sampleMimeType != MimeTypes.AUDIO_MPEG_L2 -> C.FORMAT_UNSUPPORTED_TYPE
        !sinkSupportsFormat(mp2Pcm(format)) -> C.FORMAT_UNSUPPORTED_SUBTYPE
        format.cryptoType != C.CRYPTO_TYPE_NONE -> C.FORMAT_UNSUPPORTED_DRM
        else -> C.FORMAT_HANDLED
    }

    override fun createDecoder(format: Format, cryptoConfig: CryptoConfig?) = Mp2Decoder(mp2Pcm(format))

    override fun getOutputFormat(decoder: Mp2Decoder): Format = decoder.output
}

/** Always stereo: a channel may switch to mono for a programme without the extractor naming a new format. */
@OptIn(UnstableApi::class)
private fun mp2Pcm(format: Format): Format = Util.getPcmFormat(C.ENCODING_PCM_16BIT, 2, format.sampleRate)

@OptIn(UnstableApi::class)
@Suppress("UNCHECKED_CAST") // SimpleDecoder fills the arrays itself
internal class Mp2Decoder(val output: Format) : SimpleDecoder<DecoderInputBuffer, SimpleDecoderOutputBuffer, DecoderException>(
    arrayOfNulls<DecoderInputBuffer>(16) as Array<DecoderInputBuffer>,
    arrayOfNulls<SimpleDecoderOutputBuffer>(16) as Array<SimpleDecoderOutputBuffer>,
) {
    private val frames = Mp2Frames()
    private var packet = ByteArray(0)

    init {
        setInitialInputBufferSize(MAX_FRAME_BYTES)
    }

    override fun getName() = "MyDouyin MP2"

    override fun createInputBuffer() = DecoderInputBuffer(DecoderInputBuffer.BUFFER_REPLACEMENT_MODE_DIRECT)

    override fun createOutputBuffer() = SimpleDecoderOutputBuffer(::releaseOutputBuffer)

    override fun createUnexpectedDecodeException(error: Throwable) = DecoderException("Unexpected decode error", error)

    override fun decode(input: DecoderInputBuffer, output: SimpleDecoderOutputBuffer, reset: Boolean): DecoderException? {
        if (reset) frames.reset()
        val data = checkNotNull(input.data)
        val size = data.remaining()
        if (packet.size < size) packet = ByteArray(size)
        data.get(packet, 0, size)
        var frameCount = 0
        var at = 0
        while (at < size) {
            at += Mp2Header.parse(packet, at, size)?.bytes ?: break
            frameCount++
        }
        // A damaged packet plays as one silent frame, which keeps the sound in step with the picture.
        val pcm = output.init(input.timeUs, maxOf(frameCount, 1) * PCM_FRAME_BYTES).order(ByteOrder.nativeOrder())
        if (frameCount == 0) repeat(PCM_FRAME_BYTES / 4) { pcm.putInt(0) }
        at = 0
        repeat(frameCount) { at += frames.decode(packet, at, size, pcm) }
        pcm.flip()
        return null
    }

    private companion object {
        const val PCM_FRAME_BYTES = Mp2Frames.SAMPLES * 2 * 2
        const val MAX_FRAME_BYTES = 1729 // 384 kbit/s at 32 kHz, padded
    }
}

/** One Layer II frame header (ISO 11172-3 2.4.1.3, and 13818-3 for the half sampling rates). */
internal class Mp2Header private constructor(
    val bytes: Int, val sampleRate: Int, val channels: Int, val hasCrc: Boolean,
    /** The subband from which both channels share their samples; 32 when none does. */
    val bound: Int,
    val allocation: Array<IntArray>,
) {
    companion object {
        private val RATES = intArrayOf(44_100, 48_000, 32_000)
        private val KBITS = intArrayOf(32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384)
        private val KBITS_HALF_RATE = intArrayOf(8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160)

        /** The frame at [at], or null when there is no whole Layer II frame there before [end]. */
        fun parse(data: ByteArray, at: Int, end: Int): Mp2Header? {
            if (end - at < 4) return null
            val b1 = data[at + 1].toInt() and 0xff
            val b2 = data[at + 2].toInt() and 0xff
            val b3 = data[at + 3].toInt() and 0xff
            // Sync and "Layer II"; the bit between them tells MPEG-1 from MPEG-2.
            if (data[at].toInt() and 0xff != 0xff || b1 and 0xf6 != 0xf4) return null
            val halfRate = b1 and 0x08 == 0
            val kbit = (if (halfRate) KBITS_HALF_RATE else KBITS).getOrNull((b2 shr 4) - 1) ?: return null
            val sampleRate = (RATES.getOrNull(b2 shr 2 and 3) ?: return null) shr (if (halfRate) 1 else 0)
            val bytes = 144_000 * kbit / sampleRate + (b2 shr 1 and 1)
            if (bytes > end - at) return null
            val mode = b3 shr 6
            val channels = if (mode == 3) 1 else 2
            val perChannel = kbit / channels
            val allocation = when {
                halfRate -> ALLOCATION_HALF_RATE
                perChannel <= 48 -> if (sampleRate == 32_000) ALLOCATION_D else ALLOCATION_C
                perChannel <= 80 || sampleRate == 48_000 -> ALLOCATION_A
                else -> ALLOCATION_B
            }
            val bound = if (mode == 1) ((b3 shr 4 and 3) + 1) * 4 else 32
            return Mp2Header(bytes, sampleRate, channels, b1 and 1 == 0, bound, allocation)
        }
    }
}

/** Decodes Layer II frames to interleaved 16-bit stereo, carrying the filterbank from one to the next. */
internal class Mp2Frames {
    private val filterbanks = Array(2) { Filterbank() }
    private val levels = Array(2) { IntArray(32) }
    private val shares = Array(2) { IntArray(32) }
    private val scales = Array(2) { Array(32) { FloatArray(3) } }
    private val bands = Array(2) { Array(3) { FloatArray(32) } }
    private val codes = IntArray(3)
    private val pcm = Array(2) { FloatArray(32) }

    private var data = ByteArray(0)
    private var bit = 0
    private var endBit = 0

    fun reset() = filterbanks.forEach { it.reset() }

    /** Writes the [SAMPLES] stereo samples of the frame at [at] to [out] and returns its size in bytes. */
    fun decode(data: ByteArray, at: Int, end: Int, out: ByteBuffer): Int {
        val header = requireNotNull(Mp2Header.parse(data, at, end))
        this.data = data
        bit = (at + if (header.hasCrc) 6 else 4) * 8
        endBit = (at + header.bytes) * 8
        readSideInfo(header)
        for (granule in 0 until 12) {
            readSamples(header, granule / 4)
            for (i in 0 until 3) {
                for (ch in 0 until header.channels) filterbanks[ch].synthesize(bands[ch][i], pcm[ch])
                val right = pcm[header.channels - 1]
                for (j in 0 until 32) {
                    out.putShort(pcm16(pcm[0][j]))
                    out.putShort(pcm16(right[j]))
                }
            }
        }
        return header.bytes
    }

    /** Each subband's quantizer steps (0 for a silent one) and its scale factor in the frame's three parts. */
    private fun readSideInfo(header: Mp2Header) {
        val channels = header.channels
        for (sb in 0 until 32) {
            val row = header.allocation.getOrNull(sb)
            for (ch in 0 until channels) {
                levels[ch][sb] = when {
                    row == null -> 0
                    ch == 1 && sb >= header.bound -> levels[0][sb]
                    else -> row[read(31 - row.size.countLeadingZeroBits())]
                }
            }
        }
        for (sb in header.allocation.indices) for (ch in 0 until channels) {
            if (levels[ch][sb] != 0) shares[ch][sb] = read(2)
        }
        for (sb in header.allocation.indices) for (ch in 0 until channels) {
            if (levels[ch][sb] == 0) continue
            val scale = scales[ch][sb]
            val share = shares[ch][sb]
            scale[0] = SCALE[read(6)]
            scale[1] = if (share == 0 || share == 3) SCALE[read(6)] else scale[0]
            scale[2] = if (share == 0 || share == 1) SCALE[read(6)] else scale[1]
        }
    }

    private fun readSamples(header: Mp2Header, part: Int) {
        for (sb in 0 until 32) for (ch in 0 until header.channels) {
            val steps = levels[ch][sb]
            val shared = ch == 1 && sb >= header.bound
            if (steps != 0 && !shared) readCodes(steps)
            for (i in 0 until 3) {
                bands[ch][i][sb] = if (steps == 0) 0f else (2 * codes[i] + 1 - steps) * scales[ch][sb][part] / steps
            }
        }
    }

    private fun readCodes(steps: Int) {
        // Three samples of 3, 5 or 9 steps are packed in one number.
        val packedBits = when (steps) { 3 -> 5; 5 -> 7; 9 -> 10; else -> 0 }
        if (packedBits == 0) {
            val bits = 32 - steps.countLeadingZeroBits()
            for (i in 0 until 3) codes[i] = read(bits)
            return
        }
        var packed = read(packedBits)
        for (i in 0 until 3) {
            codes[i] = packed % steps
            packed /= steps
        }
    }

    /** The next [count] bits; zeros past the frame's end, which only a damaged frame reaches. */
    private fun read(count: Int): Int {
        var value = 0
        repeat(count) {
            val next = if (bit < endBit) data[bit shr 3].toInt() shr (7 - (bit and 7)) and 1 else 0
            value = value shl 1 or next
            bit++
        }
        return value
    }

    companion object {
        /** Per channel, in every frame. */
        const val SAMPLES = 1152

        private val SCALE = FloatArray(64) { 2.0.pow(1 - it / 3.0).toFloat() }

        private fun pcm16(value: Float): Short = (value * 32768f).roundToInt().coerceIn(-32768, 32767).toShort()
    }
}

/** The polyphase synthesis filterbank of ISO 11172-3 (figure 3-A.2) for one channel. */
private class Filterbank {
    private val v = FloatArray(1024)
    private var start = 0

    fun reset() = v.fill(0f)

    fun synthesize(bands: FloatArray, out: FloatArray) {
        start = (start - 64) and 1023
        for (i in 0 until 64) {
            var sum = 0f
            for (k in 0 until 32) sum += MATRIX[i * 32 + k] * bands[k]
            v[start + i] = sum
        }
        for (j in 0 until 32) {
            var sum = 0f
            for (i in 0 until 8) {
                sum += WINDOW[i * 64 + j] * v[(start + i * 128 + j) and 1023]
                sum += WINDOW[i * 64 + 32 + j] * v[(start + i * 128 + 96 + j) and 1023]
            }
            out[j] = sum
        }
    }

    private companion object {
        val MATRIX = FloatArray(64 * 32) { cos((16 + it / 32) * (2 * (it % 32) + 1) * PI / 64).toFloat() }

        /** Table 3-B.3 in 1/65536ths, up to its middle: the second half mirrors the first. */
        val HALF_WINDOW = intArrayOf(
            0, -1, -1, -1, -1, -1, -1, -2, -2, -2, -2, -3, -3, -4, -4, -5,
            -5, -6, -7, -7, -8, -9, -10, -11, -13, -14, -16, -17, -19, -21, -24, -26,
            -29, -31, -35, -38, -41, -45, -49, -53, -58, -63, -68, -73, -79, -85, -91, -97,
            -104, -111, -117, -125, -132, -139, -147, -154, -161, -169, -176, -183, -190, -196, -202, -208,
            213, 218, 222, 225, 227, 228, 228, 227, 224, 221, 215, 208, 200, 189, 177, 163,
            146, 127, 106, 83, 57, 29, -2, -36, -72, -111, -153, -197, -244, -294, -347, -401,
            -459, -519, -581, -645, -711, -779, -848, -919, -991, -1064, -1137, -1210, -1283, -1356, -1428, -1498,
            -1567, -1634, -1698, -1759, -1817, -1870, -1919, -1962, -2001, -2032, -2057, -2075, -2085, -2087, -2080, -2063,
            2037, 2000, 1952, 1893, 1822, 1739, 1644, 1535, 1414, 1280, 1131, 970, 794, 605, 402, 185,
            -45, -288, -545, -814, -1095, -1388, -1692, -2006, -2330, -2663, -3004, -3351, -3705, -4063, -4425, -4788,
            -5153, -5517, -5879, -6237, -6589, -6935, -7271, -7597, -7910, -8209, -8491, -8755, -8998, -9219, -9416, -9585,
            -9727, -9838, -9916, -9959, -9966, -9935, -9863, -9750, -9592, -9389, -9139, -8840, -8492, -8092, -7640, -7134,
            6574, 5959, 5288, 4561, 3776, 2935, 2037, 1082, 70, -998, -2122, -3300, -4533, -5818, -7154, -8540,
            -9975, -11455, -12980, -14548, -16155, -17799, -19478, -21189, -22929, -24694, -26482, -28289, -30112, -31947, -33791, -35640,
            -37489, -39336, -41176, -43006, -44821, -46617, -48390, -50137, -51853, -53534, -55178, -56778, -58333, -59838, -61289, -62684,
            -64019, -65290, -66494, -67629, -68692, -69679, -70590, -71420, -72169, -72835, -73415, -73908, -74313, -74630, -74856, -74992,
            75038,
        )

        val WINDOW = FloatArray(512) {
            val value = if (it <= 256) HALF_WINDOW[it] else if (it % 64 == 0) HALF_WINDOW[512 - it] else -HALF_WINDOW[512 - it]
            value / 65536f
        }
    }
}

// Tables 3-B.2a to 3-B.2d, and B.1 of ISO 13818-3: for each subband, the quantizer steps its allocation
// bits choose from. A row of 2, 4, 8 or 16 entries is read with 1, 2, 3 or 4 bits.
private val STEPS_2 = intArrayOf(0, 3, 5, 65535)
private val STEPS_3 = intArrayOf(0, 3, 5, 7, 9, 15, 31, 65535)
private val STEPS_4 = intArrayOf(0, 3, 5, 7, 9, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 65535)
private val STEPS_4_LOW_BANDS = intArrayOf(0, 3, 7, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 16383, 32767, 65535)
private val STEPS_4_LOW_RATE = intArrayOf(0, 3, 5, 9, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 16383, 32767)
private val STEPS_3_LOW_RATE = intArrayOf(0, 3, 5, 9, 15, 31, 63, 127)
private val STEPS_4_HALF_RATE = intArrayOf(0, 3, 5, 7, 9, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 16383)
private val STEPS_2_HALF_RATE = intArrayOf(0, 3, 5, 9)

private val ALLOCATION_B = Array(30) {
    when {
        it < 3 -> STEPS_4_LOW_BANDS
        it < 11 -> STEPS_4
        it < 23 -> STEPS_3
        else -> STEPS_2
    }
}
private val ALLOCATION_A = ALLOCATION_B.copyOf(27).requireNoNulls()
private val ALLOCATION_D = Array(12) { if (it < 2) STEPS_4_LOW_RATE else STEPS_3_LOW_RATE }
private val ALLOCATION_C = ALLOCATION_D.copyOf(8).requireNoNulls()
private val ALLOCATION_HALF_RATE = Array(30) {
    when {
        it < 4 -> STEPS_4_HALF_RATE
        it < 11 -> STEPS_3_LOW_RATE
        else -> STEPS_2_HALF_RATE
    }
}
