package dev.margbug.mydouyin.tv.core

import android.app.Application
import android.content.Context
import com.github.catvod.spider.Init
import com.github.catvod.spider.LocalFixture
import java.io.ByteArrayOutputStream
import java.io.File
import java.net.ConnectException
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLClassLoader
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.concurrent.TimeUnit
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import okio.ByteString.Companion.encodeUtf8
import okio.ByteString.Companion.toByteString
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class LocalSpiderTest {
    private val context = RuntimeEnvironment.getApplication()
    private val server = MockWebServer().apply { start() }
    private val loaders = mutableListOf<URLClassLoader>()
    private val fixture = LocalFixture::class.java
    private val jarUrl = server.url("/fixture.jar").toString()
    private var pluginInit: Class<*>? = null
    private val runtime = LocalSpider(context) { file ->
        check(!file.canWrite() && file.name.matches(Regex("[0-9a-f]{64}\\.jar")))
        // Robolectric runs on a JVM. Load the fixture bytecode from the downloaded archive.
        object : URLClassLoader(arrayOf(file.toURI().toURL()), fixture.classLoader) {
            override fun loadClass(name: String, resolve: Boolean): Class<*> =
                when {
                    name == Init::class.java.name -> pluginInit ?: super.loadClass(name, resolve)
                    isHostClass(name) -> super.loadClass(name, resolve)
                    else -> findLoadedClass(name) ?: try { findClass(name) } catch (_: ClassNotFoundException) {
                        super.loadClass(name, resolve)
                    }
                }
        }.also { loaders.add(it) }
    }

    @After fun close() {
        runtime.close()
        loaders.forEach { it.close() }
        server.shutdown()
    }

    private fun jar(dex: ByteArray? = "dex\n035\u0000".toByteArray().copyOf(112), traversal: Boolean = false): ByteArray {
        val bytes = ByteArrayOutputStream()
        ZipOutputStream(bytes).use { zip ->
            // The JAR also brings an okhttp of its own, and a Spider that must lose to the host's.
            for (name in listOf(fixture.name, "okhttp3.Headers", "com.github.catvod.crawler.Spider")) {
                val path = name.replace('.', '/') + ".class"
                zip.putNextEntry(ZipEntry(path))
                fixture.getResourceAsStream("/$path")!!.use { it.copyTo(zip) }
            }
            if (dex != null) {
                zip.putNextEntry(ZipEntry("classes.dex"))
                zip.write(dex)
            }
            if (traversal) zip.putNextEntry(ZipEntry("../escape"))
        }
        return bytes.toByteArray()
    }

    private fun serve(bytes: ByteArray) = server.enqueue(MockResponse().addHeader("Connection", "close").setBody(Buffer().write(bytes)))

    private fun params(method: String = "homeContent", ext: String = "site", jar: String = jarUrl, wd: String = "电影") = buildJsonObject {
        put("rpcId", "call1"); put("jar", jar); put("siteKey", "fixture"); put("ext", ext)
        put("api", "csp_LocalFixture"); put("method", method); put("timeoutMs", "60000")
        put("wd", wd); put("pg", "2"); put("tid", "tv"); put("extend", """{"year":"2026"}"""); put("id", "42")
    }

    private suspend fun call(args: JsonObject) = runtime.handle("/spider/call", args)
    private fun JsonObject.field(key: String) = getValue(key).jsonPrimitive.content

    @Test fun bridgeRequiresOptInAndAbiSurvivesMinification() = runBlocking {
        val bridge = NativeReverseBridge(context, CoreClient(CoreEndpoint(apiBaseUrl = jarUrl, token = "")), this)
        suspend fun request(method: String) = bridge.handle("""{"id":"1","method":"$method","params":${params()}}""")
        assertTrue(request("/spider/call").contains("disabled"))
        bridge.setLocalT3(true)
        assertTrue(request("/health").contains("android-dex"))
        bridge.setLocalT3(false)
        assertTrue(request("/spider/call").contains("disabled"))
        assertEquals(0, server.requestCount)
        val rules = File("proguard-rules.pro").readLines()
        assertTrue(rules.contains("-keep class com.github.catvod.** { *; }"))
        assertTrue(rules.contains("-keep class com.google.gson.** { *; }"))
        assertTrue(rules.contains("-keep class com.google.zxing.** { *; }"))
    }

    object ApplicationInit {
        var app: Application? = null
        @JvmStatic fun init(application: Application) { app = application }
        @JvmStatic fun get(): Application? = app
    }

    object ThrowingInit {
        @JvmStatic fun init(context: Context) { error("no signature for ${context.packageName}") }
    }

    object BrokenInit {
        @JvmStatic fun init(context: Context) { check(context is Application) }
        @JvmStatic fun context(): Context? = null
    }

    @Test fun pluginContextMustBeReadyBeforeConstruction() = runBlocking {
        serve(jar())
        pluginInit = BrokenInit::class.java
        assertEquals("init", call(params()).field("stage"))
        pluginInit = ApplicationInit::class.java
        assertEquals("0", call(params()).field("code"))
        assertTrue(ApplicationInit.get() === context)
        runtime.reset()
        pluginInit = ThrowingInit::class.java
        assertEquals("0", call(params()).field("code"))
    }

    @Test fun jarsUseTheirOwnLibrariesAndTheHostsSpider() = runBlocking {
        serve(jar())
        assertEquals("0", call(params()).field("code"))
        val plugin = loaders.single()
        assertTrue(plugin.loadClass("okhttp3.Headers").classLoader === plugin)
        assertTrue(plugin.loadClass("okhttp3.Request").classLoader !== plugin)
        assertTrue(plugin.loadClass("com.google.gson.Gson").classLoader !== plugin)
        assertTrue(plugin.loadClass("com.google.zxing.MultiFormatWriter").classLoader !== plugin)
        assertTrue(plugin.loadClass("com.github.catvod.crawler.Spider") === com.github.catvod.crawler.Spider::class.java)
    }

    @Test fun interruptedPluginIsSkippedAcrossRestartButUpdatedJarCanRun() = runBlocking {
        val dir = context.codeCacheDir.resolve("tvbox-dex").apply { mkdirs() }
        val marker = dir.resolve("$jarUrl\nLocalFixture".encodeUtf8().sha256().hex() + ".running")
        marker.writeText("2") // the process died twice in a row while it ran
        assertEquals("quarantine", call(params()).field("stage"))
        assertEquals(0, server.requestCount)
        serve(jar())
        assertEquals("0", call(params(jar = "$jarUrl?v=2")).field("code"))
        assertEquals(listOf(marker), dir.listFiles()!!.filter { it.extension == "running" })
        // Once may have been Android or the user ending the process.
        marker.writeText("1")
        serve(jar())
        assertEquals("0", call(params()).field("code"))
        assertFalse(marker.exists())
    }

    @Test fun jarKeepsLoadingWhenItsCallerGivesUp() = runBlocking {
        server.enqueue(MockResponse().setBody(Buffer().write(jar())).setBodyDelay(1, TimeUnit.SECONDS))
        val impatient = JsonObject(params() + ("timeoutMs" to kotlinx.serialization.json.JsonPrimitive("200")))
        assertEquals("loading", call(impatient).field("stage"))
        assertEquals("0", call(params()).field("code"))
        assertEquals(1, server.requestCount)
        assertEquals("okhttp/3.15", server.takeRequest().getHeader("User-Agent"))
    }

    /** [bytes] behind [prefix], with the directory's offsets counted from the start of the file. */
    private fun shifted(prefix: ByteArray, bytes: ByteArray): ByteArray {
        val zip = ByteBuffer.wrap(bytes.copyOf()).order(ByteOrder.LITTLE_ENDIAN)
        val end = bytes.size - 22
        var at = zip.getInt(end + 16)
        zip.putInt(end + 16, at + prefix.size)
        while (at < end) {
            zip.putInt(at + 42, zip.getInt(at + 42) + prefix.size)
            at += 46 + zip.getShort(at + 28) + zip.getShort(at + 30) + zip.getShort(at + 32)
        }
        return prefix + zip.array()
    }

    @Test fun acceptsDisguisedJarsAndLooseMd5Marks() = runBlocking {
        val picture = byteArrayOf(0x89.toByte(), 'P'.code.toByte(), 'N'.code.toByte(), 'G'.code.toByte()) + ByteArray(500)
        val disguised = picture + jar()
        val md5 = disguised.toByteString().md5().hex().uppercase()
        val refs = listOf("$jarUrl;MD5;$md5;extra" to disguised, "$jarUrl;md5;" to shifted(picture, jar()), "$jarUrl;md5;abcdef" to jar())
        for ((ref, bytes) in refs) {
            serve(bytes)
            assertEquals(ref, "0", call(params(jar = ref)).field("code"))
        }
        val files = context.codeCacheDir.resolve("tvbox-dex").listFiles()!!
        assertEquals(refs.size, files.size)
        for (file in files) assertEquals("PK\u0003\u0004", file.readBytes().copyOf(4).decodeToString())
    }

    private fun fetch(url: String): Pair<Int, String> {
        val http = URL(url).openConnection() as HttpURLConnection
        http.setRequestProperty("Range", "bytes=0-")
        return http.responseCode to (http.errorStream ?: http.inputStream).use { it.readBytes().decodeToString() }
    }

    @Test fun proxyUrlsAreServedBySpiderUntilReset() = runBlocking {
        serve(jar())
        val scheme = call(params("playerContent", ext = "proxy")).field("data")
        val built = call(params("playerContent", ext = "getUrl")).field("data")
        val url = CoreJson.parseToJsonElement(scheme).jsonObject.field("url")
        assertTrue(url, url.startsWith("http://127.0.0.1:"))
        assertEquals(206 to "proxy:play:42:bytes=0-", fetch(url)) // though the other spider ran last
        val other = CoreJson.parseToJsonElement(built).jsonObject.getValue("url").jsonArray[1].jsonPrimitive.content
        assertEquals(206 to "getUrl:play:42:bytes=0-", fetch(other))
        val base = url.substringBefore('?')
        assertEquals(200 to "ok", fetch("$base?do=ck"))
        assertEquals(404, fetch(base.removeSuffix("/proxy") + "/other").first)
        runtime.reset()
        assertThrows(ConnectException::class.java) { fetch(url) }
        Unit
    }

    @Test fun invokesDownloadedFixtureAndResetsInstancesButKeepsReadOnlyCache() = runBlocking {
        val bytes = jar()
        serve(bytes)
        val ref = "$jarUrl;md5;${bytes.toByteString().md5().hex()}"
        suspend fun data(method: String) = call(params(method, jar = ref)).field("data")
        assertTrue(data("homeContent").contains("site-1"))
        assertTrue(data("homeContent").contains("site-2"))
        assertTrue(data("categoryContent").contains("tv22026"))
        assertTrue(data("searchContent").contains("电影"))
        assertTrue(data("detailContent").contains("42"))
        assertTrue(data("playerContent").contains("42.mp4"))
        assertEquals("0", runtime.handle("/spider/reset", params()).field("code"))
        assertTrue(data("homeContent").contains("site-1"))
        assertEquals(2, loaders.size)
        assertEquals(1, server.requestCount)
    }

    @Test fun rejectsJvmCorruptionTraversalAndWrongDigestBeforeLoading() = runBlocking {
        for (bad in listOf(jar(null), byteArrayOf(1, 2), jar(ByteArray(120)), jar(traversal = true))) {
            serve(bad)
            assertEquals("init", call(params()).field("stage"))
        }
        serve(jar())
        assertEquals("md5 mismatch", call(params(jar = "$jarUrl;md5;${"0".repeat(32)}")).field("error"))
        server.enqueue(MockResponse().setResponseCode(403))
        assertEquals("HTTP 403", call(params()).field("error"))
        assertEquals("init", call(params(jar = "file:///tmp/test.jar")).field("stage"))
        assertEquals(6, server.requestCount)
        assertTrue(loaders.isEmpty())
    }

    @Test fun failedSpidersAreIsolatedWithinOneJar() = runBlocking {
        serve(jar())
        for ((ext, error) in mapOf("native" to "UnsatisfiedLinkError", "signature" to "SecurityException", "missing" to "NoClassDefFoundError")) {
            val reply = call(params(ext = ext))
            assertEquals("init", reply.field("stage"))
            assertEquals("java.lang.$error", reply.field("error"))
        }
        assertEquals("java.lang.LinkageError", call(params("searchContent", wd = "throw")).field("error"))
        assertEquals("0", call(params()).field("code"))
        assertEquals(1, server.requestCount)
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun cancelAndDeadlineReleaseTheCaller() {
        serve(jar())
        runBlocking { assertEquals("0", call(params()).field("code")) }
        runTest {
            val slow = params("searchContent", wd = "wait")
            val first = async(start = CoroutineStart.UNDISPATCHED) { call(slow) }
            runtime.handle("/spider/cancel", slow)
            assertEquals("cancel", first.await().field("stage"))
            val second = async(start = CoroutineStart.UNDISPATCHED) { call(slow) }
            advanceTimeBy(44_999)
            assertFalse(second.isCompleted)
            advanceTimeBy(2)
            assertEquals("timeout", second.await().field("stage"))
        }
        runBlocking { assertEquals("0", call(params()).field("code")) }
    }
}
