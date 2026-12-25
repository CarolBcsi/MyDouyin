package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.LocalIndication
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.Load
import dev.margbug.mydouyin.tv.ui.LocalCoverUrl
import dev.margbug.mydouyin.tv.ui.ModeIcon
import dev.margbug.mydouyin.tv.ui.Page
import dev.margbug.mydouyin.tv.ui.designsystem.BlackHoleDarkTokens
import dev.margbug.mydouyin.tv.ui.designsystem.GlassBackdrop
import dev.margbug.mydouyin.tv.ui.designsystem.LiquidGlass
import dev.margbug.mydouyin.tv.ui.designsystem.LocalMyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.MediaArtworkView
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinRadius
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneBottomSheet
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcon
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIconButton
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcons
import dev.margbug.mydouyin.tv.ui.designsystem.PhonePullToRefreshBox
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography
import dev.margbug.mydouyin.tv.ui.designsystem.glassBackdrop
import dev.margbug.mydouyin.tv.ui.designsystem.glassDrop
import dev.margbug.mydouyin.tv.ui.designsystem.modeAccentFor
import dev.margbug.mydouyin.tv.ui.designsystem.rememberGlassBackdrop
import dev.margbug.mydouyin.tv.ui.designsystem.rememberPhoneHaptics
import dev.margbug.mydouyin.tv.ui.modeSupportsSearch
import dev.margbug.mydouyin.tv.ui.rememberLocalBookPicker
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.valueOrNull
import kotlin.math.roundToInt
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive

internal val PhoneDockBottomClearance = 104.dp

/** The four touch destinations, shared by the phone dock and the tablet sidebar (iOS `AppTab`). */
internal enum class ShellTab(val label: String, val icon: ImageVector) {
    DISCOVER("发现", PhoneIcons.Discover),
    SEARCH("搜索", PhoneIcons.Search),
    LIBRARY("片库", PhoneIcons.Library),
    SETTINGS("设置", PhoneIcons.Settings),
}

internal fun AppViewModel.activeShellTab(): ShellTab = when (page) {
    Page.FEED -> ShellTab.DISCOVER
    Page.SEARCH -> ShellTab.SEARCH
    Page.HISTORY -> ShellTab.LIBRARY
    Page.SETTINGS, Page.COMPANION -> ShellTab.SETTINGS
}

/** Selecting a tab. The 搜索 tab keeps the query and results and never locks search to a mode. */
internal fun AppViewModel.selectShellTab(tab: ShellTab) = when (tab) {
    ShellTab.DISCOVER -> showPage(Page.FEED)
    ShellTab.SEARCH -> openSearchTab()
    ShellTab.LIBRARY -> showPage(Page.HISTORY)
    ShellTab.SETTINGS -> showPage(Page.SETTINGS)
}

/** True while the current channel's list is reloading, for the pull-to-refresh spinner. */
internal fun AppViewModel.browseListRefreshing(): Boolean =
    page == Page.FEED && (browseRefreshing || channelId?.let { feeds[feedKey(mode, it)]?.load is Load.Loading } == true)

