package dev.margbug.mydouyin.tv.player

import android.app.ActivityManager
import android.content.Context
import android.os.Build
import androidx.annotation.OptIn
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.analytics.AnalyticsListener
import dev.margbug.mydouyin.tv.BuildConfig
import dev.margbug.mydouyin.tv.core.CoreRuntime
import dev.margbug.mydouyin.tv.core.runningAbi
import dev.margbug.mydouyin.tv.core.NativeCrash
import dev.margbug.mydouyin.tv.core.PlaySession
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** Main-thread snapshot. Keep the last item after closing playback, without retaining its URLs or headers. */
@OptIn(UnstableApi::class)
internal class PlaybackDiagnostics(private val currentSession: () -> PlaySession?) : AnalyticsListener {
    private var sessionId: String? = null
    private var summary = "暂无播放记录"
    private var videoDecoder = "—"
    private var audioDecoder = "—"
    /** The view the video is drawn on: an old decoder can garble one and not the other (#734, #1422). */
    var videoOutput = "—"
    private var resolution = "—"
    private var dropped = 0L
    private var buffer = "—"
    /** Why a video stands still without an error (#1490): what was asked of the player, and what holds it back. */
    private var playState = "—"
    private var playReason = Player.PLAY_WHEN_READY_CHANGE_REASON_USER_REQUEST
    private var audioFocus = "—"
    private val events = ArrayDeque<String>()

    override fun onMediaItemTransition(eventTime: AnalyticsListener.EventTime, mediaItem: MediaItem?, reason: Int) {
        if (mediaItem == null) return
        val s = currentSession() ?: return
        if (sessionId == s.sessionId) return
        sessionId = s.sessionId
        val quality = s.qualities.firstOrNull { it.active }?.label ?: "自动"
        summary = "mode=${s.source.id}  id=${safeText(s.id)}\n" +
            "streamType=${s.streamType.ifBlank { s.streamKind.name }}  quality=${safeText(quality)}  isLive=${s.isLive}"
        // Keep the decoder names: Media3 reuses a codec for the next item without reporting it again.
        // A new player starts them over in [attach].
        resolution = "—"
        dropped = 0L
        buffer = "—"
        playState = "—"
    }

    /** [managesFocus]: whether [player] asks the system for audio focus. */
    fun attach(player: ExoPlayer, managesFocus: Boolean) {
        videoDecoder = "—"
        audioDecoder = "—"
        audioFocus = if (managesFocus) "—" else FOCUS_GIVEN_UP
        player.addAnalyticsListener(this)
    }

    override fun onPlayWhenReadyChanged(eventTime: AnalyticsListener.EventTime, playWhenReady: Boolean, reason: Int) {
        playReason = reason
        if (playWhenReady) return
        when (reason) {
            Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_FOCUS_LOSS -> {
                if (audioFocus != FOCUS_GIVEN_UP) audioFocus = "被拒绝或收走"
                record("paused_by audio_focus_loss")
            }
            Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_BECOMING_NOISY -> record("paused_by audio_becoming_noisy")
        }
    }

    override fun onPlaybackSuppressionReasonChanged(eventTime: AnalyticsListener.EventTime, playbackSuppressionReason: Int) {
        if (playbackSuppressionReason == Player.PLAYBACK_SUPPRESSION_REASON_NONE) return
        if (playbackSuppressionReason == Player.PLAYBACK_SUPPRESSION_REASON_TRANSIENT_AUDIO_FOCUS_LOSS) audioFocus = "被暂时收走"
        record("held_by ${suppressionName(playbackSuppressionReason)}")
    }

    override fun onIsPlayingChanged(eventTime: AnalyticsListener.EventTime, isPlaying: Boolean) {
        if (isPlaying && audioFocus != FOCUS_GIVEN_UP) audioFocus = "已取得"
    }

    /** This TV's system does not share audio focus: the player plays without it ([TvAudioFocus]). */
    fun onFocusGivenUp() {
        audioFocus = FOCUS_GIVEN_UP
        record("audio_focus_given_up")
    }

    override fun onVideoDecoderInitialized(eventTime: AnalyticsListener.EventTime, decoderName: String, initializedTimestampMs: Long, initializationDurationMs: Long) {
        videoDecoder = decoderName
    }

