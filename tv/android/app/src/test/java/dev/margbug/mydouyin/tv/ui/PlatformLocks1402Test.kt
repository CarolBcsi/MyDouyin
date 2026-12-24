package dev.margbug.mydouyin.tv.ui

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.ui.phone.PhonePlatformLocksPage
import java.time.Duration
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowSystemClock

/** 平台密码锁 (#1402): a platform's own passcode, asked for on the way into it and kept only as a hash. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PlatformLocks1402Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val stored get() = compose.activity.application.getSharedPreferences("platform_locks", Context.MODE_PRIVATE)

    @Before fun setUp() {
        core.start()
        stored.edit().clear().commit()
        core.route = { req, _ ->
            val path = req.requestUrl!!.encodedPath
            when {
                path.endsWith("/channels") -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"首页","kind":"grid"}]}""")
                path.endsWith("/feed") -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = listOf(MediaCard(Mode.BILI, "b1", "加锁平台的视频")))))
                else -> null
            }
        }
    }

    @After fun tearDown() = core.stop()

    private fun lock(vm: AppViewModel, mode: Mode, passcode: String) {
        compose.runMain { runBlocking { vm.platformLocks.setPasscode(mode, passcode) } }
    }

    private fun enter(passcode: String) {
        compose.onNode(hasSetTextAction()).performTextInput(passcode)
        compose.onNodeWithText("解锁").performClick()
    }

    @Test fun aPasscodeIsKeptAsASaltedHash() {
        val hash = hashPasscode("2580")
        assertFalse("2580" in hash)
        assertNotEquals("a salt of its own each time", hash, hashPasscode("2580"))
        assertTrue(passcodeMatches("2580", hash))
        assertFalse(passcodeMatches("2581", hash))
        assertFalse("a damaged record opens nothing", passcodeMatches("2580", "x"))
    }

    @Test fun aLockedPlatformAsksOnTheWayInAndAgainAfterFiveMinutesAway() {
        val vm = core.readyVm(Mode.YOUTUBE)
        lock(vm, Mode.BILI, "2580")
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        compose.runMain { vm.chooseMode(Mode.BILI) }
        compose.onNodeWithText("已加密码锁", substring = true).assertIsDisplayed()
        compose.onNodeWithText("加锁平台的视频").assertDoesNotExist()
        compose.saveUiCapture("1402-android-locked")

        enter("0000")
        core.await { compose.onAllNodesWithText("密码不对，请重试").fetchSemanticsNodes().isNotEmpty() }
        enter("2580")
        core.await { compose.onAllNodesWithText("加锁平台的视频").fetchSemanticsNodes().isNotEmpty() }

        compose.runMain { vm.chooseMode(Mode.YOUTUBE); vm.chooseMode(Mode.BILI) }
        assertFalse("open for the rest of the visit", vm.platformLocks.isLocked(Mode.BILI))
        fun away(minutes: Long) = compose.runMain {
            vm.onStop()
            ShadowSystemClock.advanceBy(Duration.ofMinutes(minutes))
            vm.onStart()
        }
        away(4)
        assertFalse(vm.platformLocks.isLocked(Mode.BILI))
        away(5)
        compose.onNodeWithText("已加密码锁", substring = true).assertIsDisplayed()

        val restarted = PlatformLocks(stored)
        assertTrue("a restart locks it too", restarted.isLocked(Mode.BILI))
        assertFalse(restarted.isLocked(Mode.YOUTUBE))
    }

    @Test fun aWorkOfALockedPlatformOpenedElsewhereWaitsForThePasscode() {
        val vm = core.readyVm(Mode.YOUTUBE)
        lock(vm, Mode.BILI, "2580")
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        compose.runMain { vm.openDetail(MediaCard(Mode.BILI, "b1", "加锁平台的视频")) }
        assertNull(vm.detail)
        enter("2580")
        core.await { vm.remote == RemoteState.DetailSheet && vm.detail?.card?.id == "b1" }
        assertNull(vm.unlockRequest)
    }

    @Test fun settingsLockAPlatformAndOnlyItsPasscodeChangesOrRemovesIt() {
        val vm = core.readyVm(Mode.YOUTUBE)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { PhonePlatformLocksPage(vm) {} } }
        fun matches(passcode: String) = runBlocking { vm.platformLocks.matches(Mode.BILI, passcode) }
        fun open() {
            core.await { compose.onAllNodes(hasSetTextAction()).fetchSemanticsNodes().isEmpty() }
            compose.onNodeWithText(vm.modeInfo(Mode.BILI).label).performClick()
        }
        fun submit(button: String, vararg fields: String) {
            fields.forEachIndexed { i, text -> compose.onAllNodes(hasSetTextAction())[i].performTextReplacement(text) }
            compose.onNodeWithText(button).performClick()
        }
        fun says(text: String) = core.await { compose.onAllNodesWithText(text).fetchSemanticsNodes().isNotEmpty() }

        open()
        submit("开启密码锁", "258", "258")
        says("密码至少 4 位")
        submit("开启密码锁", "2580", "2581")
        says("两次输入的密码不一样")
        compose.saveUiCapture("1402-android-passcode")
        assertFalse(vm.platformLocks.hasPasscode(Mode.BILI))
        submit("开启密码锁", "2580", "2580")
        core.await { vm.platformLocks.isLocked(Mode.BILI) }
        says("已加锁")

        open()
        submit("修改密码", "0000", "1111", "1111")
        says("当前密码不对")
        assertTrue(matches("2580"))
        submit("修改密码", "2580", "1111", "1111")
        core.await { matches("1111") }

        open()
        submit("关闭密码锁", "2580")
        says("当前密码不对")
        submit("关闭密码锁", "1111")
        core.await { !vm.platformLocks.hasPasscode(Mode.BILI) }
        assertTrue(stored.all.isEmpty())
    }
}