@Composable
internal fun PhoneShell(
    vm: AppViewModel,
    content: @Composable () -> Unit,
) {
    val tokens = MyDouyinColors.current
    val immersive = vm.immersiveBrowseChrome && vm.page == Page.FEED
    var audioMenuOpen by remember { mutableStateOf(false) }
    val glass = vm.liquidGlassDock
    // The swipe feed under 红果's bar is a video surface, which a recording could leave black.
    val backdrop = rememberGlassBackdrop(glass && !immersive)
    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(if (immersive) Color.Black else tokens.canvas),
    ) {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .glassBackdrop(backdrop, tokens.canvas)
                .then(if (immersive) Modifier else Modifier.statusBarsPadding()),
        ) {
            if (vm.page == Page.FEED && !immersive) {
                PhoneBrowseHeader(vm)
            }
            PhonePullToRefreshBox(
                refreshing = vm.browseListRefreshing(),
                onRefresh = vm::refreshCurrentBrowseList,
                enabled = vm.page == Page.FEED && !immersive,
                modifier = Modifier
                    .weight(1f)
                    .fillMaxWidth(),
            ) {
                content()
            }
        }

        if (immersive && !vm.cleanScreenChromeHidden) {
            // Floating dark header over the full-bleed swipe feed (iOS immersive 推荐 / For You / 刷剧), shown, faded,
            // cut to its search or hidden as 界面显隐与防烧屏 says; a back press brings it all back (#1032).
            val overlay = vm.phoneOverlay
            val look = if (overlay.topPeek) OverlayAppearance() else overlay.appearance
            CompositionLocalProvider(LocalMyDouyinColors provides ImmersiveHeaderTokens) {
                when (look.topBar) {
                    OverlayTopBar.SHOW -> PhoneBrowseHeader(
                        vm,
                        Modifier
                            .align(Alignment.TopCenter)
                            .alpha(look.topAlpha)
                            .background(Brush.verticalGradient(listOf(Color(0x99000000), Color.Transparent)))
                            .statusBarsPadding(),
                    )
                    OverlayTopBar.SEARCH_ONLY -> Box(
                        Modifier.align(Alignment.TopEnd).alpha(look.topAlpha).statusBarsPadding().height(52.dp).padding(horizontal = 12.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        HeaderSearchButton(vm)
                    }
                    OverlayTopBar.HIDDEN -> Unit
                }
            }
        }

        AnimatedVisibility(
            visible = !immersive || (vm.mode == Mode.HONGGUO && !vm.cleanScreenChromeHidden),
            modifier = Modifier.align(Alignment.BottomCenter),
            enter = slideInVertically { it } + fadeIn(),
            exit = slideOutVertically { it } + fadeOut(),
        ) {
            Box(Modifier.fillMaxWidth()) {
                // Subtle bottom gradient veil extending through the navigation bar inset so scrolled feeds fade cleanly behind the dock.
                Box(
                    modifier = Modifier
                        .align(Alignment.BottomCenter)
                        .fillMaxWidth()
                        .background(
                            Brush.verticalGradient(
                                colors = listOf(
                                    Color.Transparent,
                                    tokens.canvas.copy(alpha = if (glass) 0.20f else 0.72f),
                                    tokens.canvas.copy(alpha = if (glass) 0.55f else 0.96f),
                                ),
                            ),
                        )
                        .navigationBarsPadding()
                        .height(84.dp),
                )
                PhoneFloatingDock(
                    vm = vm,
                    backdrop = backdrop,
                    onAudioMenu = { audioMenuOpen = true },
                    modifier = Modifier
                        .align(Alignment.BottomCenter)
                        .navigationBarsPadding()
                        .padding(horizontal = 14.dp, vertical = 8.dp),
                )
            }
        }

        if (audioMenuOpen && vm.backgroundAudio.session != null) {
            AudioMenuSheet(vm) { audioMenuOpen = false }
        }

        vm.dm?.let { PhoneDmScreen(vm, it) }
    }
}

private val ImmersiveHeaderTokens = BlackHoleDarkTokens.copy(
    headerFrosted = Color.Transparent,
    surface = Color(0x29FFFFFF),
    hairline = Color(0x1FFFFFFF),
)