    override fun onAudioDecoderInitialized(eventTime: AnalyticsListener.EventTime, decoderName: String, initializedTimestampMs: Long, initializationDurationMs: Long) {
        audioDecoder = decoderName
    }

    override fun onVideoSizeChanged(eventTime: AnalyticsListener.EventTime, videoSize: VideoSize) {
        if (videoSize.width > 0 && videoSize.height > 0) {
            resolution = "${videoSize.width}×${videoSize.height}  pixelWidthHeightRatio=${videoSize.pixelWidthHeightRatio}"
        }
    }

    override fun onDroppedVideoFrames(eventTime: AnalyticsListener.EventTime, droppedFrames: Int, elapsedMs: Long) {
        dropped += droppedFrames
    }

    fun sample(player: Player) {
        val state = when (player.playbackState) {
            Player.STATE_BUFFERING -> "缓冲中"
            Player.STATE_ENDED -> "已结束"
            Player.STATE_READY -> if (player.isPlaying) "播放中" else "暂停"
            else -> "空闲"
        }
        buffer = "$state  ${(player.bufferedPosition - player.currentPosition).coerceAtLeast(0)} ms"
        playState = "playbackState=${stateName(player.playbackState)}  playWhenReady=${player.playWhenReady} (${reasonName(playReason)})  " +
            "suppressionReason=${suppressionName(player.playbackSuppressionReason)}"
    }

    private fun stateName(state: Int): String = when (state) {
        Player.STATE_IDLE -> "IDLE"
        Player.STATE_BUFFERING -> "BUFFERING"
        Player.STATE_READY -> "READY"
        Player.STATE_ENDED -> "ENDED"
        else -> state.toString()
    }

    private fun reasonName(reason: Int): String = when (reason) {
        Player.PLAY_WHEN_READY_CHANGE_REASON_USER_REQUEST -> "USER_REQUEST"
        Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_FOCUS_LOSS -> "AUDIO_FOCUS_LOSS"
        Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_BECOMING_NOISY -> "AUDIO_BECOMING_NOISY"
        Player.PLAY_WHEN_READY_CHANGE_REASON_END_OF_MEDIA_ITEM -> "END_OF_MEDIA_ITEM"
        else -> reason.toString()
    }

    private fun suppressionName(reason: Int): String = when (reason) {
        Player.PLAYBACK_SUPPRESSION_REASON_NONE -> "NONE"
        Player.PLAYBACK_SUPPRESSION_REASON_TRANSIENT_AUDIO_FOCUS_LOSS -> "TRANSIENT_AUDIO_FOCUS_LOSS"
        else -> reason.toString()
    }

    /** Live errors name their room: by the time of a report the last play is often another video (#1451). */
    fun record(error: PlaybackException) = record(
        formatPlaybackErrorRecord(error) + currentSession()?.takeIf { it.isLive }?.let { "  [直播 ${it.source.id} ${it.id}]" }.orEmpty(),
    )

    private fun formatPlaybackErrorRecord(error: PlaybackException): String = buildString {
        append("${error.errorCodeName} (${error.errorCode})")
        var cause = error.cause ?: return@buildString
        val seen = mutableListOf<Throwable>(error)
        val whitespace = Regex("""[\s\p{Z}\u0085]+""")
        repeat(3) { depth ->
            if (seen.any { it === cause }) return@buildString
            seen += cause
            append(if (depth == 0) ": " else " <- ")
            append(cause.javaClass.simpleName.ifEmpty { cause.javaClass.name })
            val message = cause.message.orEmpty().replace(whitespace, " ").trim()
            if (message.isNotEmpty()) append(": ${safeText(message).take(100)}")
            cause = cause.cause ?: return@buildString
        }
    }

    @Synchronized
    fun record(code: String) {
        if (events.size == LOCAL_MAX_EVENTS) events.removeFirst()
        val time = SimpleDateFormat("MM-dd HH:mm:ss", Locale.ROOT).format(Date())
        events.addLast("$time  ${safeText(code)}")
    }

