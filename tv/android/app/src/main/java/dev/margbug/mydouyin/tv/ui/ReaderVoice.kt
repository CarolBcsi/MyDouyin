package dev.margbug.mydouyin.tv.ui

import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import dev.margbug.mydouyin.tv.core.ReadChapter
import dev.margbug.mydouyin.tv.player.NativeTtsController
import dev.margbug.mydouyin.tv.player.TtsState
import dev.margbug.mydouyin.tv.remote.UiIntent

/** Reads the open book aloud in the system voice, chapter after chapter. */
internal class ReaderVoice(private val context: Context, private val vm: AppViewModel) {
    private var tts by mutableStateOf<NativeTtsController?>(null)
    /** The chapter to read once it loads. */
    private var continueAt: String? = null

    val state: TtsState get() = tts?.state ?: TtsState()
    val speaking: Boolean get() = state.isSpeaking

    /** Stops, or reads from the paragraph in view and closes the menu. */
    fun toggle() {
        val chapter = vm.reader?.chapter?.valueOrNull
        if (speaking) return stop()
        if (chapter == null || chapter.paragraphs.none { it.isNotBlank() }) return vm.showToast("本章没有可朗读的正文")
        val voice = tts ?: NativeTtsController.create(context) { vm.showToast("朗读失败，请检查系统中文语音包") }
        tts = voice
        voice.onChapterFinished = ::next
        voice.speak(chapter.paragraphs, vm.readerAnchor.paragraphIndex)
        vm.intent(UiIntent.CloseReaderMenu)
    }

    fun stop() {
        continueAt = null
        tts?.stop()
    }

    fun cycleRate() { tts?.cycleRate() }

    fun release() { tts?.release() }

    private fun next() {
        if (vm.sleepTimer.onMediaEnded()) return
        val next = vm.reader?.chapter?.valueOrNull?.nextId.orEmpty()
        if (next.isEmpty()) return vm.showToast("已读完最新章节")
        continueAt = next
        vm.turnChapter(1, atEnd = false)
    }

    /** The reader shows [chapter]: goes on if it is the one waited for, else falls silent. */
    fun onChapter(chapter: Load<ReadChapter>) {
        if (speaking) tts?.stop()
        val ch = chapter.valueOrNull
        if (ch != null && continueAt == ch.itemId && ch.paragraphs.any { it.isNotBlank() }) tts?.speak(ch.paragraphs, 0)
        if (chapter !is Load.Loading) continueAt = null
    }
}

@Composable
internal fun rememberReaderVoice(vm: AppViewModel, reader: ReaderUi): ReaderVoice {
    val context = LocalContext.current
    val voice = remember(reader.book.id) { ReaderVoice(context, vm) }
    DisposableEffect(voice) { onDispose { voice.release() } }
    LaunchedEffect(vm.sleepTimer.state.isExpired) { if (vm.sleepTimer.state.isExpired) voice.stop() }
    LaunchedEffect(reader.gen, reader.chapter) { voice.onChapter(reader.chapter) }
    return voice
}