@Composable
private fun PhoneBrowseHeader(vm: AppViewModel, modifier: Modifier = Modifier) {
    val tokens = MyDouyinColors.current
    val info = vm.modeInfo()
    val accent = LocalAccent.current
    val channels = vm.channels.valueOrNull.orEmpty()
    val apiBaseUrl = vm.client?.endpoint?.apiBaseUrl

    Column(
        modifier = modifier
            .fillMaxWidth()
            .background(tokens.headerFrosted),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .height(52.dp)
                .padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            PhoneModePill(
                mode = vm.mode,
                label = info.label,
                apiBaseUrl = apiBaseUrl,
                info = info,
                accent = accent,
                onClick = { vm.intent(UiIntent.OpenModePicker) },
            )

            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxHeight(),
                contentAlignment = Alignment.CenterStart,
            ) {
                if (channels.size > 1) {
                    val listState = rememberLazyListState()
                    LaunchedEffect(vm.mode, vm.channelId, channels) {
                        val index = channels.indexOfFirst { it.id == vm.channelId }
                        val layout = listState.layoutInfo
                        val item = layout.visibleItemsInfo.firstOrNull { it.index == index }
                        if (index >= 0 && (item == null || item.offset < 0 || item.offset + item.size > layout.viewportEndOffset)) {
                            listState.scrollToItem(index)
                        }
                    }
                    LazyRow(
                        state = listState,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        itemsIndexed(channels, key = { i, tab -> "${tab.id}:$i" }) { _, tab ->
                            val active = vm.channelId == tab.id
                            Column(
                                modifier = Modifier
                                    .clip(RoundedCornerShape(10.dp))
                                    .semantics { selected = active }
                                    .clickable(role = Role.Tab) { vm.selectChannel(tab) }
                                    .padding(horizontal = 8.dp, vertical = 6.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.Center,
                            ) {
                                PhoneText(
                                    text = tab.title,
                                    style = PhoneTypography.label.copy(fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium),
                                    color = if (active) tokens.textPrimary else tokens.textSecondary,
                                    maxLines = 1,
                                )
                                Spacer(Modifier.height(3.dp))
                                Box(
                                    modifier = Modifier
                                        .size(width = 18.dp, height = 2.5.dp)
                                        .clip(CircleShape)
                                        .background(if (active) accent else Color.Transparent),
                                )
                            }
                        }
                    }
                }
            }

            Row(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (vm.mode == Mode.HONGGUO) {
                    val target = if (vm.hongguoList) "网格" else "列表"
                    Box(
                        modifier = Modifier
                            .height(34.dp)
                            .clip(CircleShape)
                            .background(tokens.surface)
                            .border(1.dp, tokens.hairline, CircleShape)
                            .semantics { contentDescription = "切换到$target" }
                            .clickable(role = Role.Button, onClick = vm::toggleHongguoLayout)
                            .padding(horizontal = 10.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        PhoneText(
                            text = target,
                            style = PhoneTypography.meta.copy(fontWeight = FontWeight.SemiBold),
                            maxLines = 1,
                        )
                    }
                }
                DouyinRecommendViewToggle(vm)
                if (vm.mode == Mode.FANQIE && vm.channelId == "shelf") {
                    val label = if (vm.importingBooks) "导入中…" else "导入本地书"
                    Box(
                        modifier = Modifier
                            .height(34.dp)
                            .clip(CircleShape)
                            .background(tokens.surface)
                            .border(1.dp, tokens.hairline, CircleShape)
                            .clickable(role = Role.Button, onClick = rememberLocalBookPicker(vm))
                            .padding(horizontal = 10.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        PhoneText(label, style = PhoneTypography.meta.copy(fontWeight = FontWeight.SemiBold), maxLines = 1)
                    }
                }
                if (vm.supportsComicSources(vm.mode)) {
                    Box(
                        modifier = Modifier
                            .height(34.dp)
                            .clip(CircleShape)
                            .background(tokens.surface)
                            .border(1.dp, tokens.hairline, CircleShape)
                            .semantics { contentDescription = "漫源管理" }
                            .clickable(role = Role.Button) { vm.openComicSources() }
                            .padding(horizontal = 10.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        PhoneText(
                            text = "漫源管理",
                            style = PhoneTypography.meta.copy(fontWeight = FontWeight.SemiBold),
                            maxLines = 1,
                        )
                    }
                }
                if (vm.modeSupportsPluginSettings(vm.mode)) {
                    PhoneIconButton(
                        icon = PhoneIcons.Settings,
                        contentDescription = "插件设置",
                        onClick = { vm.openPluginSettings(vm.mode) },
                        size = 34.dp,
                        iconSize = 16.dp,
                        containerColor = tokens.surface,
                        borderColor = tokens.hairline,
                        tint = tokens.textPrimary,
                    )
                }
                if (vm.mode == Mode.DOUYIN) {
                    PhoneIconButton(
                        icon = PhoneIcons.Message,
                        contentDescription = "私信",
                        onClick = vm::openDms,
                        size = 34.dp,
                        iconSize = 16.dp,
                    )
                }
                PhoneIconButton(
                    icon = PhoneIcons.Refresh,
                    contentDescription = "刷新",
                    onClick = vm::refreshCurrentBrowseList,
                    size = 34.dp,
                    iconSize = 16.dp,
                    containerColor = tokens.surface,
                    borderColor = tokens.hairline,
                    tint = tokens.textPrimary,
                )
                HeaderSearchButton(vm)
            }
        }
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .height(1.dp)
                .background(tokens.hairline),
        )
    }
}

@Composable
private fun HeaderSearchButton(vm: AppViewModel) {
    val tokens = MyDouyinColors.current
    val info = vm.modeInfo()
    PhoneIconButton(
        icon = PhoneIcons.Search,
        contentDescription = "搜索",
        onClick = {
            if (modeSupportsSearch(vm.mode, info)) vm.openModeSearch() else vm.openGlobalSearch()
        },
        size = 34.dp,
        iconSize = 16.dp,
        containerColor = tokens.surface,
        borderColor = tokens.hairline,
        tint = tokens.textPrimary,
    )
}

/** The active-mode capsule (icon, label, accent dot, chevron) that opens the mode deck; the tablet sidebar reuses it. */
@Composable
internal fun PhoneModePill(
    mode: Mode,
    label: String,
    apiBaseUrl: String?,
    info: ModeInfo,
    accent: Color,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val tokens = MyDouyinColors.current
    Row(
        modifier = modifier
            .height(36.dp)
            .clip(CircleShape)
            .background(tokens.surface)
            .border(1.dp, tokens.hairline, CircleShape)
            .semantics { contentDescription = "切换平台，当前$label" }
            .clickable(role = Role.Button, onClick = onClick)
            .padding(start = 7.dp, end = 9.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        ModeIcon(
            mode = mode,
            info = info,
            apiBaseUrl = apiBaseUrl,
            modifier = Modifier
                .size(22.dp)
                .clip(RoundedCornerShape(6.dp)),
        )
        PhoneText(
            text = label,
            style = PhoneTypography.label.copy(fontSize = 13.5.sp, fontWeight = FontWeight.SemiBold),
            maxLines = 1,
            modifier = Modifier.widthIn(max = 84.dp),
        )
        Box(
            modifier = Modifier
                .size(5.dp)
                .clip(CircleShape)
                .background(accent),
        )
        PhoneIcon(
            icon = PhoneIcons.ChevronDown,
            contentDescription = null,
            modifier = Modifier.size(14.dp),
            tint = tokens.textSecondary,
        )
    }
}

@Composable
private fun PhoneFloatingDock(
    vm: AppViewModel,
    backdrop: GlassBackdrop?,
    onAudioMenu: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val tokens = MyDouyinColors.current
    val accent = LocalAccent.current
    val haptics = rememberPhoneHaptics()
    val audioSession = vm.backgroundAudio.session
    val active = vm.activeShellTab()

    DockSurface(
        glass = vm.liquidGlassDock,
        backdrop = backdrop,
        modifier = modifier
            .fillMaxWidth()
            .height(62.dp)
            .testTag(PHONE_DOCK_TAG)
            .pointerInput(Unit) { detectTapGestures {} },
    ) {
        Row(
            modifier = Modifier
                .fillMaxSize()
                .padding(horizontal = 6.dp, vertical = 5.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            DockTabs(active, vm.liquidGlassDock, accent, Modifier.weight(1f).fillMaxHeight()) {
                ShellTab.entries.forEach { tab ->
                    DockTabItem(
                        tab = tab,
                        active = tab == active,
                        accent = accent,
                        modifier = Modifier
                            .weight(1f)
                            .fillMaxHeight(),
                        onClick = {
                            if (tab != active) haptics.tap()
                            // Tapping 发现 again at its root refreshes the list, like iOS scroll-to-top.
                            if (tab == ShellTab.DISCOVER && active == ShellTab.DISCOVER) vm.refreshCurrentBrowseList() else vm.selectShellTab(tab)
                        },
                        onLongClick = if (tab == ShellTab.DISCOVER) {
                            {
                                haptics.longPress()
                                vm.intent(UiIntent.OpenModePicker)
                            }
                        } else null,
                    )
                }
            }

            if (audioSession != null && vm.hasMinimizedAudio) {
                Spacer(Modifier.width(4.dp))
                Box(
                    modifier = Modifier
                        .width(1.dp)
                        .height(26.dp)
                        .background(tokens.hairlineStrong),
                )
                Spacer(Modifier.width(8.dp))
                DockAudioControls(
                    vm = vm,
                    session = audioSession,
                    onLongPress = {
                        haptics.longPress()
                        onAudioMenu()
                    },
                )
            }
        }
    }
}

internal const val PHONE_DOCK_TAG = "phone_dock"
internal const val DOCK_CAPSULE_TAG = "dock_capsule"

/** The bar itself: liquid glass, or the plain frosted capsule with 液态玻璃底栏 off. */
@Composable
private fun DockSurface(glass: Boolean, backdrop: GlassBackdrop?, modifier: Modifier, content: @Composable BoxScope.() -> Unit) {
    if (glass) return LiquidGlass(backdrop, MyDouyinRadius.dock, modifier, content)
    val tokens = MyDouyinColors.current
    val shape = RoundedCornerShape(MyDouyinRadius.dock)
    val shadowTint = if (tokens.isDark) Color(0xA6000000) else tokens.cardShadow
    Box(
        modifier.shadow(elevation = 10.dp, shape = shape, ambientColor = shadowTint, spotColor = shadowTint)
            .clip(shape).background(tokens.dockSurface).border(1.dp, tokens.dockBorder, shape),
    ) {
        Box(
            Modifier.align(Alignment.TopCenter).fillMaxWidth().height(1.dp)
                .background(tokens.dockTopSpecular.copy(alpha = if (tokens.isDark) 0.25f else 0.70f)),
        )
        content()
    }
}

private val DockTabGap = 2.dp

/**
 * The tabs over the capsule that marks the chosen one. A change of tab sends the capsule's leading edge ahead and lets
 * the other catch up, so it stretches and thins on the way like a drop, then springs back (#1400).
 */
@Composable
private fun DockTabs(active: ShellTab, glass: Boolean, accent: Color, modifier: Modifier, tabs: @Composable RowScope.() -> Unit) {
    val tokens = MyDouyinColors.current
    BoxWithConstraints(modifier) {
        val step = (maxWidth + DockTabGap) / ShellTab.entries.size
        val rest = step - DockTabGap
        val travel = remember { DockTravel(active.ordinal) }.also { it.to(active.ordinal) }
        val ahead = spring<Dp>(dampingRatio = 0.74f, stiffness = 620f)
        val behind = spring<Dp>(dampingRatio = 0.80f, stiffness = 210f)
        val left by animateDpAsState(step * active.ordinal, if (travel.rightward) behind else ahead, label = "dockCapsuleLeft")
        val right by animateDpAsState(step * active.ordinal + rest, if (travel.rightward) ahead else behind, label = "dockCapsuleRight")
        Box(
            Modifier
                .layout { measurable, constraints ->
                    val width = (right - left).coerceAtLeast(rest / 2).roundToPx()
                    val height = (constraints.maxHeight * dockCapsuleHeight(width / rest.toPx())).roundToInt()
                    val capsule = measurable.measure(Constraints.fixed(width, height))
                    layout(constraints.maxWidth, constraints.maxHeight) { capsule.place(left.roundToPx(), (constraints.maxHeight - height) / 2) }
                }
                .testTag(DOCK_CAPSULE_TAG)
                .then(if (glass) Modifier.glassDrop(accent, tokens.isDark) else Modifier.clip(CircleShape).background(tokens.dockHighlight)),
        )
        Row(
            Modifier.fillMaxSize(),
            horizontalArrangement = Arrangement.spacedBy(DockTabGap),
            verticalAlignment = Alignment.CenterVertically,
            content = tabs,
        )
    }
}

/** Which way the capsule last set off. Set while composing, before the springs that start from it. */
private class DockTravel(private var index: Int) {
    var rightward = true
        private set

    fun to(next: Int) {
        if (next == index) return
        rightward = next > index
        index = next
    }
}

/** How much of its height the capsule keeps while [stretch] times as wide as at rest: it thins as it is pulled out. */
internal fun dockCapsuleHeight(stretch: Float): Float = 1f - 0.14f * (stretch - 1f).coerceIn(0f, 1f)

@Composable
private fun DockTabItem(
    tab: ShellTab,
    active: Boolean,
    accent: Color,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
    onLongClick: (() -> Unit)? = null,
) {
    val tokens = MyDouyinColors.current
    val capsuleShape = RoundedCornerShape(26.dp)
    val touch = remember { MutableInteractionSource() }
    val pressed by touch.collectIsPressedAsState()
    val scale by animateFloatAsState(if (pressed) 0.90f else 1f, spring(dampingRatio = 0.5f, stiffness = 700f), label = "dockTabPress")
    val contentColor by animateColorAsState(
        targetValue = if (active) accent else tokens.textSecondary,
        animationSpec = tween(160),
        label = "dockTabFg",
    )
    Column(
        modifier = modifier
            .clip(capsuleShape)
            .semantics {
                selected = active
            }
            .combinedClickable(interactionSource = touch, indication = LocalIndication.current, role = Role.Tab, onClick = onClick, onLongClick = onLongClick)
            .graphicsLayer {
                scaleX = scale
                scaleY = scale
            },
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        PhoneIcon(
            icon = tab.icon,
            contentDescription = null,
            modifier = Modifier.size(20.dp),
            tint = contentColor,
        )
        Spacer(Modifier.height(2.dp))
        PhoneText(
            text = tab.label,
            style = PhoneTypography.dockLabel.copy(fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium),
            color = contentColor,
            maxLines = 1,
        )
    }
}

/** Samples the background audio position once a second while it plays, as a 0–1 fraction. */
@Composable
internal fun rememberAudioProgress(vm: AppViewModel, session: PlaySession): Float {
    val audio = vm.backgroundAudio
    val playing = audio.isPlaying
    var progress by remember(session.sessionId) { mutableFloatStateOf(0.04f) }
    LaunchedEffect(session.sessionId, playing) {
        fun sample(): Float {
            val dur = audio.durationMs()
            val pos = audio.positionMs()
            return if (dur > 0L) (pos.toFloat() / dur.toFloat()).coerceIn(0.04f, 1f) else 0.04f
        }
        progress = sample()
        while (isActive && playing) {
            delay(1_000)
            progress = sample()
        }
    }
    return progress
}

@Composable
private fun DockAudioControls(
    vm: AppViewModel,
    session: PlaySession,
    onLongPress: () -> Unit,
) {
    val tokens = MyDouyinColors.current
    val audioAccent = modeAccentFor(Mode.XIMALAYA, null, tokens.isDark)
    val playing = vm.backgroundAudio.isPlaying
    val progress = rememberAudioProgress(vm, session)
    val trackColor = if (tokens.isDark) Color(0x29FFFFFF) else Color(0x1A000000)

    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
        modifier = Modifier.padding(end = 2.dp),
    ) {
        Box(
            modifier = Modifier
                .size(40.dp)
                .clip(CircleShape)
                .semantics {
                    contentDescription = "展开播放器：${session.title.ifBlank { "后台听书" }}，长按更多"
                }
                .combinedClickable(
                    role = Role.Button,
                    onClick = vm::reopenAudioPlayer,
                    onLongClick = onLongPress,
                ),
            contentAlignment = Alignment.Center,
        ) {
            Canvas(modifier = Modifier.fillMaxSize()) {
                val strokePx = 2.2.dp.toPx()
                val inset = strokePx / 2f
                val arcSize = Size(size.width - strokePx, size.height - strokePx)
                val topLeft = Offset(inset, inset)
                val stroke = Stroke(width = strokePx, cap = StrokeCap.Round)
                drawArc(trackColor, -90f, 360f, false, topLeft, arcSize, style = stroke)
                drawArc(audioAccent, -90f, 360f * progress, false, topLeft, arcSize, style = stroke)
            }
            MediaArtworkView(
                url = sessionCover(vm, session),
                seed = session.id,
                title = session.title,
                shape = CircleShape,
                modifier = Modifier.size(32.dp),
            )
        }

        Box(
            modifier = Modifier
                .size(34.dp)
                .clip(CircleShape)
                .background(audioAccent.copy(alpha = if (tokens.isDark) 0.22f else 0.14f))
                .semantics { contentDescription = if (playing) "暂停播放" else "继续播放" }
                .clickable(role = Role.Button) { vm.backgroundAudio.toggle() },
            contentAlignment = Alignment.Center,
        ) {
            PhoneIcon(
                icon = if (playing) PhoneIcons.Pause else PhoneIcons.Play,
                contentDescription = null,
                modifier = Modifier.size(16.dp),
                tint = audioAccent,
            )
        }
    }
}

@Composable
internal fun sessionCover(vm: AppViewModel, session: PlaySession): String =
    LocalCoverUrl.current(MediaCard(source = session.source, id = session.id, title = session.title, cover = session.cover))
        .ifBlank { vm.sessionCoverUrl(session) }

/** Long-press menu of the background-audio orb or mini bar: open the player, play or pause, or stop. */
@Composable
internal fun AudioMenuSheet(vm: AppViewModel, onDismiss: () -> Unit) {
    val tokens = MyDouyinColors.current
    val audio = vm.backgroundAudio
    val session = audio.session
    PhoneBottomSheet(onDismiss = onDismiss) {
        PhoneText(
            text = session?.title?.ifBlank { null } ?: "后台听书",
            style = PhoneTypography.sectionTitle.copy(fontSize = 16.sp),
            maxLines = 1,
            modifier = Modifier.padding(horizontal = 18.dp, vertical = 8.dp),
        )
        listOf(
            Triple("打开播放器", PhoneIcons.Maximize) { vm.reopenAudioPlayer() },
            Triple(if (audio.isPlaying) "暂停" else "播放", if (audio.isPlaying) PhoneIcons.Pause else PhoneIcons.Play) { audio.toggle() },
            Triple("关闭音频", PhoneIcons.Close) { vm.stopBackgroundAudio() },
        ).forEach { (label, icon, action) ->
            Row(
                Modifier
                    .fillMaxWidth()
                    .height(52.dp)
                    .clickable(role = Role.Button) { dismiss(action) }
                    .padding(horizontal = 18.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                val tint = if (label == "关闭音频") tokens.danger else tokens.textPrimary
                PhoneIcon(icon, null, Modifier.size(20.dp), tint = tint)
                PhoneText(label, style = PhoneTypography.label.copy(fontSize = 15.sp), color = tint)
            }
        }
        Spacer(Modifier.height(10.dp))
    }
}
