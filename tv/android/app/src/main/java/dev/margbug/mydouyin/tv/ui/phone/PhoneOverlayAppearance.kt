package dev.margbug.mydouyin.tv.ui.phone

import android.content.SharedPreferences
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.Color

/** 顶部导航栏 over the swipe feed (#1032): the whole bar, its search button alone, or nothing. */
internal enum class OverlayTopBar(val label: String) {
    SHOW("显示"),
    SEARCH_ONLY("仅保留搜索"),
    HIDDEN("全部隐藏"),
}

/** The played part of the feed's progress bar (#1120): white burns in on OLED, the others are dimmer. */
internal enum class ProgressColor(val label: String, val color: Color) {
    WHITE("白色", Color(0xE6FFFFFF)),
    RED("暗红", Color(0xFFC62828)),
    AMBER("琥珀", Color(0xFFB8860B)),
    GRAY("暗灰", Color(0xFF7A7A7A)),
}

/**
 * What the phone swipe feed shows over the picture and how strongly (#1032): an OLED screen showing the same white
 * bars for hours burns them in, so each one can be hidden or faded down to [MIN_OVERLAY_ALPHA]. The phone's status
 * bar can go too, and the 弹 / 横屏 pills, the time and the progress bar fade together in [controlsAlpha] (#1120).
 */
internal data class OverlayAppearance(
    val topBar: OverlayTopBar = OverlayTopBar.SHOW,
    val topAlpha: Float = 1f,
    val railShown: Boolean = true,
    val railAlpha: Float = 1f,
    val captionShown: Boolean = true,
    val captionAlpha: Float = 1f,
    val statusBarHidden: Boolean = false,
    val controlsAlpha: Float = 1f,
    val progressColor: ProgressColor = ProgressColor.WHITE,
    /** 自动隐藏控制栏 (#1118), see [autoHidesControls]. */
    val autoHideControls: Boolean = false,
) {
    val isDefault: Boolean get() = this == OverlayAppearance()

    fun normalized(): OverlayAppearance = copy(
        topAlpha = topAlpha.coerceIn(MIN_OVERLAY_ALPHA, 1f),
        railAlpha = railAlpha.coerceIn(MIN_OVERLAY_ALPHA, 1f),
        captionAlpha = captionAlpha.coerceIn(MIN_OVERLAY_ALPHA, 1f),
        controlsAlpha = controlsAlpha.coerceIn(MIN_OVERLAY_ALPHA, 1f),
    )

    /**
     * Effective opacity for bottom-left pills (弹幕 / 全屏 / 锁屏), drama controls, and bottom-right
     * progress bar + time (#1032, #1120): respects both [controlsAlpha] and [captionAlpha] when the
     * caption area is visible so dimming overlays never leaves bright bottom controls behind on OLED.
     */
    fun effectiveControlsAlpha(): Float =
        (if (captionShown) minOf(controlsAlpha, captionAlpha) else controlsAlpha).coerceIn(MIN_OVERLAY_ALPHA, 1f)
}

/** Faint enough to stop burning in, still enough to find the control. */
internal const val MIN_OVERLAY_ALPHA = 0.1f

internal const val SHORT_RAIL_TAG = "short_rail"
internal const val SHORT_CAPTION_TAG = "short_caption"
internal const val SHORT_PILLS_TAG = "short_pills"
internal const val SHORT_PROGRESS_TAG = "short_progress"
internal const val SHORT_DRAMA_BAR_TAG = "short_drama_bar"

/**
 * The feed's overlay appearance and quadrant gestures, kept on this device. [topPeek] is not kept: it is the header
 * a back press brings back over a feed whose header the user hid, so hiding it never leaves them without a way out.
 */
internal class PhoneOverlayPrefs(private val prefs: SharedPreferences) {
    var appearance by mutableStateOf(readAppearance())
        private set

    var gestures by mutableStateOf(readGestures())
        private set

    var landscapeSwipes by mutableStateOf(readLandscapeSwipes())
        private set

    var topPeek by mutableStateOf(false)

    /** The swipe feeds now on top, each added by [FeedOnScreenEffect]: the status bar hides only while one is. */
    private val feedsOnScreen = mutableStateListOf<Any>()
    val feedOnScreen: Boolean get() = feedsOnScreen.isNotEmpty()

    internal fun feedShown(owner: Any, shown: Boolean) {
        if (!shown) feedsOnScreen.remove(owner) else if (owner !in feedsOnScreen) feedsOnScreen += owner
    }

