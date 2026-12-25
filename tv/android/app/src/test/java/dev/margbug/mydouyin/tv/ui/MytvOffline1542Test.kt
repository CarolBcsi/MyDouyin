package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.DownloadItem
import dev.margbug.mydouyin.tv.core.DownloadRequest
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.ProgressReport
import dev.margbug.mydouyin.tv.core.TvSkipRule
import dev.margbug.mydouyin.tv.player.PlaybackController
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.ui.phone.downloadGroups
import dev.margbug.mydouyin.tv.ui.phone.watchLabel
import kotlinx.serialization.encodeToString
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.SocketPolicy
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** #1542: MyTV downloads keep their drama's name, play on from where they were left, and skip its intro and outro. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w390dp-h844dp-port-xhdpi")
class MytvOffline1542Test {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private lateinit var vm: AppViewModel

    @Before fun start() {
        core.start()
        core.route = { req, body ->
            val path = req.requestUrl!!.encodedPath
            when {
                path == "/api/v1/play" -> {
                    val r = CoreJson.decodeFromString<PlayRequest>(body)
                    // A site whose detail leaves the drama's name out.
                    val session = PlaySession(
                        "s-${r.episodeIndex}", r.source, "cms::42", streamUrl = core.server.url("/video.mp4").toString(),
                        episodes = List(4) { Episode(it, "$it", title = "第${it + 1}集") }, currentEpisodeIndex = r.episodeIndex,
                    )
                    PhoneTestCore.json(CoreJson.encodeToString(session))
                }
                path == "/api/v1/tvbox/skip" -> PhoneTestCore.json(body)
                path == "/api/v1/downloads" && req.method == "POST" -> {
                    val r = CoreJson.decodeFromString<DownloadRequest>(body)
                    PhoneTestCore.json(CoreJson.encodeToString(DownloadItem("new", r.source, r.id, title = r.title, status = "queued")))
                }
                path.endsWith("/file") || path == "/video.mp4" -> MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE)
                else -> null
            }
        }
        vm = core.readyVm(Mode.TVBOX)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
    }

    @After fun stop() {
        compose.runMain { vm.playback.close() }
        core.stop()
    }

    private fun saved(index: Int, title: String = "剧名", position: Int = 0, watched: Boolean = false) = DownloadItem(
        "dl-$index", Mode.TVBOX, "cms::42", title = title, subtitle = "第${index + 1}集", episodeIndex = index, episodeId = "$index",
        status = "completed", totalEpisodes = 4, positionSec = position, durationSec = 2700, watched = watched,
    )

    private fun hold(vararg items: DownloadItem) = compose.runMain { items.forEach(vm.downloads::onUpdated) }

    private fun playsFile(index: Int) = vm.playback.session?.streamUrl?.contains("/api/v1/downloads/dl-$index/file") == true

    @Test fun theListNamesTheDramaAndMarksWhatWasWatched() {
        val items = listOf(saved(0, title = "", watched = true), saved(1, position = 754), saved(2))
        assertEquals("剧名", downloadGroups(items).single().title)
        assertEquals("未命名剧集", downloadGroups(listOf(saved(0, title = ""))).single().title)
        assertEquals(listOf("已看完", "看至 12:34", null), items.map { it.watchLabel })
    }

    @Test fun aDownloadPlaysOnFromWhereItWasLeftAndReportsUnderItsOwnEpisode() {
        hold(saved(1, position = 600), saved(2))
        compose.runMain { vm.openDownload(vm.downloads.items.first { it.episodeIndex == 1 }) }
        core.await { playsFile(1) }
        assertEquals(600_000L, vm.playback.positionMs())
        assertNull("the 离线下载 list never streams on", vm.playback.session!!.nextCard)

        compose.runMain { vm.playback.close() }
        val reports = { core.requests.filter { it.first.requestUrl!!.encodedPath == "/api/v1/play/progress" } }
        core.await { reports().isNotEmpty() }
        val report = CoreJson.decodeFromString<ProgressReport>(reports().last().second)
        assertEquals("cms::42" to 1, report.id to report.episodeIndex)
        assertEquals(600, report.positionSec)
        assertEquals("the drama's episodes, not the downloaded ones", 4, report.card.totalEpisodes)
    }

    @Test fun historyPlaysTheDownloadedEpisodeThenStreamsTheNext() {
        hold(saved(1), saved(2))
        val record = MediaCard(Mode.TVBOX, "cms::42", "剧名", episode = 2, progressSec = 300, durationSec = 2700)
        compose.runMain { vm.openHistoryCard(record) }
        core.await { playsFile(1) }
        assertEquals("the record is newer than the download", 300_000L, vm.playback.positionMs())

        compose.runMain { vm.onPlaybackEnded() }
        core.await { playsFile(2) }
        assertTrue("nothing was streamed so far", core.paths().none { it == "/api/v1/play" })

        compose.runMain { vm.onPlaybackEnded() }
        core.await { vm.playback.session?.sessionId == "s-3" }

        // An episode that is not downloaded opens as it always did.
        compose.runMain { vm.openHistoryCard(record.copy(episode = 1)) }
        core.await { vm.playback.session?.sessionId == "s-0" }
    }

    @Test fun thePlayersDownloadKeepsTheNameItsSiteLeavesOut() {
        compose.runMain { vm.openCard(MediaCard(Mode.TVBOX, "title:::剧名", "剧名", episode = 2)) }
        core.await { vm.remote is RemoteState.LongPlayer && vm.playback.session?.currentEpisodeIndex == 1 }
        compose.onNodeWithContentDescription("更多").performClick()
        compose.onNodeWithText("离线下载").performScrollTo().performClick()
        val posted = { core.requests.filter { it.first.method == "POST" && it.first.requestUrl!!.encodedPath == "/api/v1/downloads" } }
        core.await { posted().isNotEmpty() }
        val request = CoreJson.decodeFromString<DownloadRequest>(posted().single().second)
        assertEquals(listOf("cms::42", "剧名", "第2集"), listOf(request.id, request.title, request.subtitle))
    }

    @Test fun theIntroAndOutroAreSetInThePlayerForTheWholeDrama() {
        compose.runMain { vm.openCard(MediaCard(Mode.TVBOX, "cms::42", "剧名", episode = 1)) }
        core.await { vm.playback.session?.sessionId == "s-0" }
        compose.onNodeWithText("这部剧还没设置").performClick()
        compose.onNodeWithText("片头 90s").performScrollTo().performClick()
        core.await { vm.playback.session?.skipIntroSec == 90 }
        compose.onNodeWithText("片尾 60s").performScrollTo().performClick()
        core.await { vm.playback.session?.skipOutroSec == 60 }
        compose.onAllNodesWithText("片头 90s · 片尾 60s").onFirst().assertExists()
        val posted = core.requests.last { it.first.requestUrl!!.encodedPath == "/api/v1/tvbox/skip" }.second
        assertEquals(TvSkipRule("cms::42", 90, 60), CoreJson.decodeFromString<TvSkipRule>(posted))

        // The same rule on a downloaded episode: it starts after the intro, unless left further in.
        val ruled = saved(1).copy(skipIntroSec = 90, skipOutroSec = 60)
        hold(ruled)
        compose.runMain { vm.openDownload(ruled) }
        assertEquals(90_000L, vm.playback.positionMs())
        compose.runMain { vm.openDownload(ruled.copy(positionSec = 600)) }
        assertEquals(600_000L, vm.playback.positionMs())
    }

    @Test fun theOutroCountsOnlyInAnEpisodeLongEnoughForIt() {
        assertFalse(PlaybackController.inOutro(2_639_000, 2_700_000, 60))
        assertTrue(PlaybackController.inOutro(2_640_000, 2_700_000, 60))
        assertFalse(PlaybackController.inOutro(2_700_000, 2_700_000, 0))
        assertFalse(PlaybackController.inOutro(10_000, 80_000, 60))
    }
}
