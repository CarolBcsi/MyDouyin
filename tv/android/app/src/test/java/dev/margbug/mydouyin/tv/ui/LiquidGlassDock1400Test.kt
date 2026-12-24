package dev.margbug.mydouyin.tv.ui

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.unit.width
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.designsystem.BlackHoleDarkTokens
import dev.margbug.mydouyin.tv.ui.designsystem.PorcelainLightTokens
import dev.margbug.mydouyin.tv.ui.designsystem.glassBlurs
import dev.margbug.mydouyin.tv.ui.designsystem.glassTint
import dev.margbug.mydouyin.tv.ui.designsystem.lens
import dev.margbug.mydouyin.tv.ui.phone.DOCK_CAPSULE_TAG
import dev.margbug.mydouyin.tv.ui.phone.PHONE_DOCK_TAG
import dev.margbug.mydouyin.tv.ui.theme.AppThemeMode
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/** 液态玻璃底栏 (#1400): the phone's tab bar in both themes, with and without the blur, and the capsule on its way. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class LiquidGlassDock1400Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)

    @Before fun setUp() {
        core.start()
        core.route = { req, _ ->
            val path = req.requestUrl!!.encodedPath
            when {
                path.endsWith("/channels") -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"首页","kind":"grid"}]}""")
                path.endsWith("/feed") -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = List(30) { MediaCard(Mode.BILI, "b$it", "作品 $it", aspect = Aspect.LANDSCAPE) })))
                else -> null
            }
        }
    }

    @After fun tearDown() = core.stop()

    private fun open(theme: AppThemeMode, glass: Boolean = true): AppViewModel {
        val vm = core.readyVm(Mode.BILI)
        compose.runMain {
            vm.chooseThemeMode(theme)
            vm.chooseLiquidGlassDock(glass)
        }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.feeds["bili/home"]?.load is Load.Ready }
        return vm
    }

    private fun capsule() = compose.onNodeWithTag(DOCK_CAPSULE_TAG).getUnclippedBoundsInRoot()
    private fun scrollTo(title: String) = compose.onAllNodes(hasScrollToNodeAction()).onFirst().performScrollToNode(hasText(title))

    /** The bar's own pixels. */
    private fun dock(): IntArray {
        val image = compose.onNodeWithTag(PHONE_DOCK_TAG).captureToImage().asAndroidBitmap()
        return IntArray(image.width * image.height).also { image.getPixels(it, 0, image.width, 0, 0, image.width, image.height) }
    }

    private fun showsThePageThroughIt(shot: String, theme: AppThemeMode) {
        open(theme)
        scrollTo("作品 12")
        val before = dock()
        compose.saveUiCapture(shot)
        scrollTo("作品 21")
        assertFalse("another page behind shows another picture", before.contentEquals(dock()))
    }

    @Test fun lightGlassShowsThePageThroughIt() = showsThePageThroughIt("1400-light", AppThemeMode.LIGHT)

    @Test fun darkGlassShowsThePageThroughIt() = showsThePageThroughIt("1400-dark", AppThemeMode.DARK)

    @Test
    @Config(sdk = [30])
    fun beforeAndroid12TheBarIsFrostedWithoutABlur() = showsThePageThroughIt("1400-android11", AppThemeMode.DARK)

    @Test fun theCapsuleStretchesToTheChosenTabAndSettlesUnderIt() {
        open(AppThemeMode.LIGHT)
        val from = capsule()
        compose.mainClock.autoAdvance = false
        compose.onNodeWithText("设置").performClick()
        var widest = from.width
        repeat(60) {
            compose.mainClock.advanceTimeByFrame()
            widest = maxOf(widest, capsule().width)
            if (it == 8) compose.saveUiCapture("1400-moving")
        }
        compose.mainClock.autoAdvance = true
        compose.waitForIdle()
        val to = capsule()
        assertTrue("it stretched from ${from.width} to $widest on the way", widest > from.width * 1.3f)
        assertEquals("and is a tab wide again", from.width.value, to.width.value, 1f)
        val tab = compose.onNode(hasText("设置") and SemanticsMatcher.keyIsDefined(SemanticsProperties.Selected)).assertIsSelected().getUnclippedBoundsInRoot()
        assertEquals("under 设置", tab.left.value, to.left.value, 1f)
    }

    @Test fun theSwitchBringsThePlainBarBackAndIsKept() {
        val vm = open(AppThemeMode.LIGHT, glass = false)
        compose.saveUiCapture("1400-off")
        compose.runMain { vm.showPage(Page.SETTINGS) }
        compose.onAllNodes(hasScrollToNodeAction()).onFirst().performScrollToNode(hasText("液态玻璃底栏"))
        compose.onNodeWithText("液态玻璃底栏").performClick()
        assertTrue(vm.liquidGlassDock)
        assertTrue(compose.activity.application.getSharedPreferences("browsing", Context.MODE_PRIVATE).getBoolean("liquidGlassDock", false))
    }

    @Test fun labelsStayReadableOverTheBrightestAndDarkestPages() {
        fun contrast(a: Color, b: Color): Float {
            val (hi, lo) = listOf(a.luminance(), b.luminance()).sortedDescending()
            return (hi + 0.05f) / (lo + 0.05f)
        }
        for (tokens in listOf(PorcelainLightTokens, BlackHoleDarkTokens)) for (page in listOf(Color.White, Color.Black)) for (blurred in listOf(true, false)) {
            val bar = glassTint(tokens.isDark, blurred).compositeOver(page)
            val ratio = contrast(tokens.textSecondary.compositeOver(bar), bar)
            assertTrue("dark=${tokens.isDark} page=$page blurred=$blurred: $ratio", ratio >= 4.5f)
        }
    }

    @Test fun onlyAndroid12AndUpBlursAndTheLensCompiles() {
        assertFalse(glassBlurs(30, lowRam = false))
        assertTrue(glassBlurs(31, lowRam = false))
        assertFalse(glassBlurs(35, lowRam = true))
        assertNotNull(lens(Size(700f, 124f), 62f, 28f))
    }
}