    @Synchronized
    fun report(context: Context, extraEvents: List<String> = emptyList()): String = buildString {
        val am = context.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
        appendLine("MyDouyin ${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})")
        appendLine("设备  ${Build.MANUFACTURER} ${Build.MODEL}")
        appendLine("BOARD=${Build.BOARD}  HARDWARE=${Build.HARDWARE}")
        appendLine("ABI  ${runningAbi(context).orEmpty()}")
        appendLine("支持的 ABI  ${Build.SUPPORTED_ABIS.joinToString()}")
        appendLine("Android ${Build.VERSION.RELEASE}  SDK=${Build.VERSION.SDK_INT}  lowRamDevice=${am?.isLowRamDevice}")
        appendLine("\n最近播放")
        appendLine(summary)
        appendLine("视频解码器  $videoDecoder")
        appendLine("视频输出  $videoOutput")
        appendLine("音频解码器  $audioDecoder")
        appendLine("本机 HEVC 解码器  ${hevcDecoders()?.joinToString()?.ifEmpty { "无" } ?: "未知"}")
        appendLine("分辨率  $resolution")
        appendLine("累计掉帧  $dropped")
        appendLine("缓冲  $buffer")
        appendLine("播放状态  $playState")
        appendLine("音频焦点  $audioFocus")
        appendLine("\n最近错误与恢复")
        val merged = LinkedHashSet<String>(events.size + extraEvents.size)
        merged.addAll(events)
        extraEvents.map { safeText(it) }.filter { it.isNotBlank() }.forEach { merged.add(it) }
        append(merged.toList().takeLast(MAX_MERGED_EVENTS).joinToString("\n").ifEmpty { "暂无" })
    }

    suspend fun nativeSummary(context: Context): String = withContext(Dispatchers.IO) {
        val dir = CoreRuntime.dataDir(context)
        // Six lines lost a refused comment or login behind the core's next few logs (#864).
        val stderr = NativeCrash.tail(dir.resolve(NativeCrash.STDERR_LOG), STDERR_LINES).ifEmpty {
            NativeCrash.tail(dir.resolve(NativeCrash.STDERR_PREV), STDERR_LINES)
        }
        val lines = stderr + NativeCrash.readCrashBuffer().take(10)
        if (lines.isEmpty()) "" else lines.joinToString("\n", prefix = "\n\n内核 stderr / 崩溃摘要\n") { safeText(it) }
    }

    private fun safeText(value: String): String = value
        .replace(Regex("""(?i)\b(?:https?|wss?)://\S+"""), "[链接已隐藏]")
        .replace(Regex("""(?i)(authorization|cookie|token|sessionid|password|secret|bearer)\b.*"""), "[已隐藏]")
        .take(240)

    private companion object {
        const val STDERR_LINES = 40
        const val LOCAL_MAX_EVENTS = 10
        const val MAX_MERGED_EVENTS = 25
        const val FOCUS_GIVEN_UP = "系统不给，已不再申请"
    }
}

/** Require sustained playback with an audio track and no video output. A seek or pause starts a new window. */
internal class VodFreezeTracker {
    private var lastPosition = -1L
    private var lastFrames = -1
    private var sinceMs = 0L

    fun observe(nowMs: Long, positionMs: Long, frames: Int?): Boolean {
        if (frames == null || frames != lastFrames || positionMs - lastPosition !in 1..4_000L) sinceMs = nowMs
        lastFrames = frames ?: -1
        lastPosition = positionMs
        return frames != null && nowMs - sinceMs >= 8_000L
    }
}

/**
 * Require [STALL_MS] of buffering while playing with [MIN_BUFFERED_MS] already loaded ahead. The
 * network is keeping up, so the renderers are what never become ready (#735).
 */
internal class VodStallTracker {
    private var sinceMs = -1L

    fun observe(nowMs: Long, bufferingWhilePlaying: Boolean, bufferedAheadMs: Long): Boolean {
        if (!bufferingWhilePlaying || bufferedAheadMs < MIN_BUFFERED_MS) {
            sinceMs = -1L
            return false
        }
        if (sinceMs < 0) sinceMs = nowMs
        return nowMs - sinceMs >= STALL_MS
    }

    companion object {
        const val MIN_BUFFERED_MS = 5_000L
        const val STALL_MS = 8_000L
    }
}
