package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.margbug.mydouyin.tv.core.*
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class TwitterGrid1344Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun homeKeepsPostsButSwipesOnlyThroughVideos() {
        val core = PhoneTestCore(compose)
        val source = Mode.of("twitter")
        val cards = (0..23).map { i ->
            val video = i % 2 == 0
            MediaCard(source, "$i", if (video) "街头影像 $i" else "城市随笔 $i", author = "漫游者", badge = if (video) "视频" else "2 图",
                extra = buildJsonObject { if (video) put("playable", true) else put("contentKind", "gallery") })
        }
        core.start()
        core.route = { req, body ->
            when (req.requestUrl!!.encodedPath) {
                "/api/v1/modes/twitter/channels" -> PhoneTestCore.json("""{"channels":[{"id":"home","title":"主页","kind":"grid"},{"id":"video","title":"视频","kind":"short_feed"}]}""")
                "/api/v1/modes/twitter/feed" -> PhoneTestCore.json(CoreJson.encodeToString(FeedPage(items = cards)))
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString(PlayRequest.serializer(), body).id
                    PhoneTestCore.json(CoreJson.encodeToString(PlaySession("s-$id", source, id, streamUrl = core.server.url("/$id.mp4").toString())))
                }
                else -> null
            }
        }
        val vm = core.readyVm(source)
        try {
            compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
            core.await { vm.feeds["twitter/home"]?.load is Load.Ready }
            compose.onNodeWithText("城市随笔 1").assertIsDisplayed()
            compose.saveUiCapture("twitter")
            compose.onNode(hasScrollToNodeAction() and SemanticsMatcher.keyIsDefined(SemanticsProperties.VerticalScrollAxisRange))
                .performScrollToNode(hasText("街头影像 16"))
            compose.onNodeWithText("街头影像 16").performClick()
            core.await { vm.remote is RemoteState.ShortFeed && vm.playback.session?.id == "16" }
            compose.runMain { vm.stepShortFeed(1) }
            core.await { vm.playback.session?.id == "18" }
            assertEquals("16", vm.playbackQueue?.step(-1)?.current?.id)
            compose.runMain { vm.onKey(KeyInput(RemoteKey.BACK)) }
            core.await { vm.remote is RemoteState.Browse }
            compose.onNodeWithText("街头影像 16").assertIsDisplayed()
            compose.onNodeWithText("街头影像 0").assertDoesNotExist()
        } finally {
            compose.runMain { vm.playback.close() }
            core.stop()
        }
    }
}
