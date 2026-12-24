package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemGestures
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography
import dev.margbug.mydouyin.tv.ui.formatTime

internal const val SHORT_PEEK_PROGRESS_TAG = "short_peek_progress"

/** The touch height of the raised progress bar: a thumb lands on it without aiming (#1124). */
internal val FEED_SCRUBBER_TOUCH_HEIGHT = 32.dp

/**
 * The feed's progress with its controls up (#1124): the bar and the time on one row, lifted above the system's
 * bottom gesture zone, so pressing the bar scrubs instead of swiping to the recent apps. Fades and takes its
 * colour from 按钮、时间与进度条 (#1120). [hidden] leaves its room empty, so the controls above stay where they are and
 * touches there reach the picture (#1500).
 */
@Composable
internal fun FeedProgressRow(
    positionMs: Long,
    durationMs: Long,
    scrubMs: Long?,
    onScrub: (Long?) -> Unit,
    onSeek: (Long) -> Unit,
    look: OverlayAppearance,
    hidden: Boolean,
) {
    val room = Modifier.fillMaxWidth()
        .windowInsetsPadding(WindowInsets.systemGestures.only(WindowInsetsSides.Bottom))
        .padding(top = 2.dp, bottom = 2.dp)
    if (hidden) {
        Spacer(room.height(FEED_SCRUBBER_TOUCH_HEIGHT))
        return
    }
    Row(
        Modifier.testTag(SHORT_PROGRESS_TAG).alpha(look.effectiveControlsAlpha()).then(room),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        HairlineScrubber(
            positionMs, durationMs, scrubMs, onScrub, onSeek,
            Modifier.weight(1f).height(FEED_SCRUBBER_TOUCH_HEIGHT),
            played = look.progressColor.color,
            centered = true,
        )
        PhoneText(
            "${formatTime((scrubMs ?: positionMs) / 1000)} / ${formatTime(durationMs / 1000)}",
            Modifier.padding(start = 10.dp, end = 4.dp),
            style = onVideo(PhoneTypography.meta.copy(fontSize = 11.sp, fontFeatureSettings = "tnum")),
            maxLines = 1,
        )
    }
}

/** With the controls hidden, a hairline along the very bottom of the screen still shows how far in the video is (#1124). */
@Composable
internal fun FeedPeekProgress(positionMs: Long, durationMs: Long, look: OverlayAppearance, modifier: Modifier) {
    val fraction = (positionMs.toFloat() / durationMs.coerceAtLeast(1)).coerceIn(0f, 1f)
    Canvas(modifier.fillMaxWidth().height(2.dp).testTag(SHORT_PEEK_PROGRESS_TAG).alpha(look.effectiveControlsAlpha())) {
        drawRect(Color(0x40FFFFFF))
        drawRect(look.progressColor.color, size = Size(size.width * fraction, size.height))
    }
}
