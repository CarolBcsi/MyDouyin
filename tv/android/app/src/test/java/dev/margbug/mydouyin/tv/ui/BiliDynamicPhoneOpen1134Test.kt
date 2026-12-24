package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.isDynamicPostCard
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.RemoteState
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

/**
 * #1134 post-release phone regression tests:
 * - Tapping a Bilibili image/text dynamic in PhoneBrowseScreen 「动态」 opens PhoneDynamicPostSheet
 *   without calling POST /api/v1/play, keeps pictures visible even when opus/detail returns text-only
 *   blocks, and loads dynamic comments.
 * - Switching to 「动态」 in a Bilibili creator profile (PhoneCreatorScreen) lists & opens space dynamics.
 * - `opus:` IDs and `contentKind == "post"` / `"dynamic"` route to DYNAMIC_POST instead of LONG_PLAYER.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class BiliDynamicPhoneOpen1134Test {

    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()

    private val core = PhoneTestCore(compose)

    @Before
    fun setUp() {
        core.start()
        core.route = { req, _ ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/auth/status" -> PhoneTestCore.json("""{"modes":{"bili":{"signedIn":true,"account":"手机测试号"}}}""")
                "/api/v1/modes" -> PhoneTestCore.json(
                    """{"modes":[{"id":"bili","name":"MyBili","label":"哔哩哔哩","ready":true,"signedIn":true}]}""",
                )
                "/api/v1/modes/bili/channels" -> PhoneTestCore.json(
                    """{"channels":[{"id":"home","title":"首页","kind":"grid"},{"id":"dynamic","title":"动态","kind":"grid"}]}""",
                )
                "/api/v1/modes/bili/feed" -> {
                    val ch = url.queryParameter("channel").orEmpty()
                    val filter = url.queryParameter("filter").orEmpty()
                    when {
                        ch == "dynamic" -> PhoneTestCore.json(
                            """{
                                "filters":[{"key":"type","label":"动态","options":[{"value":"all","label":"综合"},{"value":"video","label":"视频"}]}],
                                "items":[
                                    {
                                        "source":"bili","id":"dyn:800","title":"手机图文动态卡片","subtitle":"影视飓风 · 5分钟前","author":"影视飓风","authorId":"99",
                                        "cover":"http://127.0.0.1/img/d1.jpg","aspect":"16:9","badge":"图文 · 2图",
                                        "extra":{
                                            "kind":"dynamic","dynamicType":"draw","dynamicId":"800","opusId":"800",
                                            "commentTarget":"comment:11:800001","commentCount":12,"pubTime":"5分钟前","postTitle":"图文动态标题",
                                            "text":"这是图文动态的正文","images":["http://127.0.0.1/img/d1.jpg","http://127.0.0.1/img/d2.jpg"]
                                        }
                                    },
                                    {
                                        "source":"bili","id":"dyn:801","title":"纯文字动态卡片","subtitle":"文字UP · 刚刚","author":"文字UP","authorId":"101",
                                        "cover":"","aspect":"16:9","badge":"动态",
                                        "extra":{"kind":"dynamic","dynamicType":"word","dynamicId":"801","text":"手机端纯文字动态内容预览"}
                                    }
                                ]
                            }""",
                        )
                        ch == "author:99" && filter.contains("tab=dynamic") -> PhoneTestCore.json(
                            """{
                                "hero":{"source":"bili","id":"user:99","title":"影视飓风","author":"影视飓风","authorId":"99","extra":{"kind":"user","followers":1200000,"canFollow":true}},
                                "filters":[{"key":"tab","label":"内容","options":[{"value":"videos","label":"投稿视频"},{"value":"dynamic","label":"动态"}]}],
                                "items":[
                                    {
                                        "source":"bili","id":"dyn:900","title":"空间图文动态","subtitle":"影视飓风 · 1小时前","author":"影视飓风","authorId":"99",
                                        "cover":"http://127.0.0.1/img/s1.jpg","aspect":"16:9","badge":"图文",
                                        "extra":{"kind":"dynamic","dynamicType":"draw","dynamicId":"900","text":"UP主空间里的图文动态","images":["http://127.0.0.1/img/s1.jpg"]}
                                    }
                                ]
                            }""",
                        )
                        ch == "author:99" -> PhoneTestCore.json(
                            """{
                                "hero":{"source":"bili","id":"user:99","title":"影视飓风","author":"影视飓风","authorId":"99","extra":{"kind":"user","followers":1200000,"canFollow":true}},
                                "filters":[{"key":"tab","label":"内容","options":[{"value":"videos","label":"投稿视频"},{"value":"dynamic","label":"动态"}]}],
                                "items":[{"source":"bili","id":"BV1vid000001","title":"UP主投稿视频","author":"影视飓风","authorId":"99","aspect":"16:9"}]
                            }""",
                        )
                        else -> PhoneTestCore.json("""{"items":[]}""")
                    }
                }
                "/api/v1/modes/bili/detail" -> {
                    // Simulate an opus detail response that returns paragraphs WITHOUT inline image blocks.
                    PhoneTestCore.json(
                        """{"postBody":{"title":"图文动态标题","images":[],"blocks":[{"kind":"paragraph","runs":[{"text":"正文第一段"}]}]}}""",
                    )
                }
                "/api/v1/modes/bili/comments" -> PhoneTestCore.json(
                    """{"items":[{"id":"c1","author":"手机书友","text":"图文评论可读"}],"canPost":true,"total":1}""",
                )
                else -> null
            }
        }
    }

    @After
    fun tearDown() {
        core.stop()
    }

    private fun pump() {
        repeat(4) {
            compose.idleMain()
            ShadowLooper.idleMainLooper()
        }
    }

    @Test
    fun opusAndContentKindDynamicCardsRouteToDynamicPostOnPhone() {
        val opusCard = MediaCard(Mode.BILI, "opus:123456", "专栏动态")
        val postCard = MediaCard(Mode.BILI, "999", "帖子", extra = buildJsonObject { put("contentKind", "post") })
        val videoCard = MediaCard(Mode.BILI, "BV1test000001", "视频")

        assertTrue(opusCard.isDynamicPostCard)
        assertTrue(postCard.isDynamicPostCard)
        assertFalse(videoCard.isDynamicPostCard)
        assertEquals(PhoneCardRoute.DYNAMIC_POST, phoneCardRouteFor(opusCard))
        assertEquals(PhoneCardRoute.DYNAMIC_POST, phoneCardRouteFor(postCard))
        assertEquals(PhoneCardRoute.LONG_PLAYER, phoneCardRouteFor(videoCard))
    }

    @Test
    fun tappingBiliDynamicInPhoneBrowseOpensDynamicSheetWithFallbackImagesAndComments() {
        val vm = core.readyVm(Mode.BILI)
        core.setState(vm, "modes", listOf(ModeInfo(Mode.BILI, label = "哔哩哔哩", ready = true, signedIn = true)))
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides false) {
                Box(Modifier.size(390.dp, 844.dp)) { AppRoot(vm) }
            }
        }
        core.await { vm.channels is Load.Ready }
        pump()

        // Switch to 「动态」 tab on Android Phone.
        compose.onNodeWithText("动态").performClick()
        core.await { vm.feeds[vm.feedKey(Mode.BILI, "dynamic")]?.load is Load.Ready }
        pump()

        // Both image dynamic and pure-text dynamic preview render in PhoneBrowseScreen.
        compose.onNodeWithText("手机图文动态卡片").assertIsDisplayed()
        compose.onNodeWithText("手机端纯文字动态内容预览").assertIsDisplayed()

        // Tap the image dynamic card -> must open PhoneDynamicPostSheet, NEVER call /api/v1/play.
        compose.onNodeWithText("手机图文动态卡片").performClick()
        core.await { (vm.remote as? RemoteState.Modal)?.kind == ModalKind.DYNAMIC_POST && vm.dynamicPost?.body != null }
        pump()

        assertFalse("tapping dynamic card must never call /api/v1/play", core.paths().contains("/api/v1/play"))
        compose.onNodeWithText("图文动态标题").assertIsDisplayed()
        compose.onNodeWithText("正文第一段").assertIsDisplayed()
        // Even though opus/detail returned empty images & no image blocks, card's 2 images stay visible!
        compose.onNodeWithText("保存全部 2 张图片").assertIsDisplayed()
        compose.onNode(hasContentDescription("动态图片 1/2")).assertExists()

        // The core declares no capabilities for a built-in mode; the bar shows without scrolling all the same.
        compose.onNodeWithText("评论 12").assertIsDisplayed().performClick()
        core.await { core.paths().contains("/api/v1/modes/bili/comments") }
        compose.awaitMain { compose.onAllNodesWithText("图文评论可读").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("图文评论可读").assertIsDisplayed()
    }

    @Test
    fun biliCreatorProfileDynamicTabListsAndOpensImageDynamicOnPhone() {
        val vm = core.readyVm(Mode.BILI)
        core.setState(vm, "modes", listOf(ModeInfo(Mode.BILI, label = "哔哩哔哩", ready = true, signedIn = true)))
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides false) {
                Box(Modifier.size(390.dp, 844.dp)) { AppRoot(vm) }
            }
        }
        compose.runMain { vm.openCreator(Mode.BILI, "99", name = "影视飓风") }
        core.await { vm.feeds[vm.feedKey(Mode.BILI, "author:99")]?.load is Load.Ready }
        pump()

        compose.onNodeWithText("UP主投稿视频").assertIsDisplayed()
        compose.onNodeWithText("动态").performClick()
        core.await {
            vm.feeds[vm.feedKey(Mode.BILI, "author:99")]?.load?.valueOrNull?.items?.firstOrNull()?.id == "dyn:900"
        }
        pump()

        compose.onNodeWithText("空间图文动态").performClick()
        core.await { (vm.remote as? RemoteState.Modal)?.kind == ModalKind.DYNAMIC_POST }
        pump()

        assertFalse("opening space dynamic must never call /api/v1/play", core.paths().contains("/api/v1/play"))
        compose.onNodeWithText("UP主空间里的图文动态").assertIsDisplayed()
    }
}
