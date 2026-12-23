package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.PagerState
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImage
import dev.margbug.mydouyin.tv.R
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.SessionPhoto
import dev.margbug.mydouyin.tv.player.SidewaysPan
import dev.margbug.mydouyin.tv.ui.LocalImageLoader
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** How long each picture shows before the next, as on the desktop (albumDwell in internal/app/album.go). */
internal const val PHOTO_DWELL_MS = 3_500L

/** Past this many the pictures are counted, not drawn as segments. */
private const val PHOTO_SEGMENTS = 20

/**
 * Where a 图文 post (#1388) is among its pictures. They turn by themselves until the user turns one: the post then
 * stays on that picture, its music going on, until played on after a pause or left.
 */
@Stable
internal class PhotoSlides(val pager: PagerState, private val scope: CoroutineScope, private val swipePx: Float) : SidewaysPan {
    var held by mutableStateOf(false)
        private set
    private var wasHeld = false
    private var from = 0
    private var moved = 0f

    override fun begin() {
        wasHeld = held
        held = true
        from = pager.currentPage
        moved = 0f
    }

    override fun moveTo(dx: Float) {
        pager.dispatchRawDelta(moved - dx)
        moved = dx
    }

    override fun release(dx: Float) {
        val step = if (dx <= -swipePx) 1 else if (dx >= swipePx) -1 else 0
        held = wasHeld || step != 0
        scope.launch { pager.animateScrollToPage((from + step).coerceIn(0, pager.pageCount - 1)) }
    }

    fun playOn() {
        held = false
    }
}

/** [session]'s pictures, turning while [playing]; null for anything but a 图文 post. [onEnded] follows the last one. */
@Composable
internal fun rememberPhotoSlides(session: PlaySession?, playing: Boolean, swipePx: Float, onEnded: () -> Unit): PhotoSlides? {
    val count = session?.photos?.size ?: 0
    if (session == null || count == 0) return null
    return key(session.sessionId) {
        val pager = rememberPagerState { count }
        val scope = rememberCoroutineScope()
        val slides = remember { PhotoSlides(pager, scope, swipePx) }
        // The dwell counts anew from each picture, and from a pause played on.
        LaunchedEffect(playing && !slides.held, pager.settledPage) {
            if (!playing || slides.held) return@LaunchedEffect
            delay(PHOTO_DWELL_MS)
            if (pager.currentPage < count - 1) {
                pager.animateScrollToPage(pager.currentPage + 1)
            } else {
                onEnded()
                // Still here where nothing follows: from the first again.
                pager.scrollToPage(0)
            }
        }
        slides
    }
}

/** The pictures over the stage; [PhotoSlides] moves them, from the stage's own gestures. */
@Composable
internal fun PhotoStage(photos: List<SessionPhoto>, slides: PhotoSlides, modifier: Modifier) {
    val position = stringResource(R.string.dy_photo_position, slides.pager.currentPage + 1, photos.size)
    HorizontalPager(
        slides.pager,
        modifier.background(Color.Black).semantics { contentDescription = position },
        userScrollEnabled = false,
        beyondViewportPageCount = 1,
    ) { i ->
        val loader = LocalImageLoader.current ?: return@HorizontalPager
        var failed by remember { mutableStateOf(false) }
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            AsyncImage(
                model = photos[i].url,
                imageLoader = loader,
                contentDescription = null,
                modifier = Modifier.fillMaxSize(),
                contentScale = ContentScale.Fit,
                onSuccess = { failed = false },
                onError = { failed = true },
            )
            if (failed) PhoneText(stringResource(R.string.dy_photo_failed), style = PhoneTypography.label, color = Color(0xB3FFFFFF))
        }
    }
}

/** Which picture of how many: a segment each, lit up to the one shown, or that one alone while it is held. */
@Composable
internal fun PhotoProgressRow(slides: PhotoSlides, modifier: Modifier = Modifier) {
    val count = slides.pager.pageCount
    if (count < 2) return
    val at = slides.pager.currentPage
    Row(
        modifier.fillMaxWidth().padding(vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        if (count <= PHOTO_SEGMENTS) repeat(count) { i ->
            val lit = if (slides.held) i == at else i <= at
            Box(Modifier.weight(1f).height(2.5.dp).background(if (lit) Color.White else Color(0x59FFFFFF), CircleShape))
        }
        PhoneText("${at + 1}/$count", Modifier.padding(start = 6.dp), style = PhoneTypography.meta, color = Color.White, maxLines = 1)
    }
}