    fun updateAppearance(transform: (OverlayAppearance) -> OverlayAppearance) {
        val next = transform(appearance).normalized()
        if (next == appearance) return
        appearance = next
        prefs.edit()
            .putString(KEY_TOP_BAR, next.topBar.name)
            .putFloat(KEY_TOP_ALPHA, next.topAlpha)
            .putBoolean(KEY_RAIL_SHOWN, next.railShown)
            .putFloat(KEY_RAIL_ALPHA, next.railAlpha)
            .putBoolean(KEY_CAPTION_SHOWN, next.captionShown)
            .putFloat(KEY_CAPTION_ALPHA, next.captionAlpha)
            .putBoolean(KEY_STATUS_BAR_HIDDEN, next.statusBarHidden)
            .putFloat(KEY_CONTROLS_ALPHA, next.controlsAlpha)
            .putString(KEY_PROGRESS_COLOR, next.progressColor.name)
            .putBoolean(KEY_AUTO_HIDE, next.autoHideControls)
            .apply()
    }

    fun resetAppearance() = updateAppearance { OverlayAppearance() }

    fun updateGestures(transform: (QuadrantGestures) -> QuadrantGestures) {
        val next = transform(gestures)
        if (next == gestures) return
        gestures = next
        prefs.edit().apply {
            putBoolean(KEY_GESTURES_ON, next.enabled)
            for (slot in GestureSlot.all) putString(slotKey(slot), next.actionFor(slot).name)
        }.apply()
    }

    fun resetGestures() = updateGestures { QuadrantGestures() }

    fun updateLandscapeSwipe(strip: StageStrip, swipe: LandscapeSwipe) {
        landscapeSwipes = landscapeSwipes.with(strip, swipe)
        prefs.edit().putString(stripKey(strip), swipe.name).apply()
    }

    private fun readLandscapeSwipes() = LandscapeSwipes(
        StageStrip.entries.associateWith { strip ->
            LandscapeSwipe.entries.firstOrNull { it.name == prefs.getString(stripKey(strip), null) } ?: LandscapeSwipe.DEFAULT
        },
    )

    private fun readAppearance() = OverlayAppearance(
        topBar = OverlayTopBar.entries.firstOrNull { it.name == prefs.getString(KEY_TOP_BAR, null) } ?: OverlayTopBar.SHOW,
        topAlpha = prefs.getFloat(KEY_TOP_ALPHA, 1f),
        railShown = prefs.getBoolean(KEY_RAIL_SHOWN, true),
        railAlpha = prefs.getFloat(KEY_RAIL_ALPHA, 1f),
        captionShown = prefs.getBoolean(KEY_CAPTION_SHOWN, true),
        captionAlpha = prefs.getFloat(KEY_CAPTION_ALPHA, 1f),
        statusBarHidden = prefs.getBoolean(KEY_STATUS_BAR_HIDDEN, false),
        controlsAlpha = prefs.getFloat(KEY_CONTROLS_ALPHA, 1f),
        progressColor = ProgressColor.entries.firstOrNull { it.name == prefs.getString(KEY_PROGRESS_COLOR, null) } ?: ProgressColor.WHITE,
        autoHideControls = prefs.getBoolean(KEY_AUTO_HIDE, false),
    ).normalized()

    private fun readGestures() = QuadrantGestures(
        enabled = prefs.getBoolean(KEY_GESTURES_ON, false),
        slots = GestureSlot.all.associateWith { slot ->
            GestureAction.entries.firstOrNull { it.name == prefs.getString(slotKey(slot), null) }
                ?.takeIf { slot.gesture.offers(it) } ?: GestureAction.DEFAULT
        },
    )

    private companion object {
        const val KEY_TOP_BAR = "overlay.topBar"
        const val KEY_TOP_ALPHA = "overlay.topAlpha"
        const val KEY_RAIL_SHOWN = "overlay.railShown"
        const val KEY_RAIL_ALPHA = "overlay.railAlpha"
        const val KEY_CAPTION_SHOWN = "overlay.captionShown"
        const val KEY_CAPTION_ALPHA = "overlay.captionAlpha"
        const val KEY_STATUS_BAR_HIDDEN = "overlay.statusBarHidden"
        const val KEY_CONTROLS_ALPHA = "overlay.controlsAlpha"
        const val KEY_PROGRESS_COLOR = "overlay.progressColor"
        const val KEY_AUTO_HIDE = "overlay.autoHideControls"
        const val KEY_GESTURES_ON = "quadrant.enabled"

        fun stripKey(strip: StageStrip) = "landscapeSwipe.${strip.name}"

        fun slotKey(slot: GestureSlot) = "quadrant.${slot.quadrant.name}.${slot.gesture.name}"
    }
}

/** Marks a swipe feed as on top while [onTop], so 隐藏手机状态栏 (#1120) holds there and nowhere else. */
@Composable
internal fun FeedOnScreenEffect(prefs: PhoneOverlayPrefs, onTop: Boolean) {
    val owner = remember { Any() }
    DisposableEffect(prefs, onTop) {
        prefs.feedShown(owner, onTop)
        onDispose { prefs.feedShown(owner, false) }
    }
}
