package dev.margbug.mydouyin.tv.player

import android.content.pm.PackageManager
import android.graphics.SurfaceTexture
import android.media.MediaCodecInfo.CodecCapabilities
import android.media.MediaCodecInfo.CodecProfileLevel
import android.media.MediaFormat
import android.view.Surface
import androidx.annotation.OptIn
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlaybackException
import androidx.media3.exoplayer.analytics.AnalyticsListener
import androidx.media3.exoplayer.mediacodec.MediaCodecUtil
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.QualityOption
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.CoreUi
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import kotlinx.serialization.encodeToString
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okio.Buffer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.MediaCodecInfoBuilder
import org.robolectric.shadows.ShadowLooper
import org.robolectric.shadows.ShadowMediaCodec
import org.robolectric.shadows.ShadowMediaCodecList

/**
 * 红果's auto-play on a HiSilicon TV, whose handoffs stalled and stepped 1080P down to 720P and 540P (#1278).
 * A real Media3 player plays a one-second HEVC clip through a fake decoder, so what happens to the
 * decoder between episodes is Media3's own doing.
 */
@OptIn(UnstableApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class HongguoHandoff1278Test {
    @get:Rule val compose = createComposeRule()
    private val server = MockWebServer()
    private val requested = CopyOnWriteArrayList<String>()
    private val decoders = CopyOnWriteArrayList<String>()
    private lateinit var vm: AppViewModel
    private lateinit var base: String

    private val clip = checkNotNull(javaClass.getResource("/hevc-l51-144x256.mp4")).readBytes()
    private val drama = MediaCard(Mode.HONGGUO, "hg-1", title = "测试短剧", isVertical = true, totalEpisodes = 3)

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl!!.encodedPath
                val reply = MockResponse().addHeader("Connection", "close")
                if (path.endsWith(".mp4")) return reply.addHeader("Content-Type", "video/mp4").setBody(Buffer().write(clip))
                if (request.method == "DELETE") return reply.setBody("{}")
                if (path != "/api/v1/play") return reply.setResponseCode(404)
                val req = CoreJson.decodeFromString<PlayRequest>(request.body.readUtf8())
                val quality = req.quality.ifEmpty { "1080p" }
                requested += "${req.id}/${req.episodeIndex}/$quality"
                return reply.setBody(CoreJson.encodeToString(PlaySession(
                    "${req.id}-${req.episodeIndex}-$quality", Mode.HONGGUO, req.id, title = drama.title, videoCodec = "bytevc1",
                    streamUrl = "$base/${req.id}-${req.episodeIndex}.mp4", streamType = "mp4", isVertical = true, aspectRatio = 9f / 16f,
                    qualities = listOf("1080p", "720p", "540p").map { QualityOption(it, it.uppercase(), it == quality) },
                    episodes = (0 until 3).map { Episode(it, id = "ep-$it", title = "第${it + 1}集") },
                    currentEpisodeIndex = req.episodeIndex,
                )))
            }
        }
        server.start()
        base = server.url("/").toString().trimEnd('/')
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        shadowOf(app.packageManager).setSystemFeature(PackageManager.FEATURE_LEANBACK, true)
        vm = AppViewModel(app, startRuntime = { _, _ -> dev.margbug.mydouyin.tv.core.CoreStart.LibraryMissing("test") })
        waitFor { vm.core != CoreUi.Starting }
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString())))
        }
        AppViewModel::class.java.getDeclaredMethod("setCore", CoreUi::class.java).apply {
            isAccessible = true
            invoke(vm, CoreUi.Ready)
        }
    }

    @After fun tearDown() {
        vm.playback.close()
        ShadowLooper.idleMainLooper()
        server.shutdown()
        ShadowMediaCodec.clearCodecs()
        MediaCodecUtil.clearDecoderInfoCache()
    }

    private fun waitFor(stepMs: Long = 10, condition: () -> Boolean) {
        val deadline = System.nanoTime() + 60_000_000_000
        while (!condition()) {
            check(System.nanoTime() < deadline) { "timed out: session=${vm.playback.session?.sessionId} error=${vm.playback.error} decoders=$decoders" }
            Thread.sleep(2)
            // The player's clock is the system's, which stands still under Robolectric.
            ShadowLooper.idleMainLooper(stepMs, TimeUnit.MILLISECONDS)
        }
    }

    /** The TV's only HEVC decoder, declaring Level 4.1 where every 红果 stream says 5.1. */
    private fun install(decoder: String) {
        val level = CodecProfileLevel().apply { profile = CodecProfileLevel.HEVCProfileMain; level = CodecProfileLevel.HEVCMainTierLevel41 }
        ShadowMediaCodecList.addCodec(MediaCodecInfoBuilder.newBuilder().setName(decoder).setCapabilities(
            MediaCodecInfoBuilder.CodecCapabilitiesBuilder.newBuilder()
                .setMediaFormat(MediaFormat.createVideoFormat(MimeTypes.VIDEO_H265, 64, 64).apply {
                    setInteger("max-width", 1920)
                    setInteger("max-height", 1920)
                })
                .setProfileLevels(arrayOf(level)).setColorFormats(intArrayOf(CodecCapabilities.COLOR_FormatYUV420Flexible)).build(),
        ).build())
        ShadowMediaCodec.addDecoder(decoder, ShadowMediaCodec.CodecConfig(100_000, 100_000) { input, output -> output.put(input) })
    }

    private fun watch() {
        checkNotNull(vm.playback.player).apply {
            setVideoSurface(Surface(SurfaceTexture(0)))
            addAnalyticsListener(object : AnalyticsListener {
                override fun onVideoDecoderInitialized(eventTime: AnalyticsListener.EventTime, decoderName: String, initializedTimestampMs: Long, initializationDurationMs: Long) {
                    decoders += "init $decoderName"
                }
                override fun onVideoDecoderReleased(eventTime: AnalyticsListener.EventTime, decoderName: String) {
                    decoders += "release"
                }
            })
        }
    }

    /** Episode 1 plays through and auto-play has put episode 2's first frame on screen. */
    private fun playIntoSecondEpisode(decoder: String) {
        install(decoder)
        vm.openCard(drama)
        // Time stands still until episode 2 is loaded behind episode 1, however slow the machine.
        waitFor(stepMs = 0) { vm.playback.player != null }
        watch()
        waitFor(stepMs = 0) { vm.playback.player?.mediaItemCount == 2 }
        waitFor { vm.playback.session?.currentEpisodeIndex == 1 && vm.playback.renderedFirstFrame }
        val report = vm.playback.diagnostics.report(RuntimeEnvironment.getApplication())
        assertTrue(report, report.trimEnd().endsWith("最近错误与恢复\n暂无"))
    }

    @Test fun aHisiliconDecoderIsReplacedNotFlushedAfterAnEpisodeEnds() {
        playIntoSecondEpisode("OMX.hisi.video.decoder.hevc")
        // The first decoder can start before the test watches.
        assertEquals(listOf("release", "init OMX.hisi.video.decoder.hevc"), decoders.dropWhile { it != "release" }.take(2))
    }

    @Test fun otherDecodersGoOnToTheNextEpisodeUnreleased() {
        playIntoSecondEpisode("OMX.vendor.video.decoder.hevc")
        assertFalse(decoders.toString(), "release" in decoders)
    }

    /** The quality playing: the one-second episodes go on by themselves meanwhile. */
    private val playing: String? get() = vm.playback.session?.qualities?.single { it.active }?.id

    /** What Media3 reports when the next episode's decoder does not start: a stream past the declared level. */
    private fun decoderInitFailure(): ExoPlaybackException {
        val format = checkNotNull(vm.playback.player?.videoFormat)
        assertEquals("hvc1.1.6.L153", format.codecs?.split('.')?.take(4)?.joinToString("."))
        val info = MediaCodecUtil.getDecoderInfos(MimeTypes.VIDEO_H265, false, false).single()
        // The level alone puts it past the decoder: at this size it is a tenth of what the decoder takes.
        val context = RuntimeEnvironment.getApplication()
        assertEquals(false, info.isFormatSupported(context, format))
        return ExoPlaybackException.createForRenderer(
            IllegalStateException("configure"), "MediaCodecVideoRenderer", 0, format,
            C.FORMAT_EXCEEDS_CAPABILITIES, false, PlaybackException.ERROR_CODE_DECODER_INIT_FAILED,
        )
    }

    @Test fun aFailureAtTheHandoffKeepsTheQualityTheLastEpisodePlayedAt() {
        playIntoSecondEpisode("OMX.hisi.video.decoder.hevc")
        val pb = vm.playback
        val player = pb.player
        pb.handlePlayerError(decoderInitFailure())
        waitFor { pb.player !== player || playing != "1080p" }
        assertEquals("1080p", playing)
        assertNotSame(player, pb.player)
        assertTrue(requested.toString(), requested.all { it.endsWith("/1080p") })
    }

    @Test fun aSecondFailureStepsDownAndAPickByHandLiftsItForLaterTitles() {
        playIntoSecondEpisode("OMX.hisi.video.decoder.hevc")
        val pb = vm.playback
        val player = pb.player
        val failure = decoderInitFailure()
        pb.handlePlayerError(failure)
        waitFor { pb.player !== player && pb.player != null }
        pb.handlePlayerError(failure)
        waitFor { playing == "720p" }
        vm.switchQuality("1080p")
        waitFor { playing == "1080p" }
        // While a drama plays the next takes its quality; from the list it takes what was remembered.
        vm.intent(UiIntent.ClosePlayer)
        waitFor { pb.session == null }
        vm.openCard(drama.copy(id = "hg-2"))
        waitFor { pb.session?.id == "hg-2" }
        assertEquals("1080p", playing)
    }
}
