package dev.margbug.mydouyin.tv.core

import android.app.Application
import android.content.Context
import android.util.Log
import com.github.catvod.crawler.Spider
import com.github.catvod.spider.Init
import dalvik.system.DexClassLoader
import java.io.File
import java.lang.reflect.Method
import java.lang.reflect.Modifier
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okio.ByteString.Companion.encodeUtf8
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.BlockingQueue
import java.util.concurrent.CancellationException
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutionException
import java.util.concurrent.FutureTask
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.locks.ReentrantLock
import kotlin.coroutines.resume
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

/**
 * Whether plugins share the host's [name]: the platform's classes, and the few of com.github.catvod that
 * the two sides call each other through. Anything else a JAR brings (okhttp3, okio, kotlin, gson, its own
 * com.github.catvod helpers) is its own copy, as the app's is another version with R8's names.
 */
internal fun isHostClass(name: String): Boolean = name in HOST_CLASSES || HOST_PACKAGES.any(name::startsWith)

private val HOST_CLASSES = setOf(
    "com.github.catvod.crawler.Spider", "com.github.catvod.crawler.SpiderDebug", "com.github.catvod.Proxy",
)
private val HOST_PACKAGES = listOf(
    "java.", "javax.", "android.", "androidx.", "dalvik.", "org.json.", "org.w3c.", "org.xml.", "org.xmlpull.",
    "org.apache.http.",
)

private class PluginClassLoader(file: File, cache: File) :
    DexClassLoader(file.path, cache.path, null, Spider::class.java.classLoader) {
    override fun loadClass(name: String, resolve: Boolean): Class<*> {
        if (isHostClass(name)) return super.loadClass(name, resolve)
        return synchronized(this) {
            findLoadedClass(name) ?: try { findClass(name) } catch (_: ClassNotFoundException) {
                super.loadClass(name, resolve)
            }
        }
    }
}

