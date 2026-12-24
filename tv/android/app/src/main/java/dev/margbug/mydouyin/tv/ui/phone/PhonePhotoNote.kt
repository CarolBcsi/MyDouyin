package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.PagerState
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import coil3.compose.AsyncImage
import dev.margbug.mydouyin.tv.core.InteractAction
import dev.margbug.mydouyin.tv.image.downloadImages
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.DynamicPostContent
import dev.margbug.mydouyin.tv.ui.DynamicPostUi
import dev.margbug.mydouyin.tv.ui.LocalImageLoader
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcons
import dev.margbug.mydouyin.tv.ui.designsystem.PhonePrimaryButton
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneSecondaryButton
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.jsonPrimitive

/**
 * A photo note under its title bar (#1484): the pictures to swipe through, the author, the text and
 * the bar, then the comments, all in one scroll with the comment box pinned at the foot.
 */
@Composable
internal fun PhotoNoteContent(
    vm: AppViewModel,
    ui: DynamicPostUi,
    post: DynamicPostContent,
    images: List<String>,
    openImage: (Int) -> Unit,
    modifier: Modifier,
) {
    val pager = rememberPagerState(ui.selectedImageIndex) { images.size }
    // The full-screen gallery leaves the note at the picture it closed on.
    LaunchedEffect(ui.selectedImageIndex, images.size) {
        if (ui.selectedImageIndex in images.indices && pager.currentPage != ui.selectedImageIndex) pager.scrollToPage(ui.selectedImageIndex)
    }
    val rows = photoNoteRows(vm, ui, post, images, pager, openImage)
    val core = vm.client
    if (core == null || "comments" !in vm.modeInfo(ui.card.source).capabilities) {
        LazyColumn(modifier.fillMaxWidth().navigationBarsPadding()) {
            rows.forEach { (key, content) -> item(key) { content() } }
        }
        return
    }
    val scope = rememberCoroutineScope()
    val comments = remember(ui.card.source, ui.card.id, core) {
        CommentsController(core, scope, CommentTarget(ui.card.source, ui.card.id), onMessage = { vm.showToast(it) })
    }
    PhoneCommentsInlineContent(
        comments, core, modifier.navigationBarsPadding(), vm::startVerification,
        lead = CommentsLead(ui.actions.commentCount, rows),
    )
}

private fun photoNoteRows(
    vm: AppViewModel,
    ui: DynamicPostUi,
    post: DynamicPostContent,
    images: List<String>,
    pager: PagerState,
    openImage: (Int) -> Unit,
): List<Pair<String, @Composable () -> Unit>> = buildList {
    val lines = ui.body?.blocks.orEmpty().filter { it.kind != "image" }.map { block -> block.runs.joinToString("") { it.text } }
    val title = ui.body?.title.orEmpty().ifBlank { post.text }
    val text = lines.joinToString("\n")
    if (images.isNotEmpty()) add("pictures" to { NotePictures(images, noteRatio(ui), pager, openImage) })
    add("author" to {
        Row(Modifier.padding(start = 16.dp, end = 16.dp, top = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) { AuthorRow(vm, post) }
            if (ui.actions.canFollow) {
                val follow = { vm.interactWithNote(InteractAction.FOLLOW) }
                if (ui.actions.followed) PhoneSecondaryButton("已关注", follow, height = 32.dp) else PhonePrimaryButton("+ 关注", follow, height = 32.dp)
            }
        }
    })
    add("text" to { NoteText(title, text, ui.card.extra["location"]?.jsonPrimitive?.contentOrNull.orEmpty()) })
    topicsOutside(text, ui.tags).takeIf { it.isNotEmpty() }?.let { tags ->
        add("tags" to { Box(Modifier.padding(top = 12.dp)) { TagChips(tags) } })
    }
    val a = ui.actions
    val bar = buildList {
        if (a.canLike) add(OverviewAction(actionCaption(a.likeCount, "点赞"), if (a.liked) PhoneIcons.HeartFilled else PhoneIcons.Heart, a.liked) { vm.interactWithNote(InteractAction.LIKE) })
        if (a.canCollect) add(OverviewAction(actionCaption(a.favoriteCount, "收藏"), if (a.collected) PhoneIcons.StarFilled else PhoneIcons.Star, a.collected) { vm.interactWithNote(InteractAction.COLLECT) })
    }
    if (bar.isNotEmpty()) add("bar" to { Box(Modifier.padding(top = 12.dp)) { ActionBar(bar) } })
    add("buttons" to {
        val context = LocalContext.current
        Row(Modifier.padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            if (images.size > 1) PhoneSecondaryButton("保存全部 ${images.size} 张图片", { vm.downloadImages(images) }, leadingIcon = PhoneIcons.Download)
            PhoneSecondaryButton("复制文字", {
                copyText(context, listOf(title, text).filter { it.isNotBlank() }.distinct().joinToString("\n"))
                vm.showToast("已复制笔记文字")
            })
        }
    })
}

