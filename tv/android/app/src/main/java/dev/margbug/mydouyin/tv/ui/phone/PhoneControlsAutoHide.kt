package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import dev.margbug.mydouyin.tv.core.PlaySession
import kotlinx.coroutines.delay

/** 自动隐藏控制栏 (#1118): as the desktop's 沉浸播放, controls left alone this long go. */
internal const val CONTROLS_HIDE_AFTER_MS = 2_500L

/**
 * Whether [session]'s controls hide by themselves with 自动隐藏控制栏 [on]: only where a tap brings them back
 * ([tapOnlyShowsControls] for a video with likes). Live keeps its comment box, so its stay.
 */
internal fun autoHidesControls(on: Boolean, session: PlaySession?): Boolean =
    on && session != null && !session.isLive

/**
 * Whether a tap brings [hidden] controls back rather than pause: a video with likes, as Douyin's signed in, has no
 * other tap that would (#1522). With [likes] (设置 › 双击点赞) off, one of its taps shows and hides them already.
 */
internal fun tapOnlyShowsControls(hidden: Boolean, session: PlaySession?, likes: Boolean): Boolean =
    hidden && likes && session != null && !session.isLive && session.actions.canLike

/**
 * Hides the controls [CONTROLS_HIDE_AFTER_MS] after they last had reason to stay: while [running] (shown, playing,
 * nothing held), and counted again from each change of [restart] (a touch, the next video).
 */
@Composable
internal fun AutoHideControlsEffect(running: Boolean, restart: Any?, onHide: () -> Unit) {
    val hide by rememberUpdatedState(onHide)
    LaunchedEffect(running, restart) {
        if (!running) return@LaunchedEffect
        delay(CONTROLS_HIDE_AFTER_MS)
        hide()
    }
}

/** Calls [onTouch] for each finger landing anywhere in this layout, before and without taking it from what is under it. */
internal fun Modifier.onEveryTouch(onTouch: () -> Unit): Modifier = pointerInput(Unit) {
    awaitEachGesture {
        awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        onTouch()
    }
}
