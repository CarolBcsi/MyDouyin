package dev.margbug.mydouyin.tv.ui

import android.app.Activity
import android.content.Intent
import android.net.Uri
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.theme.AppThemeMode
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AndroidBackup758Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)

    @After fun stop() = core.stop()

    @Test fun settingsUseSystemDocumentsAndSeparateWebDavActions() {
        core.start()
        core.route = { req, body ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/backup/settings/export" -> if (body.contains("light")) PhoneTestCore.json("\"backup\"") else null
                "/api/v1/backup/settings/import" -> if (body.contains("backup")) PhoneTestCore.json("""{"theme":"dark","defaultSpeed":1.5}""") else null
                "/api/v1/webdav/settings/restore" -> PhoneTestCore.json("""{"theme":"system"}""")
                else -> null
            }
        }
        val vm = core.readyVm(Mode.BILI)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        compose.runMain { vm.chooseThemeMode(AppThemeMode.LIGHT); vm.showPage(Page.COMPANION) }
        compose.onNodeWithText("导出设置").performScrollTo()
        compose.onNodeWithText("只上传设置").performScrollTo()
        compose.saveUiCapture("backup")
        val activity = shadowOf(compose.activity)
        val resolver = shadowOf(compose.activity.contentResolver)
        val uri = Uri.parse("content://test/settings.json")
        val out = ByteArrayOutputStream()
        resolver.registerOutputStream(uri, out)
        fun select(label: String, action: String) {
            compose.onNodeWithText(label).performScrollTo().performClick()
            val picker = activity.nextStartedActivityForResult.intent
            assertEquals(action, picker.action)
            compose.runMain { activity.receiveResult(picker, Activity.RESULT_OK, Intent().setData(uri)) }
        }
        select("导出设置", Intent.ACTION_CREATE_DOCUMENT)
        core.await { out.toString() == "backup" }
        resolver.registerInputStream(uri, ByteArrayInputStream(out.toByteArray()))
        select("导入设置", Intent.ACTION_OPEN_DOCUMENT)
        core.await { vm.themeMode == AppThemeMode.DARK && vm.settings.defaultSpeed.toDouble() == 1.5 }
        // Scroll past the actions so the floating bottom bar doesn't cover the tap target.
        compose.onNodeWithText("恢复账号与影视源").performScrollTo()
        compose.onNodeWithText("只上传设置").assertIsDisplayed().performClick()
        core.await { vm.webdavBusy.isEmpty() && core.paths().contains("/api/v1/webdav/settings/upload") }
        compose.onNodeWithText("只恢复设置").assertIsDisplayed().performClick()
        core.await { vm.themeMode == AppThemeMode.SYSTEM }
        assertEquals(emptyList<String>(), core.paths().filter { it == "/api/v1/webdav/upload" || it == "/api/v1/webdav/restore" })
    }
}
