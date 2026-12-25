package dev.margbug.mydouyin.tv.ui

import android.content.ActivityNotFoundException
import android.content.ContentResolver
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts.CreateDocument
import androidx.activity.result.contract.ActivityResultContracts.OpenDocument
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.runtime.Composable
import androidx.compose.ui.unit.dp
import java.io.ByteArrayOutputStream

internal fun ContentResolver.readBackup(uri: Uri, maxMiB: Int): String =
    readDocument(uri, maxMiB, "备份文件").decodeToString(throwOnInvalidSequence = true)

/** The bytes of the document picked; [what] names it in errors. */
internal fun ContentResolver.readDocument(uri: Uri, maxMiB: Int, what: String): ByteArray {
    val input = openInputStream(uri) ?: error("无法读取$what")
    val bytes = ByteArrayOutputStream()
    input.use {
        val buffer = ByteArray(DEFAULT_BUFFER_SIZE)
        while (true) {
            val n = it.read(buffer)
            if (n < 0) break
            require(bytes.size() + n <= maxMiB * 1024 * 1024) { "${what}超过 $maxMiB MB" }
            bytes.write(buffer, 0, n)
        }
    }
    return bytes.toByteArray()
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun BackupButtons(
    vm: AppViewModel,
    button: @Composable (String, () -> Unit) -> Unit,
    password: String? = null,
    clearPassword: () -> Unit = {},
) {
    val sessions = password != null
    val name = if (sessions) "登录会话" else "设置"
    val create = rememberLauncherForActivityResult(CreateDocument(if (sessions) "application/octet-stream" else "application/json")) { uri ->
        if (uri != null) vm.backupDocument(uri, true, password)
        clearPassword()
    }
    val open = rememberLauncherForActivityResult(OpenDocument()) { uri ->
        if (uri != null) vm.backupDocument(uri, false, password)
        clearPassword()
    }
    fun pick(export: Boolean) {
        if (password != null && password.codePointCount(0, password.length) < 8) {
            vm.showToast("请先输入至少 8 个字符的会话口令")
            return
        }
        try {
            if (export) create.launch(if (sessions) "MyDouyin.mydouyin-sessions" else "mydouyin-settings.json")
            else open.launch(arrayOf("*/*"))
        } catch (_: ActivityNotFoundException) {
            vm.showToast("未找到系统文件选择器，请安装支持文档选择的文件管理器，或使用下方 WebDAV")
        } catch (_: SecurityException) {
            vm.showToast("无法访问系统文件选择器，请检查权限或使用下方 WebDAV")
        }
    }
    FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        button("导出$name") { pick(true) }
        button("导入$name") { pick(false) }
    }
}
