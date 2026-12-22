package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.WebDavPatch
import dev.margbug.mydouyin.tv.core.WebDavResult

/** 上传's toast: what the folder holds now, MyTV's subscriptions too once it has any (#1143). */
internal fun webdavUploadedMessage(r: WebDavResult): String = buildString {
    append("已上传到 WebDAV（云端共 ${r.logins} 个登录文件")
    if (r.tvboxSubscriptions > 0) append("、${r.tvboxSubscriptions} 个影视订阅源")
    append("）")
}

/** 恢复's toast: what this device took in. */
internal fun webdavRestoredMessage(r: WebDavResult): String =
    "已从 WebDAV 恢复 ${r.logins} 个登录文件" + if (r.tvboxSubscriptions > 0) "、${r.tvboxSubscriptions} 个影视订阅源" else ""

/** The colors of the screen holding [WebDavSyncSection]. */
internal data class WebDavColors(val text: Color, val dim: Color, val faint: Color, val field: Color, val accent: Color)

/**
 * WebDAV 云同步 (#779, #1143): the folder, its account and the passphrase that seals this device's
 * logins, then 测试连接, 上传 and 恢复, MyTV's subscriptions along with them. A desktop restores the same folder from its
 * 设置 → WebDAV 云同步, off the LAN too. [button] draws each action in the holding screen's style.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun WebDavSyncSection(
    vm: AppViewModel,
    colors: WebDavColors,
    button: @Composable (label: String, onClick: () -> Unit) -> Unit,
) {
    val v = vm.webdav
    LaunchedEffect(Unit) { vm.loadWebDav() }
    var url by rememberSaveable(v.url) { mutableStateOf(v.url) }
    var dir by rememberSaveable(v.dir) { mutableStateOf(v.dir) }
    var user by rememberSaveable(v.user) { mutableStateOf(v.user) }
    var password by remember { mutableStateOf("") }
    var passphrase by remember { mutableStateOf("") }
    var localPassword by remember { mutableStateOf("") }
    fun run(action: String) {
        vm.runWebDav(
            action,
            WebDavPatch(
                url = url.trim(),
                dir = dir.trim(),
                user = user.trim(),
                password = password.ifEmpty { null },
                passphrase = passphrase.takeIf { it.isNotEmpty() && (action == "upload" || action == "restore" || action == "test") },
            ),
        )
        password = ""
        if (!action.startsWith("settings")) passphrase = ""
    }
    Column(verticalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
        Text("本地设置", style = MaterialTheme.typography.titleMedium, color = colors.text)
        Text("保存主题、默认倍速、平台显隐和弹幕等偏好，不含账号和密码。导入会替换文件中对应的设置。", style = MaterialTheme.typography.bodySmall, color = colors.dim)
        BackupButtons(vm, button)
        Text("加密登录会话", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleMedium, color = colors.text)
        Text("单独保存为 .mydouyin-sessions 文件。导入时需使用相同口令。", style = MaterialTheme.typography.bodySmall, color = colors.dim)
        WebDavField("会话口令", localPassword, "至少 8 个字符，不在设备上保存", colors, secret = true) { localPassword = it }
        BackupButtons(vm, button, localPassword) { localPassword = "" }
        if (LocalIsTv.current) Text("电视没有系统文件选择器时，可使用下方 WebDAV 同步。", style = MaterialTheme.typography.bodySmall, color = colors.dim)
        Text("WebDAV 云同步", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleMedium, color = colors.text)
        Text("手机和电视填写同一个 WebDAV 目录。只同步安卓设置无需账号口令。", style = MaterialTheme.typography.bodySmall, color = colors.dim)
        WebDavField("地址", url, "https://dav.jianguoyun.com/dav/MyDouyin/", colors, KeyboardType.Uri) { url = it }
        WebDavField("目录", dir, "留空，或和电脑上填的一样", colors) { dir = it }
        WebDavField("用户名", user, "WebDAV 用户名", colors, KeyboardType.Email) { user = it }
        WebDavField("密码", password, if (v.passwordSet) "已保存，留空不改" else "坚果云填第三方应用密码", colors, secret = true) { password = it }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            button(if (vm.webdavBusy == "test") "连接中…" else "测试连接") { run("test") }
            button(if (vm.webdavBusy == "settingsUpload") "上传中…" else "只上传设置") { run("settingsUpload") }
            button(if (vm.webdavBusy == "settingsRestore") "恢复中…" else "只恢复设置") { run("settingsRestore") }
        }
        Text("账号与影视源", Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleMedium, color = colors.text)
        Text("账号用口令加密后上传，影视订阅源也会同步。电脑可用同一目录和口令恢复。", style = MaterialTheme.typography.bodySmall, color = colors.dim)
        WebDavField("账号口令", passphrase, if (v.passphraseSet) "已保存，留空不改" else "至少 8 个字符，各设备填同一个", colors, secret = true) { passphrase = it }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            val busy = vm.webdavBusy
            button(if (busy == "upload") "上传中…" else "上传账号与影视源") { run("upload") }
            button(if (busy == "restore") "恢复中…" else "恢复账号与影视源") { run("restore") }
        }
    }
}

@Composable
private fun WebDavField(
    label: String,
    value: String,
    placeholder: String,
    colors: WebDavColors,
    keyboard: KeyboardType = KeyboardType.Text,
    secret: Boolean = false,
    onValueChange: (String) -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(label, style = MaterialTheme.typography.bodySmall, color = colors.dim)
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .background(colors.field, RoundedCornerShape(10.dp))
                .padding(horizontal = 14.dp, vertical = 10.dp),
            contentAlignment = Alignment.CenterStart,
        ) {
            BasicTextField(
                value = value,
                onValueChange = { onValueChange(it.take(512)) },
                modifier = Modifier.fillMaxWidth().heightIn(min = 24.dp),
                singleLine = true,
                textStyle = MaterialTheme.typography.bodyMedium.copy(color = colors.text),
                cursorBrush = SolidColor(colors.accent),
                visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
                keyboardOptions = KeyboardOptions(
                    keyboardType = if (secret) KeyboardType.Password else keyboard,
                    imeAction = ImeAction.Next,
                    autoCorrectEnabled = false,
                ),
                decorationBox = { field ->
                    Box(contentAlignment = Alignment.CenterStart) {
                        if (value.isEmpty()) Text(placeholder, style = MaterialTheme.typography.bodyMedium, color = colors.faint, maxLines = 1)
                        field()
                    }
                },
            )
        }
    }
}
