package dev.margbug.mydouyin.tv.ui.phone

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.ModeGroup
import dev.margbug.mydouyin.tv.ui.ModeIcon
import dev.margbug.mydouyin.tv.ui.PASSCODE_MIN_LENGTH
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneBottomSheet
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneHairlineDivider
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneIcons
import dev.margbug.mydouyin.tv.ui.designsystem.PhonePrimaryButton
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneSecondaryButton
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneSectionGroup
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneText
import dev.margbug.mydouyin.tv.ui.designsystem.PhoneTypography
import kotlinx.coroutines.launch

/** 发现 on a locked platform: its passcode instead of its feeds (#1402). */
@Composable
internal fun PlatformLockPane(vm: AppViewModel) {
    Box(Modifier.fillMaxSize().background(MyDouyinColors.current.canvas).imePadding(), contentAlignment = Alignment.Center) {
        UnlockForm(vm, vm.mode, onUnlocked = {}, Modifier.widthIn(max = 360.dp).padding(horizontal = 32.dp))
    }
}

/** Something of a locked platform opened from 搜索, 片库 or a link: it opens once the passcode is right. */
@Composable
internal fun PlatformUnlockSheet(vm: AppViewModel) {
    val request = vm.unlockRequest ?: return
    PhoneBottomSheet(onDismiss = vm::cancelUnlock) {
        val sheet = this
        UnlockForm(
            vm, request.mode, onUnlocked = { sheet.dismiss(request.open) },
            Modifier.fillMaxWidth().imePadding().padding(start = 24.dp, end = 24.dp, top = 8.dp, bottom = 24.dp),
        )
    }
}

@Composable
private fun UnlockForm(vm: AppViewModel, mode: Mode, onUnlocked: () -> Unit, modifier: Modifier) {
    val info = vm.modeInfo(mode)
    val tokens = MyDouyinColors.current
    val scope = rememberCoroutineScope()
    var passcode by remember(mode) { mutableStateOf("") }
    var wrong by remember(mode) { mutableStateOf(false) }
    fun submit() {
        val entered = passcode
        scope.launch {
            if (vm.platformLocks.unlock(mode, entered)) return@launch onUnlocked()
            wrong = true
            passcode = ""
        }
    }
    Column(modifier, horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        ModeIcon(mode, info, vm.client?.endpoint?.apiBaseUrl, Modifier.size(52.dp).clip(RoundedCornerShape(13.dp)))
        PhoneText("${info.label} 已加密码锁", style = PhoneTypography.sheetTitle)
        SettingsTextField(
            passcode, { passcode = it; wrong = false }, "输入密码", ::submit, Modifier.fillMaxWidth(),
            isError = wrong, keyboardType = KeyboardType.Password,
        )
        if (wrong) PhoneText("密码不对，请重试", style = PhoneTypography.caption, color = tokens.danger)
        PhonePrimaryButton("解锁", ::submit, Modifier.fillMaxWidth())
    }
}

// ------------------------------------------------------------------ 设置 › 平台密码锁

@Composable
internal fun PhonePlatformLocksPage(vm: AppViewModel, onBack: () -> Unit) {
    var editing by remember { mutableStateOf<Mode?>(null) }
    val locks = vm.platformLocks
    SubpageScaffold(SettingsSubpage.LOCKS.title, onBack) {
        ModeGroup.entries.forEach { group ->
            val modes = group.modes(vm.modes)
            if (modes.isEmpty()) return@forEach
            item(key = "group-${group.groupId}") {
                PhoneSectionGroup(title = group.title) {
                    modes.forEachIndexed { i, mode ->
                        if (i > 0) PhoneHairlineDivider()
                        SettingsValueRow(PhoneIcons.Lock, vm.modeInfo(mode).label, if (locks.hasPasscode(mode)) "已加锁" else "未加锁") { editing = mode }
                    }
                }
            }
        }
        item(key = "note") {
            SectionFooter(
                "每个平台单独设密码。进入加锁的平台，或从搜索、片库打开它的内容时要输入密码；解锁后，退出应用或离开超过 5 分钟会重新锁上。" +
                    "本机只保存加盐哈希，不保存密码。忘记密码只能清除应用数据。片库的记录和搜索结果仍会显示标题。",
            )
        }
    }
    editing?.let { PasscodeSheet(vm, it, onDismiss = { editing = null }) }
}

/** Locks a platform, or with its passcode changes or removes it. */
@Composable
private fun PasscodeSheet(vm: AppViewModel, mode: Mode, onDismiss: () -> Unit) {
    val locks = vm.platformLocks
    val label = vm.modeInfo(mode).label
    val hadPasscode = remember(mode) { locks.hasPasscode(mode) }
    PhoneRootSheet {
        PhoneBottomSheet(onDismiss = onDismiss) {
            val sheet = this
            val tokens = MyDouyinColors.current
            val scope = rememberCoroutineScope()
            var current by remember { mutableStateOf("") }
            var next by remember { mutableStateOf("") }
            var again by remember { mutableStateOf("") }
            var error by remember { mutableStateOf("") }
            fun done(message: String) = sheet.dismiss { vm.showToast(message) }
            fun save() {
                scope.launch {
                    error = when {
                        hadPasscode && !locks.matches(mode, current) -> "当前密码不对"
                        next.length < PASSCODE_MIN_LENGTH -> "密码至少 $PASSCODE_MIN_LENGTH 位"
                        next != again -> "两次输入的密码不一样"
                        else -> {
                            locks.setPasscode(mode, next)
                            return@launch done(if (hadPasscode) "已修改「$label」的密码" else "「$label」已加密码锁")
                        }
                    }
                }
            }
            fun remove() {
                scope.launch {
                    if (!locks.matches(mode, current)) {
                        error = "当前密码不对"
                        return@launch
                    }
                    locks.removePasscode(mode)
                    done("已关闭「$label」的密码锁")
                }
            }
            Column(
                Modifier.fillMaxWidth().imePadding().padding(start = 20.dp, end = 20.dp, top = 4.dp, bottom = 20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                PhoneText(if (hadPasscode) "「$label」的密码锁" else "给「$label」加密码锁", style = PhoneTypography.sheetTitle)
                @Composable
                fun field(value: String, hint: String, set: (String) -> Unit) = SettingsTextField(
                    value, { set(it); error = "" }, hint, {}, Modifier.fillMaxWidth(), keyboardType = KeyboardType.Password,
                )
                if (hadPasscode) field(current, "当前密码") { current = it }
                field(next, "新密码（至少 $PASSCODE_MIN_LENGTH 位）") { next = it }
                field(again, "再输一次新密码") { again = it }
                if (error.isNotEmpty()) PhoneText(error, style = PhoneTypography.caption, color = tokens.danger)
                PhonePrimaryButton(if (hadPasscode) "修改密码" else "开启密码锁", ::save, Modifier.fillMaxWidth())
                if (hadPasscode) PhoneSecondaryButton("关闭密码锁", ::remove, Modifier.fillMaxWidth(), height = 44.dp)
            }
        }
    }
}