/** The topics [text] does not already spell out as #topic. */
private fun topicsOutside(text: String, tags: List<String>): List<String> = tags.filter { "#${it.removePrefix("#")}" !in text }

/** The shape the note's pictures share, its first one's, within what leaves the text in sight; 3:4 until it is known. */
private fun noteRatio(ui: DynamicPostUi): Float {
    val first = ui.body?.blocks?.firstOrNull { it.kind == "image" }?.ratio?.takeIf { it > 0f }
    val poster = ui.card.extra["posterAspect"]?.jsonPrimitive?.doubleOrNull?.toFloat()?.takeIf { it > 0f }
    return (first ?: poster ?: 0.75f).coerceIn(0.75f, 16f / 9f)
}

/** The pictures' height at [width]: their own shape, but never so tall that the text falls off the [screen]. */
internal fun notePicturesHeight(width: Dp, screen: Dp, ratio: Float): Dp = minOf(width / ratio, screen * 0.62f)

@Composable
private fun NotePictures(images: List<String>, ratio: Float, pager: PagerState, onOpen: (Int) -> Unit) {
    val loader = LocalImageLoader.current
    val screen = LocalConfiguration.current.screenHeightDp.dp
    BoxWithConstraints(Modifier.fillMaxWidth().background(MyDouyinColors.current.well)) {
        HorizontalPager(pager, Modifier.fillMaxWidth().height(notePicturesHeight(maxWidth, screen, ratio)), beyondViewportPageCount = 1) { i ->
            Box(
                Modifier.fillMaxSize()
                    .semantics { contentDescription = "笔记图片 ${i + 1}/${images.size}" }
                    .clickable(role = Role.Image) { onOpen(i) },
            ) {
                if (loader != null) AsyncImage(
                    model = images.getOrNull(i), contentDescription = null, imageLoader = loader,
                    modifier = Modifier.fillMaxSize(), contentScale = ContentScale.Fit,
                )
            }
        }
        if (images.size > 1) PhoneText(
            "${pager.currentPage + 1}/${images.size}",
            Modifier.align(Alignment.TopEnd).padding(12.dp).background(Color(0x80000000), CircleShape).padding(horizontal = 10.dp, vertical = 4.dp),
            style = PhoneTypography.meta, color = Color.White, maxLines = 1,
        )
    }
}

@Composable
private fun NoteText(title: String, text: String, location: String) {
    val tokens = MyDouyinColors.current
    Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        SelectionContainer {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (title.isNotBlank()) PhoneText(title, style = PhoneTypography.sectionTitle.copy(fontSize = 17.sp, lineHeight = 24.sp))
                if (text.isNotBlank() && text != title) PhoneText(text, style = PhoneTypography.body.copy(fontSize = 15.sp, lineHeight = 24.sp))
            }
        }
        if (location.isNotBlank()) PhoneText("发布于 $location", style = PhoneTypography.meta, color = tokens.textTertiary)
    }
}
