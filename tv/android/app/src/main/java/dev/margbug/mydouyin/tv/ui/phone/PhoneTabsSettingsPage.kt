package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.ChannelTab
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.Load
import dev.margbug.mydouyin.tv.ui.ModeGroup
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneHairlineDivider
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIconButton
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcons
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneSectionGroup
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneSwitch
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography

/** 顶栏标签排序与显隐 (#1494): one platform open at a time, the one being browsed first. */
@Composable
internal fun PhoneTabsSettingsPage(vm: AppViewModel, onBack: () -> Unit) {
    var open by rememberSaveable { mutableStateOf(vm.mode.id) }
    SubpageScaffold(SettingsSubpage.TABS.title, onBack) {
        item(key = "hint") {
            SectionFooter("点开平台，用箭头调整顶栏标签的先后，不看的关掉，马上生效。每个平台至少保留 1 个标签，以后新增的标签排在最后。")
        }
        ModeGroup.visibleModes(vm.hiddenModes, vm.modes).forEach { m ->
            item(key = "tabs-${m.id}") {
                PhoneSectionGroup {
                    val expanded = open == m.id
                    SettingsValueRow(null, vm.modeInfo(m).label, if (expanded) "收起" else "展开", showChevron = false) {
                        open = if (expanded) "" else m.id
                    }
                    if (expanded) ModeTabs(vm, m)
                }
            }
        }
    }
}

@Composable
private fun ModeTabs(vm: AppViewModel, m: Mode) {
    LaunchedEffect(m, vm.client) { vm.loadTabCatalog(m) }
    PhoneHairlineDivider()
    when (val catalog = vm.tabCatalog[m]) {
        null, Load.Loading -> TabsNote("加载中…")
        is Load.Failed -> SettingsValueRow(null, "标签没有加载出来", "重试", subtitle = catalog.error.message, showChevron = false) { vm.loadTabCatalog(m) }
        is Load.Ready -> {
            val layout = vm.tabLayouts.of(m)
            val tabs = layout.sorted(catalog.value)
            if (tabs.isEmpty()) return TabsNote("这个平台没有顶栏标签")
            tabs.forEachIndexed { i, tab ->
                if (i > 0) PhoneHairlineDivider()
                TabRow(
                    tab, vm.tabShown(m, tab), first = i == 0, last = i == tabs.lastIndex,
                    onMove = { step -> vm.tabLayouts.update(m) { it.moved(catalog.value, tab.id, step) } },
                    onToggle = { vm.toggleTab(m, tab) },
                )
            }
            if (layout.order.isNotEmpty()) {
                PhoneHairlineDivider()
                SettingsValueRow(PhoneIcons.Refresh, "恢复默认顺序", "", showChevron = false) {
                    vm.tabLayouts.update(m) { it.copy(order = emptyList()) }
                }
            }
        }
    }
}

@Composable
private fun TabsNote(text: String) = PhoneText(
    text, Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
    style = PhoneTypography.caption, color = MyDouyinColors.current.textSecondary,
)

@Composable
private fun TabRow(tab: ChannelTab, shown: Boolean, first: Boolean, last: Boolean, onMove: (Int) -> Unit, onToggle: () -> Unit) {
    val tokens = MyDouyinColors.current
    Row(
        Modifier.fillMaxWidth().clickable(role = Role.Switch, onClick = onToggle).padding(horizontal = 14.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        PhoneText(
            tab.title,
            Modifier.weight(1f),
            style = PhoneTypography.body.copy(fontWeight = FontWeight.Medium),
            color = if (shown) tokens.textPrimary else tokens.textSecondary,
            maxLines = 1,
        )
        PhoneIconButton(PhoneIcons.ChevronUp, "上移${tab.title}", { if (!first) onMove(-1) }, Modifier.alpha(if (first) 0.3f else 1f), size = 40.dp)
        PhoneIconButton(PhoneIcons.ChevronDown, "下移${tab.title}", { if (!last) onMove(1) }, Modifier.alpha(if (last) 0.3f else 1f), size = 40.dp)
        PhoneSwitch(checked = shown, onCheckedChange = { onToggle() })
    }
}
