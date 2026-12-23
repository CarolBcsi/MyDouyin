package dev.margbug.mydouyin.tv

import android.content.res.Configuration
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.player.shouldShowTouchStatusBarScrim
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.LongPhase
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.OpenAction
import dev.margbug.mydouyin.tv.remote.ReaderOverlay
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteMachine
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.ShortPhase
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.remote.openActionFor
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** Pure unit tests for touch landscape immersive system-bar visibility rules (#568). */
class TouchImmersiveSystemBarsTest {

    private val allPlayerStates: List<RemoteState> = buildList {
        // Long video player (Bilibili video, TVBox, YouTube, Renren, Dongpian, plugins) across every phase.
        listOf(
            LongPhase.Playing,
            LongPhase.SeekPreview(10, RemoteKey.RIGHT),
            LongPhase.BottomDrawer,
            LongPhase.ChannelList,
        ).forEach { phase ->
            add(RemoteState.LongPlayer(live = false, returnTo = RemoteState.BrowseContent, phase = phase))
            add(RemoteState.LongPlayer(live = true, returnTo = RemoteState.BrowseContent, phase = phase))
        }
        // Short feed player (Douyin, Hongguo, TikTok, vertical videos) across every phase.
        ShortPhase.entries.forEach { phase ->
            add(RemoteState.ShortFeed(returnTo = RemoteState.BrowseContent, phase = phase))
        }
        // Modals floating above a player (e.g. sleep timer) keep the player's immersive state.
        add(RemoteState.Modal(ModalKind.SLEEP_TIMER, RemoteState.LongPlayer(live = false, returnTo = RemoteState.BrowseContent)))
        add(RemoteState.Modal(ModalKind.SLEEP_TIMER, RemoteState.LongPlayer(live = true, returnTo = RemoteState.BrowseContent)))
        add(RemoteState.Modal(ModalKind.SLEEP_TIMER, RemoteState.ShortFeed(returnTo = RemoteState.BrowseContent)))
    }

    private val allNonPlayerStates: List<RemoteState> = buildList {
        add(RemoteState.BrowseRail)
        add(RemoteState.BrowseContent)
        add(RemoteState.ModePicker(RemoteState.BrowseContent))
        add(RemoteState.ModePicker(RemoteState.BrowseRail))
        add(RemoteState.DetailSheet)
        add(RemoteState.CreatorSheet)
        ReaderOverlay.entries.forEach { overlay ->
            add(RemoteState.Reader(returnTo = RemoteState.BrowseContent, overlay = overlay))
        }
        ModalKind.entries.forEach { kind ->
            add(RemoteState.Modal(kind, RemoteState.BrowseContent))
            add(RemoteState.Modal(kind, RemoteState.DetailSheet))
        }
    }

    @Test
    fun hidesSystemBarsOnlyForTouchLandscapePlayback() {
        for (state in allPlayerStates) {
            assertTrue("expected player state: $state", isPlayerRemoteState(state))
            assertTrue(
                "touch landscape should hide system bars for $state",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = state),
            )
            assertFalse(
                "touch portrait must keep system bars visible for $state",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_PORTRAIT, remote = state),
            )
            assertFalse(
                "undefined orientation must keep system bars visible for $state",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_UNDEFINED, remote = state),
            )
            assertFalse(
                "TV mode must stay untouched in landscape for $state",
                shouldHideTouchSystemBars(isTv = true, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = state),
            )
            assertFalse(
                "TV mode must stay untouched in portrait for $state",
                shouldHideTouchSystemBars(isTv = true, orientation = Configuration.ORIENTATION_PORTRAIT, remote = state),
            )
        }
    }

    @Test
    fun keepsSystemBarsVisibleForAllNonPlayerScreensEvenInLandscape() {
        for (state in allNonPlayerStates) {
            assertFalse("expected non-player state: $state", isPlayerRemoteState(state))
            assertFalse(
                "touch landscape browse/detail/reader must keep system bars visible for $state",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = state),
            )
            assertFalse(
                "touch portrait must keep system bars visible for $state",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_PORTRAIT, remote = state),
            )
            assertFalse(
                "TV mode must stay untouched for $state",
                shouldHideTouchSystemBars(isTv = true, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = state),
            )
        }
    }

    @Test
    fun platformCardsEnterAndExitLandscapeImmersiveCleanly() {
        val playbackCards = listOf(
            // Bilibili video & live (issue #568 primary reporter flows)
            MediaCard(source = Mode.BILI, id = "BV1xx411c7mD"),
            MediaCard(source = Mode.BILI, id = "live:22637261", isLive = true),
            // LiveHub, TVBox live & VOD, YouTube, Renren, Hongguo, Douyin video & live
            MediaCard(source = Mode.LIVE, id = "huya:123", isLive = true),
            MediaCard(source = Mode.TVBOX, id = "cctv1", isLive = true),
            MediaCard(source = Mode.TVBOX, id = "movie-1"),
            MediaCard(source = Mode.YOUTUBE, id = "dQw4w9WgXcQ"),
            MediaCard(source = Mode.RENREN, id = "drama-1"),
            MediaCard(source = Mode.HONGGUO, id = "hg-1", isVertical = true),
            MediaCard(source = Mode.DOUYIN, id = "dy-1", isVertical = true),
            MediaCard(source = Mode.DOUYIN, id = "dy-live-1", isLive = true),
        )

        for (card in playbackCards) {
            val entered: RemoteState = when (openActionFor(card)) {
                OpenAction.LONG_PLAYER -> RemoteMachine.onIntent(RemoteState.BrowseContent, UiIntent.PlayLong(live = false)).state
                OpenAction.LIVE_PLAYER -> RemoteMachine.onIntent(RemoteState.BrowseContent, UiIntent.PlayLong(live = true)).state
                OpenAction.SHORT_FEED -> RemoteMachine.onIntent(RemoteState.BrowseContent, UiIntent.PlayShort).state
                OpenAction.DETAIL -> {
                    val detail = RemoteMachine.onIntent(RemoteState.BrowseContent, UiIntent.OpenDetail).state
                    assertFalse(
                        "detail screen for ${card.source}/${card.id} keeps system bars visible",
                        shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = detail),
                    )
                    RemoteMachine.onIntent(detail, UiIntent.PlayLong(live = card.isLive)).state
                }
                OpenAction.CREATOR, OpenAction.FOLDER, OpenAction.DYNAMIC_POST -> error("unexpected non-playable action for $card")
            }

            assertTrue(
                "landscape playback for ${card.source}/${card.id} must hide system bars",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = entered),
            )
            assertFalse(
                "portrait playback for ${card.source}/${card.id} must keep system bars visible",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_PORTRAIT, remote = entered),
            )

            // Leaving playback via Back restores system bars immediately, even while still in landscape.
            val exited = RemoteMachine.onKey(entered, KeyInput(RemoteKey.BACK, KeyPhase.DOWN)).state
            assertFalse(
                "exiting playback for ${card.source}/${card.id} must restore system bars",
                shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = exited),
            )
        }
    }

    @Test
    fun leavingPlayerViaDetailOrModePickerRestoresSystemBarsInLandscape() {
        val biliVideo = RemoteState.LongPlayer(live = false, returnTo = RemoteState.BrowseContent)
        val biliLive = RemoteState.LongPlayer(live = true, returnTo = RemoteState.BrowseContent)
        val shortFeed = RemoteState.ShortFeed(returnTo = RemoteState.BrowseContent)

        listOf(biliVideo, biliLive, shortFeed).forEach { playing ->
            assertTrue(shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = playing))

            val toDetail = RemoteMachine.onIntent(playing, UiIntent.OpenDetail).state
            assertEquals(RemoteState.DetailSheet, toDetail)
            assertFalse(shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = toDetail))

            val toModePicker = RemoteMachine.onIntent(playing, UiIntent.OpenModePicker).state
            assertFalse(shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = toModePicker))

            val closed = RemoteMachine.onIntent(playing, UiIntent.ClosePlayer).state
            assertFalse(shouldHideTouchSystemBars(isTv = false, orientation = Configuration.ORIENTATION_LANDSCAPE, remote = closed))
        }
    }

    @Test
    fun statusBarLegibilityScrimShownInPortraitAndOmittedInLandscape() {
        assertTrue(shouldShowTouchStatusBarScrim(landscape = false))
        assertFalse(shouldShowTouchStatusBarScrim(landscape = true))
    }
}
