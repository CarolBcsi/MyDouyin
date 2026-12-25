package dev.margbug.mydouyin.tv.ui

import android.app.Activity
import android.content.Intent
import android.net.Uri
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import dev.margbug.mydouyin.tv.core.AddSourceRequest
import dev.margbug.mydouyin.tv.core.AddSourceResult
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.ImportSourceFailure
import dev.margbug.mydouyin.tv.core.ImportSourcesRequest
import dev.margbug.mydouyin.tv.core.ImportSourcesResult
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.phone.AddSourceSheet
import java.io.ByteArrayInputStream
import java.nio.charset.Charset
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** Several subscriptions at once, pasted or from a file (#1514). What a text names is the core's to read, and tested there. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class SourceImport1514Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val multi = """{"urls":[{"name":"甲","url":"https://a.example/1"},{"name":"乙","url":"https://b.example/2"}]}"""
    private var result = ImportSourcesResult(added = listOf(AddSourceResult("1", "sub", "甲"), AddSourceResult("2", "sub", "乙")))
    private var dismissed = false

    @After fun stop() = core.stop()

    private fun open(): AppViewModel {
        core.route = { req, _ ->
            if (req.requestUrl!!.encodedPath == "/api/v1/tvbox/sources/import") PhoneTestCore.json(CoreJson.encodeToString(ImportSourcesResult.serializer(), result)) else null
        }
        core.start()
        val vm = core.readyVm(Mode.TVBOX)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AddSourceSheet(vm) { dismissed = true } } }
        compose.onNodeWithText("TVBox 订阅").performClick()
        return vm
    }

    private fun paste(text: String) {
        compose.onAllNodes(hasSetTextAction())[1].performTextInput(text)
        compose.onNodeWithText("添加").performClick()
    }

    private fun posted(path: String) = core.requests.filter { (r, _) -> r.method == "POST" && r.requestUrl!!.encodedPath == path }.map { it.second }
    private fun imported() = posted("/api/v1/tvbox/sources/import").map { CoreJson.decodeFromString(ImportSourcesRequest.serializer(), it).text }

    @Test fun aPastedListIsImportedWhole() {
        val vm = open()
        paste(multi)
        core.await { dismissed }
        assertEquals(listOf(multi), imported())
        assertEquals("已添加 2 个订阅", vm.toast?.message)
    }

    @Test fun oneAddressIsAddedAsBefore() {
        open()
        paste("https://a.example/1")
        core.await { dismissed }
        assertEquals(listOf("https://a.example/1"), posted("/api/v1/tvbox/sources").map { CoreJson.decodeFromString(AddSourceRequest.serializer(), it).url })
        assertTrue(imported().isEmpty())
    }

    @Test fun aFileIsImportedAndTheFailuresStayOnTheSheet() {
        result = result.copy(duplicates = 1, failed = listOf(ImportSourceFailure("坏源", "订阅站点返回 HTTP 404。")))
        open()
        val uri = Uri.parse("content://test/sources.json")
        shadowOf(compose.activity.contentResolver).registerInputStream(uri, ByteArrayInputStream("\uFEFF$multi".toByteArray()))
        compose.onNodeWithText("导入文件（.json / .txt）").performClick()
        val activity = shadowOf(compose.activity)
        val picker = activity.nextStartedActivityForResult.intent
        assertEquals(Intent.ACTION_OPEN_DOCUMENT, picker.action)
        compose.runMain { activity.receiveResult(picker, Activity.RESULT_OK, Intent().setData(uri)) }
        core.await { imported().isNotEmpty() }
        assertEquals("the mark a Windows editor leaves is dropped", listOf(multi), imported())
        compose.waitUntil(5_000) {
            compose.onAllNodes(androidx.compose.ui.test.hasText("已添加 2 个订阅，1 个重复已跳过，1 个失败\n坏源：订阅站点返回 HTTP 404。")).fetchSemanticsNodes().isNotEmpty()
        }
        assertFalse(dismissed)
    }

    @Test fun textsAndReports() {
        for (one in listOf("https://a.example/tv.json", " http://a.example/x?a=1,2 \n")) assertTrue(one, isOneSourceAddress(one))
        for (many in listOf("https://a.example\nhttps://b.example", "甲,https://a.example", multi, "https://a.example|UA", "")) assertFalse(many, isOneSourceAddress(many))
        assertEquals("甲,https://a.example", sourceFileText("甲,https://a.example".toByteArray(Charset.forName("GBK"))))
        assertEquals("没有识别到订阅", importSummary(ImportSourcesResult()))
        assertEquals("3 个重复已跳过", importSummary(ImportSourcesResult(duplicates = 3)))
        val report = importReport(ImportSourcesResult(failed = List(7) { ImportSourceFailure("源$it", "超时") }))
        assertEquals(listOf("7 个失败", "源0：超时", "源4：超时", "……还有 2 个"), report.lines().let { listOf(it[0], it[1], it[5], it[6]) })
    }
}
