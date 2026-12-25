package dev.margbug.mydouyin.tv.player

import android.media.MediaCodecList
import androidx.annotation.OptIn
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.DecoderReuseEvaluation
import androidx.media3.exoplayer.analytics.AnalyticsListener
import androidx.media3.exoplayer.mediacodec.MediaCodecSelector

/** Whether the device has a decoder whose name [matches]. */
internal fun hasDecoder(matches: (String) -> Boolean): Boolean =
    MediaCodecList(MediaCodecList.ALL_CODECS).codecInfos.any { !it.isEncoder && matches(it.name) }

/**
 * Whether the device's [decoderName] decodes [mimeType] at [width]×[height] exactly as given, the
 * height being the height, or null when the platform does not say.
 *
 * Media3 asks the same question but, when a decoder refuses a portrait size, accepts it if the
 * decoder takes the size on its side (MediaCodecInfo's rotated-resolution workaround). A Sony
 * BRAVIA (MT5891, Android 9) has `OMX.MTK.VIDEO.DECODER.AVC` take 1920×1080 but not 1080×1920,
 * so Media3 handed it Douyin's 1080×1920 1080P stream, which it drew as two side-by-side halves
 * without failing (#1030).
 */
internal fun decoderTakesSize(decoderName: String, mimeType: String, width: Int, height: Int): Boolean? {
    val info = MediaCodecList(MediaCodecList.ALL_CODECS).codecInfos
        .firstOrNull { !it.isEncoder && it.name == decoderName } ?: return null
    val video = runCatching { info.getCapabilitiesForType(mimeType) }.getOrNull()?.videoCapabilities ?: return null
    return video.isSizeSupported(width, height)
}

/**
 * The HEVC decoders Media3 can use here, hardware or software; null when the platform cannot say. Some
 * Chromebooks list none: Media3 then drops an HEVC title's picture without an error and plays its sound
 * over black (#1431, #1088).
 */
@OptIn(UnstableApi::class)
internal fun hevcDecoders(): List<String>? = runCatching {
    MediaCodecSelector.DEFAULT.getDecoderInfos(MimeTypes.VIDEO_H265, false, false).map { it.name }
}.getOrNull()

/**
 * Whether [decoderName] is an old MediaTek TV OMX H.264 decoder on a portrait frame it lays out at the
 * wrong stride. Such a decoder's media_codecs.xml declares 1920×1920 or 4096×2160, so it says yes to
 * isSizeSupported(1080, 1920), yet a portrait frame 1080 wide or more than 1280 high comes out as two
 * side-by-side halves without an error: 0.4.4's size check never fired on the BRAVIA (#1030). Phones
 * carry the same decoder names and draw such frames fine, and newer TVs decode on Codec2 `c2.mtk.*`,
 * so only a TV's `OMX.MTK.VIDEO.DECODER.AVC` counts. Its HEVC sibling plays Douyin's portrait 4K
 * whole on the same set, so it is left alone.
 */
internal fun mtkTvPortraitStrideDefect(decoderName: String, width: Int, height: Int, isTv: Boolean): Boolean =
    isTv && decoderName.equals(MTK_TV_AVC_DECODER, ignoreCase = true) &&
        height > width && (height > 1280 || width >= 1080)

private const val MTK_TV_AVC_DECODER = "OMX.MTK.VIDEO.DECODER.AVC"

/**
 * Reports each video format a player's decoder would garble at its size to [onUnsupported], with
 * why: the platform declares the size on neither side, or [mtkTvPortraitStrideDefect] (#1030).
 */
@OptIn(UnstableApi::class)
internal class DecoderSizeWatch(
    private val isTv: Boolean,
    private val onUnsupported: (decoderName: String, format: Format, reason: String) -> Unit,
) : AnalyticsListener {
    private var decoderName: String? = null

    override fun onVideoDecoderInitialized(eventTime: AnalyticsListener.EventTime, decoderName: String, initializedTimestampMs: Long, initializationDurationMs: Long) {
        this.decoderName = decoderName
    }

    override fun onVideoInputFormatChanged(eventTime: AnalyticsListener.EventTime, format: Format, decoderReuseEvaluation: DecoderReuseEvaluation?) {
        // The first format of a codec arrives after its onVideoDecoderInitialized; a reused codec names itself.
        val decoder = decoderReuseEvaluation?.decoderName ?: decoderName ?: return
        val mime = format.sampleMimeType ?: return
        if (format.width <= 0 || format.height <= 0) return
        val declared = decoderTakesSize(decoder, mime, format.width, format.height)
        val reason = when {
            // Old boxes declare only landscape sizes: rk3128's `OMX.rk.video_decoder.avc` refuses 720×1280 yet
            // decodes it whole (#1150), so a portrait size counts as beyond the decoder only on both sides.
            declared == false && decoderTakesSize(decoder, mime, format.height, format.width) == false -> "isSizeSupported=false"
            mtkTvPortraitStrideDefect(decoder, format.width, format.height, isTv) -> "mtk_tv_portrait_stride isSizeSupported=$declared"
            else -> return
        }
        onUnsupported(decoder, format, reason)
    }
}

/**
 * [delegate]'s decoders with the software ones (`OMX.google.*`, `c2.android.*`) ahead of the
 * hardware ones for video, for a stream the hardware decoder garbles: it keeps the quality, where
 * stepping down would lose it (#1030). Audio and secure video keep their order.
 */
@OptIn(UnstableApi::class)
internal fun softwareFirstVideoCodecSelector(delegate: MediaCodecSelector) = MediaCodecSelector { mime, secure, tunneling ->
    val codecs = delegate.getDecoderInfos(mime, secure, tunneling)
    if (!MimeTypes.isVideo(mime) || secure) codecs else codecs.sortedBy { !it.softwareOnly }
}

/**
 * Whether a software video decoder keeps up (#1030): over a [WINDOW_MS] of playback, it falls behind
 * when it drops at least [MIN_DROPPED] frames and more than it shows. Two such windows in a row are a slide
 * show: then the title steps down to hardware at a lower quality instead. One alone may be a single hiccup,
 * as Media3 catches up by skipping to the next keyframe and counts every frame on the way as dropped (#1546).
 * It says so once per player.
 */
internal class SoftwareDecodeLag {
    private var sinceMs = -1L
    private var rendered = 0
    private var dropped = 0
    private var behind = false
    private var said = false

    fun reset() {
        sinceMs = -1L
        behind = false
        said = false
    }

    /** The frames dropped and shown in the second window in a row that fell behind, or null. */
    fun observe(nowMs: Long, renderedCount: Int, droppedCount: Int): Pair<Int, Int>? {
        if (said) return null
        if (sinceMs < 0 || renderedCount < rendered || droppedCount < dropped) {
            sinceMs = nowMs
            rendered = renderedCount
            dropped = droppedCount
            return null
        }
        if (nowMs - sinceMs < WINDOW_MS) return null
        val d = droppedCount - dropped
        val r = renderedCount - rendered
        sinceMs = nowMs
        rendered = renderedCount
        dropped = droppedCount
        val wasBehind = behind
        behind = d >= MIN_DROPPED && d > r
        if (!behind || !wasBehind) return null
        said = true
        return d to r
    }

    companion object {
        const val WINDOW_MS = 6_000L
        const val MIN_DROPPED = 30
    }
}
