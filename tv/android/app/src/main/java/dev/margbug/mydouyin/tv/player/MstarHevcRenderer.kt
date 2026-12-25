package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.hardware.display.DisplayManager
import android.media.MediaCodec
import android.media.MediaCrypto
import android.media.MediaFormat
import android.os.Handler
import android.view.Display
import androidx.annotation.OptIn
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.util.UnstableApi
import androidx.media3.decoder.DecoderInputBuffer
import androidx.media3.exoplayer.DecoderReuseEvaluation
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.FormatHolder
import androidx.media3.exoplayer.Renderer
import androidx.media3.exoplayer.audio.AudioRendererEventListener
import androidx.media3.exoplayer.audio.AudioSink
import androidx.media3.exoplayer.mediacodec.ForwardingMediaCodecAdapter
import androidx.media3.exoplayer.mediacodec.MediaCodecAdapter
import androidx.media3.exoplayer.mediacodec.MediaCodecInfo
import androidx.media3.exoplayer.mediacodec.MediaCodecSelector
import androidx.media3.exoplayer.source.MediaSource
import androidx.media3.exoplayer.video.MediaCodecVideoRenderer
import androidx.media3.exoplayer.video.VideoRendererEventListener
import dev.margbug.mydouyin.tv.core.legacyHevcDecoder
import java.nio.ByteBuffer

@OptIn(UnstableApi::class)
internal open class TvRenderersFactory(
    context: Context, private val checkMstar: Boolean, private val hisilicon: Boolean,
) : DefaultRenderersFactory(context) {
    override fun buildAudioRenderers(
        context: Context, extensionRendererMode: Int, mediaCodecSelector: MediaCodecSelector,
        enableDecoderFallback: Boolean, audioSink: AudioSink, eventHandler: Handler,
        eventListener: AudioRendererEventListener, out: ArrayList<Renderer>,
    ) {
        super.buildAudioRenderers(context, extensionRendererMode, mediaCodecSelector,
            enableDecoderFallback, audioSink, eventHandler, eventListener, out)
        out.add(Mp2AudioRenderer(eventHandler, eventListener, audioSink))
    }

    override fun buildVideoRenderers(
        context: Context, extensionRendererMode: Int, mediaCodecSelector: MediaCodecSelector,
        enableDecoderFallback: Boolean, eventHandler: Handler, eventListener: VideoRendererEventListener,
        allowedVideoJoiningTimeMs: Long, out: ArrayList<Renderer>,
    ) {
        if ((!checkMstar && !hisilicon) || extensionRendererMode != EXTENSION_RENDERER_MODE_OFF) {
            return super.buildVideoRenderers(context, extensionRendererMode, mediaCodecSelector,
                enableDecoderFallback, eventHandler, eventListener, allowedVideoJoiningTimeMs, out)
        }
        val codecs = getCodecAdapterFactory()
        val builder = MediaCodecVideoRenderer.Builder(context)
            .setMediaCodecSelector(mediaCodecSelector)
            .setAllowedJoiningTimeMs(allowedVideoJoiningTimeMs)
            .setEnableDecoderFallback(enableDecoderFallback)
            .setEventHandler(eventHandler)
            .setEventListener(eventListener)
            .setMaxDroppedFramesToNotify(MAX_DROPPED_VIDEO_FRAME_COUNT_TO_NOTIFY)
        if (hisilicon) {
            out.add(HisiliconVideoRenderer(builder.setCodecAdapterFactory { EndWatchingAdapter(codecs.createAdapter(it)) }))
            return
        }
        val displays = context.getSystemService(Context.DISPLAY_SERVICE) as? DisplayManager
        val hz = displays?.getDisplay(Display.DEFAULT_DISPLAY)?.refreshRate ?: 0f
        val factory = MstarAdapterFactory(codecs)
        out.add(MstarHevcRenderer(builder.setCodecAdapterFactory(factory), factory, hz))
    }
}

private const val MSTAR_HEVC_DECODER = "OMX.MS.HEVC.Decoder"

/**
 * An MStar TV before Android 7, told by its decoders as its Build.HARDWARE varies. Its video goes on a
 * SurfaceView in every mode. On a TextureView a Letv X3-55 drew 红果's HEVC as coloured stripes (#1422),
 * and a MiTV3 played 1080P H.264 like a slide show, 480 frames dropped (#1559).
 */
internal val legacyMstar: Boolean
    get() = legacyHevcDecoder && hasDecoder { it.startsWith("OMX.MS.", ignoreCase = true) }

internal fun mstarSurfaceRate(name: String, format: Format, hz: Float): Int {
    if (name != MSTAR_HEVC_DECODER || format.sampleMimeType != MimeTypes.VIDEO_H265 ||
        format.drmInitData != null || format.width !in 1..1080 || format.height <= format.width ||
        format.height > 1924 || format.frameRate !in 23.9f..30.1f || hz !in 47f..240f
    ) return 0
    val rate = kotlin.math.round(format.frameRate * 2).toInt()
    return if (rate <= hz + 0.5f) rate else 0
}

