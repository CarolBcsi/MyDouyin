package dev.margbug.mydouyin.tv.core

import java.io.DataInputStream
import java.io.File
import java.io.FileOutputStream
import java.io.OutputStream
import java.io.RandomAccessFile
import java.net.InetSocketAddress
import java.net.Proxy
import java.net.URI
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import java.util.zip.CRC32
import java.util.zip.ZipFile
import okhttp3.Credentials
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.ByteString.Companion.encodeUtf8
import okio.ByteString.Companion.toByteString

/** Why a JAR can't be used, in words that hold nothing of its URL. */
internal class SpiderJarException(message: String) : Exception(message)

/** Go resolves subscription-relative paths before sending the companion RPC. */
internal class SpiderJar(private val directory: File) {
    // The download outlives the call that asked for it (LocalSpider), so a slow phone still gets its JAR.
    private val client = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS).readTimeout(20, TimeUnit.SECONDS).callTimeout(90, TimeUnit.SECONDS).build()
    private val locks = Array(16) { Any() }
    private val publish = Any()

    fun load(ref: String, proxy: String = ""): File {
        val parts = ref.split(';')
        val url = parts.first().trim().toHttpUrl()
        require(url.username.isEmpty() && url.password.isEmpty())
        // Subscriptions write ";md5;" with nothing after it, other marks behind it, or a word for the hash.
        val md5 = parts.drop(1).map { it.trim() }.zipWithNext()
            .firstOrNull { (key, value) -> key.equals("md5", true) && value.matches(MD5) }?.second?.lowercase()
        val name = ref.encodeUtf8().sha256().hex() + ".jar"
        val target = File(directory, name)
        synchronized(locks[name.hashCode() and 15]) {
            check(directory.isDirectory || directory.mkdirs() || directory.isDirectory)
            if (target.isFile && !target.canWrite() && target.length() in 1..MAX_JAR &&
                (md5 != null || System.currentTimeMillis() - target.lastModified() in 0..CACHE_MS) &&
                runCatching { validate(target) }.isSuccess
            ) return target
            val raw = File.createTempFile("raw-", ".tmp", directory)
            val tmp = File.createTempFile("download-", ".tmp", directory)
            try {
                val request = Request.Builder().url(url).header("User-Agent", USER_AGENT).build()
                val hash = MessageDigest.getInstance("MD5")
                through(proxy).newCall(request).execute().use { response ->
                    if (!response.isSuccessful) throw SpiderJarException("HTTP ${response.code}")
                    val body = checkNotNull(response.body)
                    if (body.contentLength() > MAX_JAR) throw SpiderJarException("JAR too large")
                    FileOutputStream(raw).use { out ->
                        val input = body.byteStream()
                        val buffer = ByteArray(32 * 1024)
                        var size = 0L
                        while (true) {
                            check(!Thread.currentThread().isInterrupted)
                            val n = input.read(buffer)
                            if (n == -1) break
                            size += n
                            if (size > MAX_JAR) throw SpiderJarException("JAR too large")
                            hash.update(buffer, 0, n)
                            out.write(buffer, 0, n)
                        }
                    }
                }
                if (md5 != null && hash.digest().toByteString().hex() != md5) throw SpiderJarException("md5 mismatch")
                FileOutputStream(tmp).use { out ->
                    // Android 14 requires the file to be read-only before any DEX bytes are written.
                    check(tmp.setReadOnly())
                    unwrap(raw, out)
                }
                validate(tmp)
                synchronized(publish) {
                    check(!Thread.currentThread().isInterrupted)
                    var remaining = MAX_CACHE - tmp.length()
                    val others = directory.listFiles().orEmpty().filter { it != target && it.extension == "jar" }
                    for (old in others.sortedByDescending { it.lastModified() }) {
                        if (old.length() <= remaining) remaining -= old.length() else check(old.delete())
                    }
                    check(tmp.renameTo(target))
                    // Left behind when the process was killed during a download.
                    for (old in directory.listFiles().orEmpty()) {
                        if (old.extension == "tmp" && System.currentTimeMillis() - old.lastModified() > CACHE_MS) old.delete()
                    }
                }
                return target
            } finally {
                raw.delete()
                tmp.delete()
            }
        }
    }

    /** MyTV's own proxy setting, as Go resolved it for this JAR; empty is direct. */
    private fun through(proxy: String): OkHttpClient {
        val uri = proxy.takeIf { it.isNotBlank() }?.let(::URI) ?: return client
        val host = uri.host ?: return client
        val socks = uri.scheme.startsWith("socks", true)
        val port = if (uri.port > 0) uri.port else if (socks) 1080 else 80
        val builder = client.newBuilder().proxy(Proxy(if (socks) Proxy.Type.SOCKS else Proxy.Type.HTTP, InetSocketAddress(host, port)))
        val login = uri.userInfo
        if (!socks && login != null) builder.proxyAuthenticator { _, response ->
            if (response.request.header("Proxy-Authorization") != null) null
            else response.request.newBuilder()
                .header("Proxy-Authorization", Credentials.basic(login.substringBefore(':'), login.substringAfter(':', ""))).build()
        }
        return builder.build()
    }

    /**
     * Copies the ZIP inside [raw] to [out]. Many hosts serve the JAR behind a picture or some text;
     * the JVM reads such a file, but Android's class loader wants the archive at its first byte.
     * The offsets in its directory may count from the start of the file or of the archive.
     */
    private fun unwrap(raw: File, out: OutputStream) = RandomAccessFile(raw, "r").use { file ->
        val notZip = SpiderJarException("not a JAR")
        val tail = ByteArray(minOf(file.length(), 22L + 0xFFFF).toInt())
        val tailAt = file.length() - tail.size
        file.seek(tailAt)
        file.readFully(tail)
        val end = ByteBuffer.wrap(tail).order(ByteOrder.LITTLE_ENDIAN)
        val at = (tail.size - 22 downTo 0).firstOrNull { end.getInt(it) == 0x06054b50 } ?: throw notZip
        val size = end.getInt(at + 12)
        val directoryAt = tailAt + at - size
        val shift = directoryAt - end.getInt(at + 16)
        if (size !in 46..MAX_DIRECTORY || directoryAt < 0 || shift < 0) throw notZip
        val directory = ByteArray(size)
        file.seek(directoryAt)
        file.readFully(directory)
        val entries = ByteBuffer.wrap(directory).order(ByteOrder.LITTLE_ENDIAN)
        val offsets = mutableListOf<Int>()
        var pos = 0
        while (pos + 46 <= size) {
            if (entries.getInt(pos) != 0x02014b50) throw notZip
            offsets += pos + 42
            pos += 46 + (28..32 step 2).sumOf { entries.getShort(pos + it).toInt() and 0xFFFF }
        }
        val start = offsets.minOf { entries.getInt(it) } + shift
        if (start !in 0 until directoryAt) throw notZip
        for (it in offsets) entries.putInt(it, (entries.getInt(it) + shift - start).toInt())
        end.putInt(at + 16, (directoryAt - start).toInt())
        end.putShort(at + 20, 0) // the archive's comment is left out
        file.seek(start)
        val buffer = ByteArray(32 * 1024)
        var left = directoryAt - start
        while (left > 0) {
            val n = file.read(buffer, 0, minOf(left, buffer.size.toLong()).toInt())
            if (n == -1) throw notZip
            out.write(buffer, 0, n)
            left -= n
        }
        out.write(directory)
        out.write(tail, at, 22)
    }

    private fun validate(file: File) {
        val buffer = ByteArray(32 * 1024)
        ZipFile(file).use { zip ->
            var total = 0L
            var primary = false
            for (entry in zip.entries()) {
                val path = entry.name
                require(!path.startsWith('/') && '\\' !in path && ".." !in path.split('/'))
                require(entry.size in 0..MAX_DEX)
                total += entry.size
                require(total <= MAX_DEX)
                if (!path.matches(DEX_NAME)) continue
                if (path == "classes.dex") {
                    require(!primary)
                    primary = true
                }
                val crc = CRC32()
                DataInputStream(zip.getInputStream(entry)).use { input ->
                    val magic = ByteArray(DEX_MAGIC.size)
                    input.readFully(magic)
                    require(entry.size >= 112 && magic.contentEquals(DEX_MAGIC))
                    crc.update(magic)
                    var bytes = magic.size.toLong()
                    while (true) {
                        check(!Thread.currentThread().isInterrupted)
                        val n = input.read(buffer)
                        if (n == -1) break
                        bytes += n
                        require(bytes <= entry.size)
                        crc.update(buffer, 0, n)
                    }
                    require(bytes == entry.size && crc.value == entry.crc)
                }
            }
            if (!primary) throw SpiderJarException("no classes.dex")
        }
    }

    private companion object {
        const val MAX_JAR = 32L * 1024 * 1024
        const val MAX_DEX = 96L * 1024 * 1024
        const val MAX_CACHE = 96L * 1024 * 1024
        const val CACHE_MS = 24 * 60 * 60 * 1000L
        const val MAX_DIRECTORY = 8 * 1024 * 1024
        // What TVBox apps send. Some hosts answer other clients with a web page or 403.
        const val USER_AGENT = "okhttp/3.15"
        val MD5 = Regex("[a-fA-F0-9]{32}")
        val DEX_MAGIC = "dex\n".toByteArray()
        val DEX_NAME = Regex("classes[0-9]*\\.dex")
    }
}
