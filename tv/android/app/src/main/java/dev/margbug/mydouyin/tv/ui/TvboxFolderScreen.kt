package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.ui.theme.Glyph
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims

/** What a MyTV [folder] holds, films and further folders, on a TV, phone and tablet alike (#1411). */
@Composable
internal fun TvboxFolderScreen(vm: AppViewModel, ui: CreatorUi, folder: MediaCard, blocked: Boolean) {
    val key = vm.feedKey(ui.source, ui.channel)
    // Each folder has a grid of its own, scrolled where it was.
    key(key) { FolderGrid(vm, ui, folder, key, blocked) }
}

@Composable
private fun FolderGrid(vm: AppViewModel, ui: CreatorUi, folder: MediaCard, key: String, blocked: Boolean) {
    val isTv = LocalIsTv.current
    val state = vm.feeds[key] ?: FeedState(Load.Loading)
    val page = state.load.valueOrNull
    val items = page?.items.orEmpty()
    val first = remember { FocusRequester() }
    val grid = rememberLazyGridState()
    BoxWithConstraints(
        Modifier.fillMaxSize().background(TvColors.ground)
            .focusProperties { onEnter = { if (blocked) cancelFocusChange() } }
            .focusGroup()
            .then(
                if (isTv) Modifier.padding(horizontal = TvDims.overscanH, vertical = TvDims.overscanV)
                else Modifier.safeDrawingPadding().padding(horizontal = 16.dp),
            ),
    ) {
        val spacing = if (isTv) 16.dp else 12.dp
        // Rows rather than posters: a netdisk's files have long names and seldom a cover.
        val columns = if (isTv) 2 else (maxWidth / 340.dp).toInt().coerceIn(1, 3)
        if (page?.hasMore == true) LaunchedEffect(page.nextCursor, columns) {
            snapshotFlow { nearGridEnd(grid.layoutInfo.visibleItemsInfo.lastOrNull()?.index?.minus(1), items.size, columns) }
                .collect { if (it) vm.loadMore(ui.source, ui.channel) }
        }
        LazyVerticalGrid(
            columns = GridCells.Fixed(columns),
            state = grid,
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(top = 12.dp, bottom = if (isTv) 120.dp else 28.dp),
            horizontalArrangement = Arrangement.spacedBy(spacing),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            item(key = "folder-header", span = { GridItemSpan(maxLineSpan) }) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    PillButton(
                        "返回", { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) },
                        modifier = if (items.isEmpty()) Modifier.focusRequester(first) else Modifier, leading = Glyph.Back,
                    )
                    Text(folder.title, style = MaterialTheme.typography.titleLarge, color = TvColors.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
            when (val load = state.load) {
                Load.Loading -> item(key = "folder-loading", span = { GridItemSpan(maxLineSpan) }) { StatusMessage("加载中…") }
                is Load.Failed -> item(key = "folder-error", span = { GridItemSpan(maxLineSpan) }) {
                    ErrorPane(vm, load.error, autoFocus = isTv, retry = vm::reloadCreator)
                }
                is Load.Ready -> if (items.isEmpty()) {
                    item(key = "folder-empty", span = { GridItemSpan(maxLineSpan) }) { StatusMessage("这个文件夹是空的") }
                } else itemsIndexed(items, key = { i, c -> "$i:${c.id}" }) { i, card ->
                    val focusKey = "$key/$i"
                    MediaCardView(
                        card = card, aspect = Aspect.POSTER, compactRow = true,
                        modifier = if (i == 0) Modifier.focusRequester(first) else Modifier,
                        onClick = { vm.openCard(card, items, key) },
                        onLongClick = { vm.openCardMenu(card, focusKey, items, key) },
                        onFocused = { vm.onCardFocused(card, focusKey, items, key) },
                        restoreFocus = vm.restoreFocusKey == focusKey,
                        onRestored = { vm.restoreFocusKey = null },
                    )
                }
            }
        }
    }
    if (isTv) LaunchedEffect(items.isNotEmpty(), blocked) {
        if (!blocked && vm.restoreFocusKey == null) {
            withFrameNanos { }
            runCatching { first.requestFocus() }
        }
    }
}
