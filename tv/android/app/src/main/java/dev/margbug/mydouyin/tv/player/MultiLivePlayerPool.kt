package dev.margbug.mydouyin.tv.player

import android.app.ActivityManager
import android.content.Context
import androidx.annotation.OptIn
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.audio.DefaultAudioSink
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** The phone live player's layouts: one room, a main room beside two smaller ones, or four rooms. */
enum class LiveGridMode(val label: String, val rooms: Int) {
    SINGLE("单屏", 1),
    ONE_PLUS_TWO("1+2", 3),
    QUAD_2X2("2×2", 4),
}

/** An extra live room beside the main player: its core session and its own muted ExoPlayer. */
class LiveTile internal constructor(val card: MediaCard) {
    var session: PlaySession? by mutableStateOf(null)
        internal set
    var player: Player? by mutableStateOf(null)
        internal set
    var error: String? by mutableStateOf(null)
        internal set
    internal var job: Job? = null
    internal var retries = 0
}

/**
 * The extra rooms of the phone live grid (iOS `LiveGridLayout`). Room 0 is always the main
 * [PlaybackController]'s stream; this pool owns rooms 1..3. Each extra room plays with
 * `keepLive = true`, so the core keeps the older live sessions pulling beside it, and on its own
 * ExoPlayer that never takes audio focus. One room at a time is heard ([activeIndex]); every
 * extra player and core session is released when the grid goes back to [LiveGridMode.SINGLE] or
 * the screen leaves ([release]).
 */