@OptIn(UnstableApi::class)
private class MstarHevcRenderer(
    builder: Builder, private val factory: MstarAdapterFactory, private val hz: Float,
) : MediaCodecVideoRenderer(builder) {
    private var boundary = false
    private var reinitialize = false

    override fun onStreamChanged(
        formats: Array<out Format>, startPositionUs: Long, offsetUs: Long, mediaPeriodId: MediaSource.MediaPeriodId,
    ) {
        super.onStreamChanged(formats, startPositionUs, offsetUs, mediaPeriodId)
        boundary = true
    }

    override fun onInputFormatChanged(formatHolder: FormatHolder): DecoderReuseEvaluation? {
        val previous = codec
        val result = super.onInputFormatChanged(formatHolder)
        // A reused codec may receive the original SPS again, even at the same
        // resolution. Let Media3 drain it before the next episode's first input.
        reinitialize = boundary && previous is MstarAdapter && previous === codec
        boundary = false
        return result
    }

    override fun shouldReinitCodec(): Boolean =
        reinitialize || super.shouldReinitCodec()

    override fun getMediaCodecConfiguration(
        codecInfo: MediaCodecInfo, format: Format, crypto: MediaCrypto?, codecOperatingRate: Float,
    ): MediaCodecAdapter.Configuration {
        reinitialize = false
        factory.original = null
        val stock = super.getMediaCodecConfiguration(codecInfo, format, crypto, codecOperatingRate)
        if (configuration.tunneling || crypto != null || stock.surface == null) return stock
        val rate = mstarSurfaceRate(codecInfo.name, format, hz)
        if (rate == 0) return stock
        val data = format.initializationData.singleOrNull() ?: return stock
        val adapted = HevcSurfaceTiming.adapt(data, rate) ?: return stock
        val repeat = HevcSurfaceTiming.Repeat.from(data, adapted) ?: return stock
        val tuned = super.getMediaCodecConfiguration(codecInfo, format, crypto, codecOperatingRate)
        tuned.mediaFormat.setInteger(MediaFormat.KEY_FRAME_RATE, rate)
        tuned.mediaFormat.setByteBuffer("csd-0", ByteBuffer.wrap(adapted))
        factory.original = stock to repeat
        return tuned
    }

    override fun shouldDiscardDecoderInputBuffer(buffer: DecoderInputBuffer): Boolean {
        // A resume can start at 1x and switch to 2x without a new codec.
        // Preserve input spacing even before the seek target. Media3 still
        // suppresses pre-target outputs and discards late pictures normally.
        if (codec is MstarAdapter && buffer.timeUs < lastResetPositionUs) return false
        return super.shouldDiscardDecoderInputBuffer(buffer)
    }

    override fun onQueueInputBuffer(buffer: DecoderInputBuffer) {
        super.onQueueInputBuffer(buffer)
        (codec as? MstarAdapter)?.alignFirstInput(buffer)
    }
}

@OptIn(UnstableApi::class)
private class MstarAdapterFactory(private val delegate: MediaCodecAdapter.Factory) : MediaCodecAdapter.Factory {
    var original: Pair<MediaCodecAdapter.Configuration, HevcSurfaceTiming.Repeat>? = null

    override fun createAdapter(configuration: MediaCodecAdapter.Configuration): MediaCodecAdapter {
        val (stock, repeat) = original ?: return delegate.createAdapter(configuration)
        original = null
        return try {
            MstarAdapter(delegate.createAdapter(configuration), repeat)
        } catch (_: Exception) {
            // Retry the same hardware codec before Media3 tries a different decoder.
            delegate.createAdapter(stock)
        }
    }
}

@OptIn(UnstableApi::class)
internal class MstarAdapter(delegate: MediaCodecAdapter, private val repeat: HevcSurfaceTiming.Repeat) :
    ForwardingMediaCodecAdapter(delegate) {
    private val clock = CodecTimebase()
    private var first = true

    fun alignFirstInput(buffer: DecoderInputBuffer) {
        if (!first) return
        first = false
        if (buffer.isKeyFrame && !buffer.isEncrypted) buffer.data?.let { repeat.align(it) }
    }

    override fun queueInputBuffer(index: Int, offset: Int, size: Int, presentationTimeUs: Long, flags: Int) {
        val time = if (size > 0 && flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG == 0)
            clock.encode(presentationTimeUs) else presentationTimeUs
        super.queueInputBuffer(index, offset, size, time, flags)
    }

    override fun flush() {
        super.flush()
        clock.reset()
        first = true
    }

    override fun dequeueOutputBufferIndex(info: MediaCodec.BufferInfo): Int {
        val result = super.dequeueOutputBufferIndex(info)
        if (result >= 0 && info.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG == 0 &&
            (info.size > 0 || info.flags and MediaCodec.BUFFER_FLAG_END_OF_STREAM == 0)
        ) info.presentationTimeUs = clock.restore(info.presentationTimeUs)
        return result
    }
}

/**
 * Some legacy HEVC decoders pace their *output* from the spacing between
 * compressed sample timestamps. Omitting pre-roll pictures makes that
 * spacing larger. Use a denser time base only inside this synchronous codec.
 * Media3 still receives the original microsecond PTS, including for B frames.
 * No allocation per picture. The ring is much larger than the in-flight set.
 */
internal class CodecTimebase {
    private val original = LongArray(128)
    private val keys = LongArray(original.size) { Long.MIN_VALUE }
    private var next = 0

    fun encode(ptsUs: Long): Long {
        var key = ptsUs shr 1
        // Adjacent timestamps can round to the same codec timestamp.
        while (keys.indexOf(key) >= 0) key++
        original[next] = ptsUs
        keys[next] = key
        next = (next + 1) % keys.size
        return key
    }

    fun restore(key: Long): Long {
        val i = keys.indexOf(key)
        if (i < 0) return key shl 1
        keys[i] = Long.MIN_VALUE
        return original[i]
    }

    fun reset() {
        keys.fill(Long.MIN_VALUE)
        next = 0
    }
}
