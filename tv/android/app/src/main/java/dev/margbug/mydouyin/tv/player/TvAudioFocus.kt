package dev.margbug.mydouyin.tv.player

import android.os.SystemClock
import androidx.annotation.OptIn
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer

/**
 * Keeps [player] playing on a TV whose system will not share audio focus (#1490). Such a system refuses
 * every request, or takes the focus back as the sound starts. Media3 answers both by pausing, without an
 * error, each time play is pressed. Focus lost before [SETTLE_MS] of playing therefore counts as never
 * given: the player stops asking and plays on. Focus lost later went to another app and pauses as before.
 *
 * Only while [onTv]: a phone in a call is refused focus too, and has to stay quiet. A box that passes for a
 * touch device becomes a TV with the first remote key (#489), so it is asked each time.
 */
@OptIn(UnstableApi::class)
internal class TvAudioFocus(
    private val player: ExoPlayer,
    private val onTv: () -> Boolean,
    private val clockMs: () -> Long = SystemClock::uptimeMillis,
    private val onGivenUp: () -> Unit = {},
) : Player.Listener {
    /** Media3 also names focus as the reason when the user pauses without holding it. */
    private var playAsked = player.playWhenReady
    private var playingSinceMs: Long? = null

    override fun onIsPlayingChanged(playing: Boolean) {
        if (playing && playingSinceMs == null) playingSinceMs = clockMs()
    }

    override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
        val asked = playAsked
        playAsked = playWhenReady
        if (playWhenReady) {
            if (!asked) playingSinceMs = null
            return
        }
        val settled = playingSinceMs?.let { clockMs() - it >= SETTLE_MS } == true
        if (asked && !settled && reason == Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_FOCUS_LOSS && onTv()) playWithoutFocus()
    }

    /** The system holds the sound back "for a moment", which need not end: the picture stands still though play is on. */
    val heldBack: Boolean
        get() = player.playbackSuppressionReason == Player.PLAYBACK_SUPPRESSION_REASON_TRANSIENT_AUDIO_FOCUS_LOSS && onTv()

    /** Play was pressed, which outranks being [heldBack]. */
    fun playPressed() {
        if (heldBack) playWithoutFocus()
    }

    private fun playWithoutFocus() {
        onGivenUp()
        player.setAudioAttributes(player.audioAttributes, false)
        player.playWhenReady = true
    }

    companion object {
        const val SETTLE_MS = 3_000L
    }
}