class MultiLivePlayerPool(
    private val scope: CoroutineScope,
    private val core: () -> CoreClient?,
    /** The request that plays [MediaCard] as a live room (the view model's preferred quality). */
    private val requestFor: (MediaCard) -> PlayRequest,
    /** Builds a muted player for a resolved room; tests pass one that opens nothing. */
    private val playerFor: (CoreClient, PlaySession) -> Player,
    /** The main room's player, whose volume follows [activeIndex] too. */
    private val mainPlayer: () -> Player?,
) {
    var mode by mutableStateOf(LiveGridMode.SINGLE)
        private set
    val tiles = mutableStateListOf<LiveTile>()
    /** 0 = the main room, 1.. = [tiles]: the one whose sound plays. */
    var activeIndex by mutableIntStateOf(0)
        private set

    val capacity: Int get() = mode.rooms - 1
    val canAdd: Boolean get() = mode != LiveGridMode.SINGLE && tiles.size < capacity

    /** Switches layout, filling free slots from [candidates] (rooms other than the main one). */
    fun setMode(next: LiveGridMode, candidates: List<MediaCard>) {
        mode = next
        while (tiles.size > capacity) releaseTile(tiles.removeAt(tiles.lastIndex))
        if (activeIndex > tiles.size) activeIndex = 0
        for (card in candidates) {
            if (!canAdd) break
            addRoom(card)
        }
        applyVolumes()
    }

    /** Adds [card] in a free slot; a room already on screen is not opened twice. */
    fun addRoom(card: MediaCard): Boolean {
        if (!canAdd || shows(card)) return false
        val tile = LiveTile(card)
        tiles += tile
        open(tile)
        return true
    }

    /**
     * Puts [card] in the room that is heard (#1508). One already on screen trades places with it, so
     * no room plays twice. Returns the room the main player, showing [main], has to play now; null
     * when it keeps its own.
     */
    fun pick(card: MediaCard, main: MediaCard?): MediaCard? {
        val target = activeIndex
        val at = if (main != null && main.sameRoom(card)) 0 else tiles.indexOfFirst { it.card.sameRoom(card) } + 1
        val onScreen = at > 0 || (main != null && main.sameRoom(card))
        return when {
            onScreen && at == target -> null
            target == 0 -> {
                if (onScreen && main != null) replace(at, main)
                card
            }
            onScreen && at == 0 -> tiles[target - 1].card.also { replace(target, card) }
            onScreen -> {
                val other = tiles[at - 1]
                tiles[at - 1] = tiles[target - 1]
                tiles[target - 1] = other
                applyVolumes()
                null
            }
            else -> {
                replace(target, card)
                null
            }
        }
    }

    /** Whether [card] plays in one of the extra rooms. */
    fun shows(card: MediaCard): Boolean = tiles.any { it.card.sameRoom(card) }

    private fun MediaCard.sameRoom(other: MediaCard) = source == other.source && id == other.id

    /** Gives extra room [index] over to [card]; the old room's session closes before the new one opens. */
    private fun replace(index: Int, card: MediaCard) {
        val old = tiles[index - 1]
        val tile = LiveTile(card)
        tiles[index - 1] = tile
        open(tile, after = releaseTile(old))
    }

    /** Hears room [index] (0 = main) and mutes the rest. */
    fun focus(index: Int) {
        if (index !in 0..tiles.size) return
        activeIndex = index
        applyVolumes()
    }

    /** Re-applies the volumes, as after the main player is rebuilt (onStart, codec recovery). */
    fun applyVolumes() {
        mainPlayer()?.volume = if (activeIndex == 0) 1f else 0f
        tiles.forEachIndexed { i, t -> t.player?.volume = if (activeIndex == i + 1) 1f else 0f }
    }

    fun retry(tile: LiveTile) {
        if (tile !in tiles) return
        tile.retries = 0
        open(tile)
    }

    fun release() {
        tiles.forEach(::releaseTile)
        tiles.clear()
        activeIndex = 0
        mode = LiveGridMode.SINGLE
        mainPlayer()?.volume = 1f
    }

    private fun open(tile: LiveTile, after: Job? = null) {
        val c = core() ?: run {
            tile.error = "直播间暂不可用"
            return
        }
        tile.job?.cancel()
        tile.error = null
        tile.job = scope.launch {
            after?.join()
            val session = try {
                withContext(Dispatchers.IO) { c.play(requestFor(tile.card).copy(keepLive = true)) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                tile.error = "直播间加载失败"
                return@launch
            }
            if (tile !in tiles) {
                closeSession(c, session.sessionId)
                return@launch
            }
            releasePlayer(tile)
            tile.session = session
            tile.player = playerFor(c, session).also { p ->
                p.addListener(object : Player.Listener {
                    override fun onPlayerError(error: PlaybackException) {
                        if (tile.player === p) onTileError(tile)
                    }
                })
            }
            applyVolumes()
        }
    }

    /**
     * The main room re-resolving without keepLive (reconnect, quality drop) makes the core drop the
     * grid's sessions: a room re-opens itself, keepLive again, before it shows an error.
     */
    private fun onTileError(tile: LiveTile) {
        if (tile !in tiles) return
        val c = core()
        tile.session?.sessionId?.let { id -> if (c != null) closeSession(c, id) }
        tile.session = null
        if (tile.retries++ < MAX_RETRIES) open(tile) else tile.error = "直播间连接中断，点击重试"
    }

    private fun releaseTile(tile: LiveTile): Job? {
        tile.job?.cancel()
        releasePlayer(tile)
        val id = tile.session?.sessionId
        tile.session = null
        val c = core()
        return if (id != null && c != null) closeSession(c, id) else null
    }

    /** The tile lets go of its player first: a release that times out reports an error to it (#1054). */
    private fun releasePlayer(tile: LiveTile) {
        val p = tile.player ?: return
        tile.player = null
        p.release()
    }

    private fun closeSession(c: CoreClient, id: String): Job? {
        if (id.isBlank()) return null
        return scope.launch { runCatching { withContext(Dispatchers.IO) { c.closePlay(id) } } }
    }

    companion object {
        private const val MAX_RETRIES = 2

        /** Several live decoders at once: phones and tablets only, and not on a low-RAM device. */
        fun isSupported(context: Context, isTv: Boolean): Boolean {
            if (isTv) return false
            val am = context.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
            return am?.isLowRamDevice != true
        }

        /** A muted live player that never takes audio focus from the main room. */
        @OptIn(UnstableApi::class)
        fun exoPlayerFor(context: Context): (CoreClient, PlaySession) -> Player = { core, session ->
            val loudness = LoudnessAudioProcessor()
            val renderers = object : DefaultRenderersFactory(context) {
                override fun buildAudioSink(context: Context, enableFloatOutput: Boolean, enablePlaybackParams: Boolean) =
                    DefaultAudioSink.Builder(context).setAudioProcessors(arrayOf(loudness)).build()
            }
            ExoPlayer.Builder(context, renderers)
                .setAudioAttributes(AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_MOVIE).build(), false)
                .waitForSlowCodecRelease(context)
                .build()
                .apply {
                    loudness.follow(this)
                    volume = 0f
                    videoScalingMode = C.VIDEO_SCALING_MODE_SCALE_TO_FIT
                    setMediaSource(buildMediaSource(core, session))
                    playWhenReady = true
                    prepare()
                }
        }
    }
}
