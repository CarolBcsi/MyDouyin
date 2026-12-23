package dev.margbug.mydouyin.tv.ui

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipe
import androidx.media3.common.Player
import coil3.ImageLoader
import coil3.decode.BitmapFactoryDecoder
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import dev.margbug.mydouyin.tv.R
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.SessionPhoto
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.player.PlaybackController
import dev.margbug.mydouyin.tv.ui.phone.PHOTO_DWELL_MS
import java.io.ByteArrayOutputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.mockwebserver.MockResponse
import okio.Buffer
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
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowLooper

/**
 * #1388: a 图文 post plays on touch screens. Its pictures turn by themselves until one is turned to by hand:
 * the post then stays there, neither the next picture nor the next post coming, while its music goes on.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "zh-rCN-w390dp-h844dp-port-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class DouyinPhotoPost1388Test {
    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()
    private val core = PhoneTestCore(compose)
    private var vm: AppViewModel? = null

    private fun card(id: String) = MediaCard(
        Mode.DOUYIN, id, "作品 $id", author = "作者", authorId = "sec", isVertical = true,
        extra = buildJsonObject { if (id == "post") put("photoCount", 3) },
    )

    private fun picture(i: Int): MockResponse {
        val bitmap = Bitmap.createBitmap(300, 400, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        canvas.drawColor(listOf(0xFF2A60B0, 0xFF1E7A4C, 0xFFB0702A)[i].toInt())
        canvas.drawText("图 ${i + 1}", 90f, 220f, Paint().apply { color = -1; textSize = 60f })
        val png = ByteArrayOutputStream().also { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        return MockResponse().setHeader("Content-Type", "image/png").setBody(Buffer().write(png.toByteArray()))
    }

    @Volatile private var order = listOf("post", "clip")
    @Volatile private var postArrives = CountDownLatch(0)

    @Before fun setUp() {
        core.start()
        core.route = { req, body ->
            val url = req.requestUrl!!
            when (url.encodedPath) {
                "/api/v1/modes/douyin/channels" -> PhoneTestCore.json("""{"channels":[{"id":"recommend","title":"推荐","kind":"short_feed"}]}""")
                "/api/v1/modes/douyin/feed" -> PhoneTestCore.json(
                    CoreJson.encodeToString(FeedPage(items = order.map(::card))),
                )
                "/api/v1/play" -> {
                    val id = CoreJson.decodeFromString(PlayRequest.serializer(), body).id
                    if (id == "post") postArrives.await(10, TimeUnit.SECONDS)
                    val photos = if (id == "post") List(3) { SessionPhoto(core.server.url("/photo/$it.png").toString(), 300, 400) } else emptyList()
                    PhoneTestCore.json(CoreJson.encodeToString(PlaySession("s-$id", Mode.DOUYIN, id, "作品 $id", author = "作者", authorId = "sec", streamUrl = core.server.url("/$id.mp3").toString(), isVertical = true, photos = photos)))
                }
                "/api/v1/settings" -> PhoneTestCore.json(CoreJson.encodeToString(TvSettings(autoplayNext = true)))
                else -> url.pathSegments.takeIf { it.first() == "photo" }?.let { picture(it.last().removeSuffix(".png").toInt()) }
                    ?: if (url.encodedPath.endsWith(".mp3")) PhoneTestCore.json("", code = 404) else null
            }
        }
    }

    @After fun tearDown() {
        postArrives.countDown()
        compose.mainClock.autoAdvance = true
        compose.runMain { vm?.playback?.close() }
        repeat(2) { ShadowLooper.idleMainLooper() }
        core.stop()
    }

    private fun openPost(): AppViewModel {
        val vm = core.readyVm(Mode.DOUYIN).also { this.vm = it }
        // The app's own loader decodes with ImageDecoder, which Robolectric has not.
        val http = vm.client!!.http
        core.setState<ImageLoader?>(vm, "imageLoader", ImageLoader.Builder(compose.activity).components {
            add(OkHttpNetworkFetcherFactory(callFactory = { http }))
            add(BitmapFactoryDecoder.Factory())
        }.build())
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.playback.session?.id == "post" && vm.playback.player != null }
        compose.idleMain()
        compose.mainClock.autoAdvance = false
        setPlaying(true)
        return vm
    }

    /** No sound decodes here: what a playing music track sets. */
    private fun setPlaying(on: Boolean) {
        val field = PlaybackController::class.java.getDeclaredField("isPlaying\$delegate").apply { isAccessible = true }
        @Suppress("UNCHECKED_CAST")
        compose.runMain { (field.get(vm!!.playback) as androidx.compose.runtime.MutableState<Boolean>).value = on }
    }

    private fun pass(ms: Long) = repeat((ms / 100).toInt()) { compose.mainClock.advanceTimeBy(100) }

    /** Lets the pictures on screen arrive, for a capture. */
    private fun capture(name: String) {
        repeat(20) {
            Thread.sleep(30)
            ShadowLooper.idleMainLooper()
            compose.mainClock.advanceTimeByFrame()
        }
        compose.saveUiCapture(name)
    }

    private fun shown(): Int? = (1..3).firstOrNull {
        compose.onAllNodesWithContentDescription(compose.activity.getString(R.string.dy_photo_position, it, 3)).fetchSemanticsNodes().isNotEmpty()
    }

    private fun swipe(dx: Float) {
        compose.onRoot().performTouchInput { swipe(center, center.copy(x = center.x + dx), durationMillis = 200) }
        pass(600)
    }

    @Test fun picturesTurnByThemselvesAndTheNextPostFollowsTheLast() {
        val vm = openPost()
        assertEquals(1, shown())
        assertEquals("the music goes on under the pictures", Player.REPEAT_MODE_ONE, vm.playback.player?.repeatMode)
        pass(PHOTO_DWELL_MS + 800)
        assertEquals(2, shown())
        pass(PHOTO_DWELL_MS + 800)
        assertEquals(3, shown())
        capture("1388-android-auto")
        pass(PHOTO_DWELL_MS + 800)
        compose.mainClock.autoAdvance = true
        core.await { vm.playback.session?.id == "clip" }
        assertEquals(null, shown())
    }

    @Test fun aPictureTurnedToStaysUntilPlayedOn() {
        val vm = openPost()
        swipe(-300f)
        assertEquals(2, shown())
        capture("1388-android-held")
        pass(4 * PHOTO_DWELL_MS)
        assertEquals(2, shown())
        assertEquals("post", vm.playback.session?.id)
        assertTrue("the music plays on", vm.playback.isPlaying)

        swipe(-300f)
        pass(2 * PHOTO_DWELL_MS)
        assertEquals("the last picture stays too", 3, shown())
        assertEquals("post", vm.playback.session?.id)
        swipe(300f)
        assertEquals(2, shown())

        // Paused and played on, the post turns by itself again.
        repeat(2) {
            compose.onRoot().performTouchInput { down(center); up(); advanceEventTime(80); down(center); up() }
            pass(500)
        }
        setPlaying(true)
        pass(PHOTO_DWELL_MS + 800)
        assertEquals(3, shown())
    }

    @Test fun aSwipeBeforeThePicturesArriveStaysOnThePost() {
        order = listOf("clip", "post")
        postArrives = CountDownLatch(1)
        val vm = core.readyVm(Mode.DOUYIN).also { this.vm = it }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.playback.session?.id == "clip" }
        compose.runMain { vm.stepShortFeed(1) }
        compose.idleMain()
        assertEquals("post", vm.playbackQueue?.current?.id)
        compose.onRoot().performTouchInput { swipe(center, center.copy(x = center.x - 300f), durationMillis = 200) }
        compose.idleMain()
        assertEquals("the author's page stays closed", null, vm.creator)
        postArrives.countDown()
        core.await { vm.playback.session?.id == "post" }
    }

    /**
     * 听抖音, turned on over the video before, passes a post by its music alone: its pictures are covered and take
     * no swipe. Back at the pictures, one turned to stays.
     */
    @Test fun listeningPassesAPostAndComingBackToItsPicturesTheyStayWhereTurnedTo() {
        order = listOf("clip", "post", "after")
        postArrives = CountDownLatch(1)
        fun offered() = compose.onAllNodesWithContentDescription("听抖音").fetchSemanticsNodes().isNotEmpty()
        val vm = core.readyVm(Mode.DOUYIN).also { this.vm = it }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides false) { AppRoot(vm) } }
        core.await { vm.playback.session?.id == "clip" && vm.playback.player != null }
        compose.idleMain()
        assertTrue(offered())
        compose.runMain { vm.stepShortFeed(1) }
        compose.idleMain()
        assertFalse("not even before the pictures arrive", offered())
        compose.runMain { vm.stepShortFeed(-1) }
        core.await { vm.playback.session?.id == "clip" && !vm.playback.switching }
        postArrives.countDown()

        compose.runMain { vm.startFeedListening() }
        core.await { vm.audio.queue?.current?.card?.id == "clip" }
        compose.runMain { vm.audio.skip(1) }
        assertEquals("post", vm.audio.queue?.current?.card?.id)
        compose.idleMain()
        assertEquals("the pictures are covered", null, shown())
        compose.onRoot().performTouchInput { swipe(center, center.copy(x = center.x - 300f), durationMillis = 200) }
        compose.idleMain()
        assertEquals("post", vm.audio.queue?.current?.card?.id)

        compose.runMain { vm.stopFeedListening() }
        core.await { vm.playback.session?.id == "post" && !vm.playback.switching }
        assertEquals(null, vm.audio.queue)
        compose.idleMain()
        assertFalse(offered())
        compose.mainClock.autoAdvance = false
        setPlaying(true)
        swipe(-300f)
        assertEquals(2, shown())
        pass(4 * PHOTO_DWELL_MS)
        assertEquals(2, shown())
        assertEquals("post", vm.playback.session?.id)
    }

    @Test fun onlyTouchScreensAskForPhotoPosts() {
        fun asks() = core.requests.filter { it.first.requestUrl!!.encodedPath == "/api/v1/play" }.map { it.first.getHeader("X-MyDouyin-Photos") }
        val vm = core.readyVm(Mode.DOUYIN).also { this.vm = it }
        vm.client!!.showsPhotos = { vm.touchRouting }
        var tv by mutableStateOf(true)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides tv) { AppRoot(vm) } }
        compose.runMain { vm.openCard(MediaCard(Mode.DOUYIN, "clip", isVertical = true)) }
        core.await { asks().isNotEmpty() }
        assertEquals(setOf<String?>(null), asks().toSet())
        compose.runMain { tv = false }
        compose.idleMain()
        compose.runMain { vm.openCard(MediaCard(Mode.DOUYIN, "post", isVertical = true)) }
        core.await { "1" in asks() }
    }
}