/** Only the core's authenticated reverse bridge can submit these companion RPCs. */
internal class LocalSpider(
    private val context: Application,
    private val loader: (File) -> ClassLoader = { PluginClassLoader(it, context.codeCacheDir) },
) {
    private val workers = pool("tvbox-dex", 6, ArrayBlockingQueue(12))
    // Loading goes on when the call that asked for it gives up: a search waits 15 s, and a big JAR
    // on a slow phone would otherwise start over with every call and never arrive.
    private val loading = pool("tvbox-dex-load", 8, LinkedBlockingQueue())
    private val directory = context.codeCacheDir.resolve("tvbox-dex")
    private val jars = SpiderJar(directory)
    private val active = mutableMapOf<File, Int>()
    private val calls = ConcurrentHashMap<String, FutureTask<JsonObject>>()
    @Volatile private var session = Session()
    private var server: SpiderProxy? = null

    private fun pool(name: String, size: Int, queue: BlockingQueue<Runnable>) =
        ThreadPoolExecutor(size, size, 30, TimeUnit.SECONDS, queue) { runnable ->
            Thread(runnable, name).apply { isDaemon = true }
        }.apply { allowCoreThreadTimeOut(true) }

    private class Plugin(val classes: ClassLoader, val proxy: Method?)

    private class Loading(download: () -> File, start: (File) -> Plugin) {
        val file = FutureTask(download)
        val plugin = FutureTask { start(file.join()) }
        fun failed() = file.failed() || plugin.failed()
    }

    private class Entry(val id: String, val jar: Loading, create: () -> Spider) {
        val spider = FutureTask(create)
        val lock = ReentrantLock()
        val since = System.nanoTime()
        @Volatile var used = since
    }

    private class Session {
        val jars = LinkedHashMap<String, Loading>()
        val spiders = LinkedHashMap<List<String>, Entry>()
        fun cancel() = synchronized(this) {
            spiders.values.forEach { it.spider.cancel(true) }
            spiders.clear()
            jars.clear()
        }
    }

    fun reset() {
        val old = session
        session = Session()
        old.cancel()
        calls.values.forEach { it.cancel(true) }
        workers.purge()
        loading.purge()
        synchronized(active) {
            active.keys.forEach { it.delete() }
            active.clear()
        }
        synchronized(this) {
            server?.close()
            server = null
        }
    }

    fun close() {
        reset()
        workers.shutdownNow()
        loading.shutdownNow()
    }

    suspend fun handle(path: String, params: JsonObject): JsonObject = try {
        val id = params.arg("rpcId")
        when (path) {
            "/health" -> buildJsonObject { put("status", "ok"); put("version", "android-dex") }
            "/spider/reset" -> { reset(); success() }
            "/spider/cancel" -> { calls[id]?.cancel(true); success() }
            "/spider/call" -> {
                require(id.isNotBlank())
                val timeout = params.arg("timeoutMs").toLongOrNull() ?: LIMIT_MS
                val state = session
                val spec = Spec(params)
                withTimeoutOrNull(timeout.coerceIn(1, LIMIT_MS)) {
                    suspendCancellableCoroutine { cont ->
                        val task = object : FutureTask<JsonObject>({ invoke(state, spec, params) }) {
                            fun reject() = set(failure("busy"))
                            override fun done() {
                                calls.remove(id, this)
                                // The caller is gone. If the process ends now, that is no crash of the plugin's.
                                if (isCancelled) release(spec.marker, abandon = true)
                                val reply = try { get() } catch (_: CancellationException) {
                                    failure("cancel")
                                } catch (t: Throwable) { failure("call", t.cause ?: t) }
                                cont.resume(reply)
                            }
                        }
                        if (calls.putIfAbsent(id, task) != null) {
                            cont.resume(failure("busy"))
                        } else {
                            cont.invokeOnCancellation { task.cancel(true) }
                            try { workers.execute(task) } catch (_: RejectedExecutionException) {
                                task.reject()
                            }
                        }
                    }
                } ?: failure(if (isLoading(state, spec)) "loading" else "timeout").also {
                    Log.w(TAG, "${spec.label} ${it.arg("stage")}")
                }
            }
            else -> failure("unsupported")
        }
    } catch (t: Throwable) { failure("request", t) }

    /** The site a request is for. */
    private inner class Spec(request: JsonObject) {
        val api = request.arg("api").removePrefix("csp_").removePrefix("com.github.catvod.spider.").also { require(it.matches(CLASS_NAME)) }
        val jar = request.arg("jar")
        val proxy = request.arg("proxy")
        val siteKey = request.arg("siteKey")
        val ext = request.arg("ext")
        val key = listOf(jar, api, siteKey, ext)
        val marker = directory.resolve((jar + "\n" + api).encodeUtf8().sha256().hex() + ".running")
        val label = "site=${siteKey.take(64).substringBefore('?').filterNot { it.isISOControl() }} " +
            "jar=${jar.substringBefore(';').toHttpUrlOrNull()?.redact()} class=$api method=${request.arg("method")}"
    }

    private fun isLoading(state: Session, spec: Spec): Boolean =
        synchronized(state) { state.spiders[spec.key] }?.let { !it.spider.isDone && !it.overdue() } == true

    private fun Entry.overdue() = System.nanoTime() - since > TimeUnit.MILLISECONDS.toNanos(LOAD_MS)

    /**
     * Marks that plugin code runs. The file outlives the process when native code brings it down, and
     * the second time in a row that happens the plugin is left alone for a while. Once is not enough:
     * Android also kills a process in the background, or the user does.
     */
    private fun acquire(marker: File): Boolean {
        synchronized(active) {
            val count = active[marker] ?: 0
            if (count == 0) {
                val deaths = deaths(marker)
                if (deaths >= MAX_DEATHS) return false
                check(directory.isDirectory || directory.mkdirs() || directory.isDirectory)
                marker.writeText((deaths + 1).toString())
            }
            active[marker] = count + 1
        }
        return true
    }

    private fun deaths(marker: File): Int =
        if (!marker.isFile || System.currentTimeMillis() - marker.lastModified() > QUARANTINE_MS) 0
        else marker.readText().toIntOrNull() ?: 1

    private fun release(marker: File, abandon: Boolean = false) {
        synchronized(active) {
            val left = (active[marker] ?: return) - 1
            if (left == 0 || abandon) {
                active.remove(marker)
                marker.delete()
            } else active[marker] = left
        }
    }

    private fun invoke(state: Session, spec: Spec, request: JsonObject): JsonObject {
        if (synchronized(active) { spec.marker !in active && deaths(spec.marker) >= MAX_DEATHS }) {
            Log.w(TAG, "quarantined ${spec.label}")
            return failure("quarantine")
        }
        Log.d(TAG, spec.label)
        return try {
            call(state, spec, request)
        } catch (t: Throwable) {
            Log.w(TAG, "${spec.label} ${t.javaClass.name}")
            throw t
        }.also { if (it["stage"] != null) Log.w(TAG, "${spec.label} ${it["stage"]} ${it["error"]}") }
    }

    private fun entry(state: Session, spec: Spec): Entry {
        val (entry, fresh) = synchronized(state) {
            state.spiders[spec.key]?.let { return@synchronized it to false }
            val jar = state.jars[spec.jar]?.takeUnless { it.failed() } ?: Loading(
                { jars.load(spec.jar, spec.proxy) }, { start(state, it) },
            ).also {
                state.jars.remove(spec.jar)
                if (state.jars.size >= 8) state.jars.remove(state.jars.keys.first())
                state.jars[spec.jar] = it
            }
            if (state.spiders.size >= 32) state.spiders.remove(state.spiders.keys.first())
            val id = spec.key.joinToString("\n").encodeUtf8().sha256().hex().take(16)
            Entry(id, jar) { create(state, spec, jar) }.also { state.spiders[spec.key] = it } to true
        }
        if (fresh) loading.execute(entry.spider)
        return entry
    }

    private fun create(state: Session, spec: Spec, jar: Loading): Spider {
        jar.file.join() // no plugin code runs yet
        if (!acquire(spec.marker)) throw SpiderJarException("quarantine")
        try {
            val type = jar.plugin.join().classes.loadClass("com.github.catvod.spider.${spec.api}").asSubclass(Spider::class.java)
            checkCurrent(state)
            return type.getDeclaredConstructor().newInstance().also {
                it.siteKey = spec.siteKey
                it.init(context, spec.ext)
            }
        } finally {
            release(spec.marker)
        }
    }

    private fun checkCurrent(state: Session) = check(state === session && !Thread.currentThread().isInterrupted)

    private fun call(state: Session, spec: Spec, request: JsonObject): JsonObject {
        val entry = entry(state, spec)
        if (!entry.spider.isDone && entry.overdue()) {
            synchronized(state) { if (state.spiders[spec.key] === entry) state.spiders.remove(spec.key) }
            entry.spider.cancel(true)
            return failure("timeout")
        }
        val spider = try { entry.spider.get() } catch (e: ExecutionException) {
            synchronized(state) { if (state.spiders[spec.key] === entry) state.spiders.remove(spec.key) }
            return failure("init", e.cause)
        }
        entry.lock.lockInterruptibly()
        try {
            checkCurrent(state)
            if (!acquire(spec.marker)) return failure("quarantine")
            try {
                entry.used = System.nanoTime()
                return run(spider, entry.id, request)
            } finally {
                release(spec.marker)
            }
        } finally {
            entry.lock.unlock()
        }
    }

    private fun run(spider: Spider, id: String, request: JsonObject): JsonObject {
        fun arg(key: String) = request.arg(key)
        val method = arg("method")
        val result = when (method) {
            "homeContent" -> spider.homeContent(arg("filter").toBoolean())
            "homeVideoContent" -> spider.homeVideoContent()
            "categoryContent" -> spider.categoryContent(
                arg("tid"), arg("pg"), arg("filter").toBoolean(),
                CoreJson.decodeFromString<HashMap<String, String>>(arg("extend").ifBlank { "{}" }),
            )
            "detailContent" -> spider.detailContent(listOf(arg("id")))
            "searchContent" -> spider.searchContent(arg("wd"), arg("quick").toBoolean(), arg("pg"))
            "playerContent" -> spider.playerContent(arg("flag"), arg("id"), emptyList())
            "action" -> spider.action(arg("action"))
            else -> return failure("unsupported")
        }.orEmpty().ifBlank { "{}" }
        require(result.length <= 2 * 1024 * 1024)
        if (method == "action") return success(result)
        val parsed = CoreJson.parseToJsonElement(result) as JsonObject
        val served = localize(parsed, id)
        return success(if (served == parsed) result else served.toString())
    }

    /** Points the proxy URLs of a reply at this process's server, naming the spider that serves them. */
    private fun localize(value: JsonElement, id: String, key: String = ""): JsonElement = when {
        value is JsonObject -> JsonObject(value.mapValues { (name, child) -> localize(child, id, name) })
        value is JsonArray -> JsonArray(value.map { localize(it, id, key) })
        value is JsonPrimitive && value.isString && key in URL_KEYS -> {
            val url = value.content.trim()
            val query = when {
                url.startsWith("proxy://", true) -> url.substring("proxy://".length)
                else -> LOOPBACK_URL.find(url)?.takeIf {
                    val port = it.groupValues[1].toIntOrNull()
                    port == com.github.catvod.Proxy.getPort() || port in SCANNED_PORTS
                }?.let { url.substring(it.range.last + 1) }
            }
            // The id goes first: what follows may end in TVBox's "@Referer=..." marks.
            if (query == null) value
            else JsonPrimitive("${com.github.catvod.Proxy.getUrl(true)}?$SPIDER_PARAM=$id&${query.removePrefix("?")}")
        }
        else -> value
    }

    /** Answers the loopback server: by the spider the URL names, else by the one used last. */
    private fun serve(state: Session, params: Map<String, String>): Array<*>? {
        val id = params[SPIDER_PARAM]
        val args = HashMap(params).apply { remove(SPIDER_PARAM) }
        val ready = synchronized(state) { state.spiders.values.filter { it.spider.isDone && !it.spider.failed() } }
            .sortedByDescending { it.used }
        val named = ready.firstOrNull { it.id == id } ?: params["siteKey"]?.let { key -> ready.firstOrNull { it.spider.get().siteKey == key } }
        val first = named ?: ready.firstOrNull() ?: return null
        first.spider.get().proxy(args)?.let { return it }
        // Playlists a plugin wrote itself name no spider, and may be another JAR's than the last one used.
        val jars = if (named != null) listOf(named.jar) else ready.map { it.jar }.distinct()
        for (jar in jars) {
            val reply = runCatching { jar.plugin.get().proxy?.invoke(null, args) }
                .onFailure { Log.w(TAG, "proxy ${(it.cause ?: it).javaClass.name}") }.getOrNull()
            if (reply is Array<*>) return reply
        }
        return null
    }

    private fun start(state: Session, file: File): Plugin {
        checkCurrent(state)
        Init.init(context)
        synchronized(this) {
            checkCurrent(state)
            // Before the plugin's own code: it may ask for the port as it starts.
            val running = server ?: SpiderProxy { serve(session, it) }.also { server = it }
            com.github.catvod.Proxy.set(running.port)
        }
        val classes = loader(file)
        val init = classes.loadClass(Init::class.java.name)
        if (init != Init::class.java) {
            val start = init.methods.filter { it.name == "init" && Modifier.isStatic(it.modifiers) }.let { all ->
                listOf(Context::class.java, Application::class.java).firstNotNullOfOrNull { type ->
                    all.firstOrNull { it.parameterTypes.contentEquals(arrayOf(type)) }
                }
            }
            // TVBox apps go on when this throws: many spiders need nothing of what it sets up.
            try { start?.invoke(null, context) } catch (t: ReflectiveOperationException) {
                Log.w(TAG, "Init ${(t.cause ?: t).javaClass.name}")
            }
            // Guard constructors may enter JNI before Spider.init is called.
            for (name in listOf("context", "get")) {
                val getter = try { init.getMethod(name) } catch (_: NoSuchMethodException) { continue }
                if (Modifier.isStatic(getter.modifiers) && Context::class.java.isAssignableFrom(getter.returnType)) {
                    check(getter.invoke(null) != null) { "Init.$name returned null" }
                }
            }
        }
        val proxy = runCatching {
            classes.loadClass("com.github.catvod.spider.Proxy").getMethod("proxy", Map::class.java)
        }.getOrNull()?.takeIf { Modifier.isStatic(it.modifiers) }
        return Plugin(classes, proxy)
    }

    private fun success(data: String = "{}") = buildJsonObject { put("code", 0); put("data", data) }
    private fun failure(stage: String, cause: Throwable? = null) = buildJsonObject {
        val why = cause?.cause ?: cause
        put("code", 1)
        put("stage", if (why is SpiderJarException && why.message == "quarantine") "quarantine" else stage)
        put("error", (why as? SpiderJarException)?.message ?: why?.javaClass?.name ?: stage)
    }

    companion object {
        /** The longest a call may take. Go asks for less (androidCallLimit). */
        const val LIMIT_MS = 45_000L
        // The download's own limit, and then the DEX and the plugin's init.
        private const val LOAD_MS = 120_000L
        private const val MAX_DEATHS = 2
        private const val QUARANTINE_MS = 60 * 60 * 1000L
        private const val TAG = "LocalSpider"
        /** androidProxyParam in Go, which keeps these URLs on this device while a desktop is paired. */
        private const val SPIDER_PARAM = "mdt3"
        private val CLASS_NAME = Regex("[a-zA-Z_$][a-zA-Z0-9_$]*")
        private val URL_KEYS = setOf("url", "vod_pic", "danmaku")
        private val LOOPBACK_URL = Regex("""^http://(?:127\.0\.0\.1|localhost):(\d{1,5})/proxy\?""", RegexOption.IGNORE_CASE)
    }
}

private fun JsonObject.arg(key: String) = this[key]?.jsonPrimitive?.content.orEmpty()

/** Runs the task here unless another thread has, and gives its result or its own exception. */
private fun <T> FutureTask<T>.join(): T {
    run()
    return try { get() } catch (e: ExecutionException) { throw e.cause ?: e }
}

private fun FutureTask<*>.failed(): Boolean =
    isDone && try { get(); false } catch (_: ExecutionException) { true } catch (_: CancellationException) { true }
