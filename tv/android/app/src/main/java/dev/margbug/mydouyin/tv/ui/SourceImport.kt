package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.ImportSourcesResult
import java.nio.charset.Charset

/** Whether [text] is one address, added as it always was, rather than a list or a configuration to import (#1514). */
internal fun isOneSourceAddress(text: String): Boolean {
    val t = text.trim()
    return (t.startsWith("http://", ignoreCase = true) || t.startsWith("https://", ignoreCase = true)) &&
        t.none { it.isWhitespace() || it == '|' || it == '｜' }
}

/** A subscription file's text: UTF-8, or the GBK that Windows editors save. */
internal fun sourceFileText(bytes: ByteArray): String = try {
    bytes.decodeToString(throwOnInvalidSequence = true)
} catch (_: CharacterCodingException) {
    String(bytes, Charset.forName("GB18030"))
}.removePrefix("\uFEFF")

/** What became of an import, in one line. */
internal fun importSummary(r: ImportSourcesResult): String {
    val parts = listOfNotNull(
        r.added.size.takeIf { it > 0 }?.let { "已添加 $it 个订阅" },
        r.duplicates.takeIf { it > 0 }?.let { "$it 个重复已跳过" },
        r.failed.size.takeIf { it > 0 }?.let { "$it 个失败" },
    )
    return parts.joinToString("，").ifEmpty { "没有识别到订阅" }
}

/** The summary with the subscriptions that failed, and why, under it. */
internal fun importReport(r: ImportSourcesResult): String {
    val shown = r.failed.take(MAX_FAILURES_SHOWN).map { "${it.name}：${it.message}" }
    val rest = (r.failed.size - shown.size).takeIf { it > 0 }?.let { "……还有 $it 个" }
    return (listOf(importSummary(r)) + shown + listOfNotNull(rest)).joinToString("\n")
}

private const val MAX_FAILURES_SHOWN = 5
