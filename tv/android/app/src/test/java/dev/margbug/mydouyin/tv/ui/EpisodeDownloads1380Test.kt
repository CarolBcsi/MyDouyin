package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.margbug.mydouyin.tv.core.*
import dev.margbug.mydouyin.tv.ui.phone.LongPickerTab
import dev.margbug.mydouyin.tv.ui.phone.PhoneLongPickerSheet
import kotlinx.serialization.encodeToString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class EpisodeDownloads1380Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private val episodes = List(6) { Episode(it, "b$it", "第${it + 1}集") }
    private val routes = listOf(Route("a", "线路一", List(12) { Episode(it, "a$it") }), Route("b", "线路二", episodes))

    private fun start(mode: Mode): AppViewModel {
        val card = MediaCard(mode, "series", "山海之间", totalEpisodes = 12)
        val saved = listOf(DownloadItem("d1", mode, card.id, episodeIndex = 1, status = "completed"),
            DownloadItem("d3", mode, card.id, episodeIndex = 3, status = "queued"))
        core.route = { req, body ->
            val path = req.requestUrl!!.encodedPath
            when {
                path.endsWith("/detail") -> PhoneTestCore.json(CoreJson.encodeToString(Detail(card = card, routes = routes, resumeRouteId = "a", resumeEpisodeIndex = 9)))
                path == "/api/v1/downloads" && req.method == "GET" -> PhoneTestCore.json(CoreJson.encodeToString(DownloadsResponse(saved)))
                path == "/api/v1/downloads" -> {
                    val r = CoreJson.decodeFromString<DownloadRequest>(body)
                    PhoneTestCore.json(CoreJson.encodeToString(DownloadItem("j${r.episodeIndex}", mode, card.id, episodeIndex = r.episodeIndex, status = "queued")))
                }
                else -> null
            }
        }
        core.start()
        return core.readyVm(mode)
    }

    @After fun stop() = core.stop()
    private fun posts() = core.requests.filter { it.first.method == "POST" && it.first.requestUrl!!.encodedPath == "/api/v1/downloads" }
        .map { CoreJson.decodeFromString<DownloadRequest>(it.second) }

    private fun download(mode: Mode, vm: AppViewModel) {
        compose.onNodeWithText("多选下载").performClick()
        core.await { vm.downloads.items.size == 2 }
        compose.onNodeWithText("全选").performClick()
        compose.onNodeWithText("下载所选 (4)").assertIsEnabled()
        compose.runMain { vm.downloads.onUpdated(DownloadItem("late", mode, "series", episodeIndex = 4, status = "queued")) }
        compose.onNodeWithText("下载所选 (3)").performClick()
        core.await { vm.toast?.message == "已加入 3 集到下载队列" }
        assertEquals(listOf(0, 2, 5), posts().map { it.episodeIndex })
        assertEquals(listOf("b0", "b2", "b5"), posts().map { it.episodeId })
        assertTrue(posts().all { it.source == mode && it.routeId == "b" && it.id == "series" })
        assertTrue(core.requests.none { it.first.requestUrl!!.encodedPath == "/api/v1/play" })
    }

    private fun openDetail(mode: Mode): AppViewModel {
        val vm = start(mode)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.touchRouting }
        compose.runMain { vm.openDetail(MediaCard(mode, "series", "山海之间")) }
        core.await { vm.detail?.load is Load.Ready }
        return vm
    }

    @Test fun detailStillDownloadsTheResumeEpisodeInOneTap() {
        val vm = openDetail(Mode.TVBOX)
        compose.onNodeWithContentDescription("离线下载").performClick()
        core.await { vm.toast?.message == "已加入离线下载" }
        val post = posts().single()
        assertEquals("a", post.routeId)
        assertEquals(9, post.episodeIndex)
        assertEquals("a9", post.episodeId)
    }

    private fun detail(mode: Mode) {
        val vm = openDetail(mode)
        compose.onNodeWithText("线路二 (6)").performClick()
        download(mode, vm)
    }

    private fun picker(mode: Mode) {
        val vm = start(mode)
        val session = mutableStateOf(PlaySession(sessionId = "online", source = mode, id = "series", title = "山海之间",
            streamUrl = "", routes = listOf(RouteOption("a"), RouteOption("b", active = true)), episodes = episodes, isLive = true))
        compose.setContent { PhoneLongPickerSheet(vm, session.value, LongPickerTab.EPISODES) {} }
        compose.onNodeWithText("多选下载").assertDoesNotExist()
        compose.runMain { session.value = session.value.copy(isLive = false, episodes = episodes.take(1)) }
        compose.onNodeWithText("多选下载").assertDoesNotExist()
        compose.runMain {
            session.value = session.value.copy(
                episodes = routes.first().episodes,
                routes = listOf(RouteOption("a"), RouteOption("b", active = true, episodes = episodes)),
            )
        }
        download(mode, vm)
    }

    @Test fun tvBoxDetailUsesShorterSelectedRoute() = detail(Mode.TVBOX)
    @Test fun hongguoDetail() = detail(Mode.HONGGUO)
    @Test fun tvBoxLongPicker() = picker(Mode.TVBOX)
    @Test fun hongguoLongPicker() = picker(Mode.HONGGUO)
}
