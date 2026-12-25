package dev.margbug.mydouyin.tv.player

import android.os.Handler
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
 *
 * Elsewhere focus lost that early is asked for again, [ASK_AGAIN_MS] apart, while [canAskAgain]. Every video
 * gives the focus up and asks anew, as Media3 drops it when the player stops, and a Chromebook's Android 13
 * takes it back as the next video starts on its own (#1558). A call refuses each time, so the player stays quiet.
 */
@OptIn(UnstableApi::class)
internal class TvAudioFocus(
    private val player: ExoPlayer,
    private val onTv: () -> Boolean,
    private val clockMs: () -> Long = SystemClock::uptimeMillis,
    private val onGivenUp: () -> Unit = {},
    private val canAskAgain: () -> Boolean = { false },
    private val onAskAgain: () -> Unit = {},
) : Player.Listener {
    /** Media3 also names focus as the reason when the user pauses without holding it. */
    private var playAsked = player.playWhenReady
    private var playingSinceMs: Long? = null
    private val handler = Handler(player.applicationLooper)
    private var asksMade = 0
    private var askingAgain = false
    private val askAgain = Runnable {
        if (player.playWhenReady || !canAskAgain()) return@Runnable
        asksMade++
        onAskAgain()
        askingAgain = true
        player.playWhenReady = true
        askingAgain = false
    }

    override fun onIsPlayingChanged(playing: Boolean) {
        if (playing && playingSinceMs == null) playingSinceMs = clockMs()
    }

    override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
        val asked = playAsked
        playAsked = playWhenReady
        if (playWhenReady) {
            handler.removeCallbacks(askAgain)
            if (!askingAgain) asksMade = 0
            if (!asked) playingSinceMs = null
            return
        }
        val settled = playingSinceMs?.let { clockMs() - it >= SETTLE_MS } == true
        if (!asked || settled || reason != Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_FOCUS_LOSS) return
        if (onTv()) playWithoutFocus()
        else if (asksMade < ASK_AGAIN_MS.size && canAskAgain()) handler.postDelayed(askAgain, ASK_AGAIN_MS[asksMade])
    }

    /** The player was paused or let go for another reason: focus lost before that is no longer asked for. */
    fun stopAsking() = handler.removeCallbacks(askAgain)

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
        val ASK_AGAIN_MS = longArrayOf(300, 1_000, 3_000)
    }
}
