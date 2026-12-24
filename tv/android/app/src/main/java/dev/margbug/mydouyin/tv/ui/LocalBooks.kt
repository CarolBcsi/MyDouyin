package dev.margbug.mydouyin.tv.ui

import android.content.ActivityNotFoundException
import android.content.ContentResolver
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts.OpenMultipleDocuments
import androidx.compose.runtime.Composable
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import okhttp3.MediaType
import okhttp3.RequestBody
import okio.BufferedSink
import okio.source

/** A book imported from a file (#1478); the core's fq.BookRef names them so. 番茄's voices do not read it. */
internal val MediaCard.isLocalBook: Boolean get() = source == Mode.FANQIE && id.startsWith("src:local-txt:")

/** Picks TXT and EPUB files with the system's file picker and imports them. */
@Composable
internal fun rememberLocalBookPicker(vm: AppViewModel): () -> Unit {
    val open = rememberLauncherForActivityResult(OpenMultipleDocuments()) { vm.importLocalBooks(it) }
    return {
        try {
            open.launch(arrayOf("*/*")) // many file managers do not know EPUB's type
        } catch (_: ActivityNotFoundException) {
            vm.showToast("未找到系统文件选择器，请先安装文件管理器")
        } catch (_: SecurityException) {
            vm.showToast("无法打开系统文件选择器，请检查权限")
        }
    }
}

/** The file's name, given the extension its type implies when the provider leaves it out. */
internal fun ContentResolver.bookFileName(uri: Uri): String {
    val name = query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
        if (it.moveToFirst()) it.getString(0) else null
    } ?: uri.lastPathSegment?.substringAfterLast('/').orEmpty()
    if (name.endsWith(".txt", ignoreCase = true) || name.endsWith(".epub", ignoreCase = true)) return name
    return name + when (getType(uri)) {
        "application/epub+zip" -> ".epub"
        "text/plain" -> ".txt"
        else -> ""
    }
}

/** Streams the document, so a large book never sits in memory. */
internal class DocumentBody(private val resolver: ContentResolver, private val uri: Uri) : RequestBody() {
    override fun contentType(): MediaType? = null
    override fun writeTo(sink: BufferedSink) {
        val input = resolver.openInputStream(uri) ?: throw java.io.FileNotFoundException("无法读取文件")
        input.source().use { sink.writeAll(it) }
    }
}
