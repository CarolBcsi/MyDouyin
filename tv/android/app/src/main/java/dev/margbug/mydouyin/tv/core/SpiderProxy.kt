package dev.margbug.mydouyin.tv.core

import java.io.BufferedInputStream
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.io.IOException
import java.io.InputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URLDecoder
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.SynchronousQueue
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

/**
 * The /proxy endpoint TVBox plugins expect of their host: [serve] answers a request's parameters with
 * the plugin's {status, MIME type, body[, headers]}, or null. It listens on 127.0.0.1 only.
 */
internal class SpiderProxy(private val serve: (Map<String, String>) -> Array<*>?) : Closeable {
    private val server = listen()
    private val workers = ThreadPoolExecutor(0, 32, 30, TimeUnit.SECONDS, SynchronousQueue()) { runnable ->
        Thread(runnable, "tvbox-proxy").apply { isDaemon = true }
    }
    val port: Int get() = server.localPort

    init {
        Thread({
            while (!server.isClosed) {
                val socket = try { server.accept() } catch (_: IOException) { continue }
                try {
                    workers.execute { runCatching { socket.use(::answer) } }
                } catch (_: RejectedExecutionException) {
                    runCatching { socket.close() }
                }
            }
        }, "tvbox-proxy-accept").apply { isDaemon = true }.start()
    }

    override fun close() {
        runCatching { server.close() }
        workers.shutdownNow()
    }

    private fun answer(socket: Socket) {
        socket.soTimeout = 15_000
        val head = readHead(socket.getInputStream()) ?: return
        val lines = head.split("\r\n")
        val (method, target) = lines[0].split(' ').takeIf { it.size == 3 } ?: return
        val out = socket.getOutputStream()
        fun reply(status: Int, type: String?, body: InputStream?, headers: Map<*, *> = emptyMap<Any, Any>()) {
            val text = StringBuilder("HTTP/1.1 $status ${if (status < 400) "OK" else "Error"}\r\nConnection: close\r\n")
            fun header(name: String, value: String) {
                if ((name + value).none { it == '\r' || it == '\n' }) text.append(name).append(": ").append(value).append("\r\n")
            }
            if (!type.isNullOrBlank()) header("Content-Type", type)
            for ((key, value) in headers) {
                val name = key?.toString() ?: continue
                // The body is written as is and ends with the connection.
                if (name.lowercase() in HOP_HEADERS || !type.isNullOrBlank() && name.equals("Content-Type", true)) continue
                header(name, value?.toString() ?: continue)
            }
            out.write(text.append("\r\n").toString().toByteArray())
            if (method != "HEAD") body?.copyTo(out, 32 * 1024)
            out.flush()
        }
        if (method != "GET" && method != "HEAD") return reply(405, null, null)
        if (target.substringBefore('?') != "/proxy") return reply(404, null, null)
        val params = LinkedHashMap<String, String>()
        for (pair in target.substringAfter('?', "").split('&')) {
            if (pair.isNotEmpty()) params[decode(pair.substringBefore('='))] = decode(pair.substringAfter('=', ""))
        }
        // Plugins look for the port that answers this before they use it.
        if (params["do"] == "ck") return reply(200, "text/plain; charset=utf-8", ByteArrayInputStream("ok".toByteArray()))
        // Plugins read Range and the like from the same map, by lowercase name.
        for (line in lines.drop(1)) {
            val name = line.substringBefore(':').trim().lowercase()
            if (':' in line && name !in params) params[name] = line.substringAfter(':').trim()
        }
        val result = try { serve(params) } catch (_: Throwable) { return reply(500, null, null) }
        val status = (result?.getOrNull(0) as? Number)?.toInt() ?: return reply(404, null, null)
        val body = when (val data = result.getOrNull(2)) {
            is InputStream -> data
            is ByteArray -> ByteArrayInputStream(data)
            is String -> ByteArrayInputStream(data.toByteArray())
            else -> null
        }
        try {
            reply(status, result.getOrNull(1) as? String, body, result.getOrNull(3) as? Map<*, *> ?: emptyMap<Any, Any>())
        } finally {
            runCatching { body?.close() }
        }
    }

    private fun readHead(stream: InputStream): String? {
        val input = BufferedInputStream(stream)
        val head = ByteArrayOutputStream()
        var matched = 0
        while (head.size() < 64 * 1024) {
            val b = input.read()
            if (b == -1) return null
            head.write(b)
            matched = if (b == END[matched].code) matched + 1 else if (b == '\r'.code) 1 else 0
            if (matched == END.length) return head.toString("UTF-8").removeSuffix(END)
        }
        return null
    }

    private fun decode(text: String): String =
        try { URLDecoder.decode(text, "UTF-8") } catch (_: IllegalArgumentException) { text }

    private companion object {
        const val END = "\r\n\r\n"
        val HOP_HEADERS = setOf("connection", "transfer-encoding", "keep-alive")
        val LOOPBACK: InetAddress = InetAddress.getByAddress(byteArrayOf(127, 0, 0, 1))

        // JARs that bring their own Proxy class find the host by trying 9978 to 9999.
        fun listen(): ServerSocket {
            for (port in SCANNED_PORTS) {
                try { return ServerSocket(port, 50, LOOPBACK) } catch (_: IOException) { }
            }
            return ServerSocket(0, 50, LOOPBACK)
        }
    }
}

internal val SCANNED_PORTS = 9978..9999
