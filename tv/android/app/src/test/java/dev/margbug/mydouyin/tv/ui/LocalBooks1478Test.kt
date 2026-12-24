package dev.margbug.mydouyin.tv.ui

import android.net.Uri
import android.speech.tts.TextToSpeech
import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper
import org.robolectric.shadows.ShadowTextToSpeech

/** #1478: TXT and EPUB files import onto the shelf, and read aloud in the system voice, on TV too. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class LocalBooks1478Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val shelf = CopyOnWriteArrayList<MediaCard>()
    private val book = MediaCard(Mode.FANQIE, "src:local-txt:ab12", title = "孤舟记")

    @Before
    fun setUp() {
        core.start()
        core.route = { req, _ ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes" -> PhoneTestCore.json("""{"modes":[{"id":"fanqie","label":"番茄小说","ready":true,"capabilities":["search"]}]}""")
                "/api/v1/modes/fanqie/channels" -> PhoneTestCore.json("""{"channels":[{"id":"shelf","title":"书架","kind":"grid"}]}""")
                "/api/v1/modes/fanqie/feed" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = shelf.toList())))
                "/api/v1/fanqie/books" -> {
                    shelf += book
                    PhoneTestCore.json(CoreJson.encodeToString(book))
                }
                "/api/v1/modes/fanqie/chapter" -> if (url.queryParameter("item") == "2") {
                    PhoneTestCore.json("""{"bookId":"${book.id}","itemId":"2","title":"第二章","index":1,"total":2,"prevId":"1","paragraphs":["雨来了。"],"bookStatus":"已完结"}""")
                } else {
                    PhoneTestCore.json("""{"bookId":"${book.id}","itemId":"1","title":"第一章","index":0,"total":2,"nextId":"2","paragraphs":["风停了。"],"bookStatus":"已完结"}""")
                }
                else -> null
            }
        }
    }

    @After
    fun tearDown() = core.stop()

    private fun pump() = repeat(4) {
        compose.idleMain()
        ShadowLooper.idleMainLooper()
    }

    private fun show(tv: Boolean): AppViewModel {
        val vm = core.readyVm(Mode.FANQIE)
        core.setState(vm, "modes", listOf(ModeInfo(Mode.FANQIE, label = "番茄小说", ready = true, capabilities = listOf("search"))))
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides tv) {
                Box(if (tv) Modifier.size(960.dp, 540.dp) else Modifier) { AppRoot(vm) }
            }
        }
        compose.runMain { vm.intent(UiIntent.EnterContent) }
        core.await { vm.feeds[vm.feedKey(Mode.FANQIE, "shelf")]?.load is Load.Ready }
        pump()
        return vm
    }

    private fun importsOntoTheShelf(tv: Boolean) {
        val vm = show(tv)
        compose.onNodeWithText("导入本地书").assertIsDisplayed()
        val file = File(compose.activity.cacheDir, "孤舟记.txt").apply { writeText("第一章\n风停了。") }
        compose.runMain { vm.importLocalBooks(listOf(Uri.fromFile(file))) }
        core.await { !vm.importingBooks && vm.feeds[vm.feedKey(Mode.FANQIE, "shelf")]?.load?.valueOrNull?.items?.size == 1 }
        pump()
        val (request, body) = core.requests.single { it.first.requestUrl!!.encodedPath == "/api/v1/fanqie/books" }
        assertEquals("孤舟记.txt", request.requestUrl!!.queryParameter("name"))
        assertEquals("第一章\n风停了。", body)
        compose.onNodeWithText("孤舟记").assertIsDisplayed()
    }

    @Test
    fun tvImportsOntoTheShelf() = importsOntoTheShelf(tv = true)

    @Test
    @Config(qualifiers = "w390dp-h844dp-port-xhdpi")
    fun phoneImportsOntoTheShelf() = importsOntoTheShelf(tv = false)

    @Test
    fun tvReadsAloudIntoTheNextChapter() {
        ShadowTextToSpeech.addLanguageAvailability(java.util.Locale.SIMPLIFIED_CHINESE)
        val vm = core.readyVm(Mode.FANQIE)
        compose.runMain { vm.openReader(book) }
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) { (vm.remote as? RemoteState.Reader)?.let { ReaderScreen(vm, it) } }
        }
        core.await { vm.reader?.chapter is Load.Ready }
        compose.runMain { vm.intent(UiIntent.OpenReaderMenu) }
        pump()
        compose.onNodeWithText("系统语音听书").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("朗读音色").assertDoesNotExist()
        compose.onNodeWithText("开始听书").performScrollTo().performClick()
        pump()
        val tts = shadowOf(ShadowTextToSpeech.getLastTextToSpeechInstance())
        compose.runMain { tts.onInitListener.onInit(TextToSpeech.SUCCESS) }
        // The shadow ends each paragraph by itself.
        core.await { tts.spokenTextList.size == 2 }
        assertEquals(listOf("风停了。", "雨来了。"), tts.spokenTextList)
        assertEquals("2", vm.reader?.chapter?.valueOrNull?.itemId)
        assertFalse(core.paths().any { it.startsWith("/api/v1/fanqie/audio") })
    }
}
