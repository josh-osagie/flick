package dev.joshosagie.flick.native

import android.content.ClipData
import android.content.ClipboardManager
import android.content.ContentValues
import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.provider.MediaStore
import android.util.Base64
import android.widget.Toast
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.security.MessageDigest
import java.util.UUID
import java.util.concurrent.CopyOnWriteArraySet
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.ScheduledFuture
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import javax.net.ssl.HostnameVerifier

data class SessionStatus(
    val status: String,
    val latencyMs: Long? = null,
    val host: String? = null,
    val peerName: String? = null,
    val lastError: String? = null,
)

/**
 * Persistent mTLS WebSocket Control Lane client for Android.
 *
 * - Discovers the paired Windows desktop via mDNS / UDP / cached IP.
 * - Connects to `wss://<host>:<port>/ws` using Android Keystore mTLS + pinned SHA-256 cert.
 * - Sends `hello`, replies to `ping` with `pong`, and sends periodic 15s `ping` frames to track RTT.
 * - Writes incoming `clip_text` directly to Android ClipboardManager on the main thread with 3s EchoGuard.
 * - Exponential-backoff reconnect loop (1s -> 2s -> 4s -> 8s -> 15s cap) and Wi-Fi change triggers.
 */
class FlickControlClient(
    private val context: Context,
    private val pairingClient: FlickPairingClient,
    private val discoveryClient: FlickDiscoveryClient,
    private val historyStore: FlickHistoryStore = FlickHistoryStore(context),
) {
    companion object {
        private const val PROTOCOL_VERSION = 1
        const val MAX_INLINE_IMAGE_BYTES = 2 * 1024 * 1024 // 2 MB
        private const val ECHO_TTL_MS = 3_000L
        private const val INITIAL_PING_DELAY_MS = 250L
        private const val PING_INTERVAL_MS = 15_000L
        private const val DIRECT_CONNECT_TIMEOUT_MS = 2_500L
        private const val DISCOVERY_CONNECT_TIMEOUT_MS = 5_000L
        private val BACKOFF_DELAYS_MS = longArrayOf(1_000L, 2_000L, 4_000L, 8_000L, 15_000L)

        fun sha256Hex(bytes: ByteArray): String {
            val digest = MessageDigest.getInstance("SHA-256").digest(bytes)
            return digest.joinToString(separator = "") { b -> "%02x".format(b) }
        }

        fun sha256Hex(text: String): String = sha256Hex(text.toByteArray(Charsets.UTF_8))
    }

    private val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
    private val mainHandler = Handler(Looper.getMainLooper())
    private val scheduler = Executors.newSingleThreadScheduledExecutor { r ->
        Thread(r, "flick-control-lane").apply { isDaemon = true }
    }
    private val downloadExecutor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "flick-file-downloader").apply { isDaemon = true }
    }
    private val fileDownloader = FlickFileDownloader(context, pairingClient)

    private val echoGuard = EchoGuard(ECHO_TTL_MS)
    private val pingSeq = AtomicLong(1L)
    private val networkCallbackRegistered = AtomicBoolean(false)
    private val statusListeners = CopyOnWriteArraySet<() -> Unit>()

    @Volatile
    private var shouldRun = false

    @Volatile
    private var paused = false

    @Volatile
    private var connected = false

    @Volatile
    private var latencyMs: Long? = null

    @Volatile
    private var activeHost: String? = null

    @Volatile
    private var activePort: Int? = null

    @Volatile
    private var activePeerName: String? = null

    @Volatile
    private var lastError: String? = null

    @Volatile
    private var activeSocket: WebSocket? = null

    @Volatile
    private var activeHttpClient: OkHttpClient? = null

    private var reconnectFuture: ScheduledFuture<*>? = null
    private var pingFuture: ScheduledFuture<*>? = null
    private var backoffIndex = 0
    private var generation = 0L

    private val connectivityManager =
        context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager

    private val wifiCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            triggerImmediateReconnect()
        }

        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            triggerImmediateReconnect()
        }

        override fun onLost(network: Network) {
            scheduler.execute {
                if (!shouldRun) return@execute
                closeActiveSocketLocked(normal = false)
                backoffIndex = 0
                scheduleReconnectLocked(delayMs = BACKOFF_DELAYS_MS[0])
            }
        }
    }

    fun connectToPairedPeer() {
        scheduler.execute {
            val peer = pairingClient.getPinnedPeer()
            if (peer == null) {
                shouldRun = false
                connected = false
                latencyMs = null
                activeHost = null
                activePort = null
                activePeerName = null
                return@execute
            }

            val sameConnectedEndpoint =
                shouldRun &&
                    connected &&
                    activeSocket != null &&
                    activePeerName == peer.deviceName &&
                    (peer.lastKnownIp.isNullOrBlank() || activeHost == peer.lastKnownIp) &&
                    (peer.lastKnownPort == null || activePort == peer.lastKnownPort)

            activePeerName = peer.deviceName
            if (sameConnectedEndpoint) {
                return@execute
            }

            shouldRun = true
            backoffIndex = 0
            notifyStatusChanged()
            registerWifiCallback()
            cancelReconnectLocked()
            attemptConnectLocked(tryDirectFirst = true)
        }
    }

    fun disconnectPeer() {
        shouldRun = false
        connected = false
        latencyMs = null
        lastError = null
        scheduler.execute {
            shouldRun = false
            generation++
            cancelReconnectLocked()
            cancelPingLocked()
            unregisterWifiCallback()
            closeActiveSocketLocked(normal = true)
            connected = false
            latencyMs = null
            lastError = null
            notifyStatusChanged()
        }
    }

    fun setPaused(isPaused: Boolean) {
        paused = isPaused
        notifyStatusChanged()
    }

    fun isPaused(): Boolean = paused

    fun isEchoSuppressed(text: String): Boolean {
        if (text.isEmpty()) return false
        return echoGuard.shouldSuppressOutgoing(sha256Hex(text))
    }

    fun addStatusListener(listener: () -> Unit) {
        statusListeners.add(listener)
    }

    fun removeStatusListener(listener: () -> Unit) {
        statusListeners.remove(listener)
    }

    private fun notifyStatusChanged() {
        for (listener in statusListeners) {
            try {
                listener()
            } catch (_: Exception) {
            }
        }
    }

    fun getSessionStatus(): SessionStatus {
        val peer = pairingClient.getPinnedPeer()
        val status = when {
            peer == null -> "unpaired"
            !shouldRun && !connected -> "disconnected"
            paused -> "paused"
            connected -> "connected"
            else -> "searching"
        }

        val hostDisplay = when {
            activeHost != null && activePort != null -> "${activeHost}:${activePort}"
            activeHost != null -> activeHost
            peer?.lastKnownIp != null && peer.lastKnownPort != null -> "${peer.lastKnownIp}:${peer.lastKnownPort}"
            peer?.lastKnownIp != null -> peer.lastKnownIp
            else -> null
        }

        return SessionStatus(
            status = status,
            latencyMs = if (connected) latencyMs else null,
            host = hostDisplay,
            peerName = activePeerName ?: peer?.deviceName,
            lastError = if (connected) null else lastError,
        )
    }

    fun getActiveEndpoint(): Pair<String, Int>? {
        val host = activeHost?.takeIf { it.isNotBlank() } ?: return null
        val port = activePort?.takeIf { it in 1..65535 } ?: return null
        return if (connected) host to port else null
    }

    /**
     * Explicit user-initiated text send (e.g. Android `ACTION_PROCESS_TEXT` or Share Sheet).
     * Reuses the open Control Lane WebSocket when connected, or opens a fast one-shot mTLS
     * connection if the app was cold-started in the background.
     *
     * Returns the paired desktop's display name on success.
     */
    fun sendClipboardTextImmediate(text: String, timeoutMs: Long = 5_000L): String {
        if (text.isEmpty()) {
            throw IllegalArgumentException("Text is empty")
        }

        val peer = pairingClient.getPinnedPeer()
            ?: throw IllegalStateException("No paired PC — open Flick to pair")

        val identity = pairingClient.getOrCreateIdentity()
        val id = UUID.randomUUID().toString()
        val ts = System.currentTimeMillis()
        val startNs = System.nanoTime()
        val hash = sha256Hex(text)
        val frame = JSONObject().apply {
            put("type", "clip_text")
            put("id", id)
            put("originDeviceId", identity.deviceId)
            put("text", text)
            put("sha256", hash)
            put("timestampMs", ts)
        }.toString()

        val peerName = sendControlFrameImmediate(peer, identity, frame, timeoutMs)
        val elapsedMs = ((System.nanoTime() - startNs) / 1_000_000L).coerceAtLeast(1L)
        historyStore.prepend(
            TransferHistoryRecord(
                id = id,
                direction = "outgoing",
                kind = "text",
                peerName = peerName,
                previewText = text,
                sizeBytes = text.toByteArray(Charsets.UTF_8).size.toLong(),
                elapsedMs = elapsedMs,
                timestampMs = ts,
            ),
        )
        return peerName
    }

    /**
     * Explicit user-initiated inline image send (<= 2 MB) over the mTLS Control Lane.
     * Reuses the open Control Lane WebSocket when connected, or opens a fast one-shot mTLS
     * connection if the app was cold-started via Android's Share Sheet.
     *
     * Returns the paired desktop's display name on success.
     */
    fun sendClipboardImageImmediate(
        bytes: ByteArray,
        mimeType: String,
        fileName: String,
        timeoutMs: Long = 8_000L,
    ): String {
        if (bytes.isEmpty()) {
            throw IllegalArgumentException("Image is empty")
        }
        if (bytes.size > MAX_INLINE_IMAGE_BYTES) {
            throw IllegalArgumentException("Image exceeds 2 MB inline threshold")
        }

        val peer = pairingClient.getPinnedPeer()
            ?: throw IllegalStateException("No paired PC — open Flick to pair")
        val identity = pairingClient.getOrCreateIdentity()
        val id = UUID.randomUUID().toString()
        val ts = System.currentTimeMillis()
        val startNs = System.nanoTime()
        val hash = sha256Hex(bytes)
        val normalizedMime = mimeType.ifBlank { "image/png" }
        val normalizedName = fileName.ifBlank { "screenshot-$ts.png" }
        val frame = JSONObject().apply {
            put("type", "clip_image")
            put("id", id)
            put("originDeviceId", identity.deviceId)
            put("mimeType", normalizedMime)
            put("fileName", normalizedName)
            put("dataBase64", Base64.encodeToString(bytes, Base64.NO_WRAP))
            put("sizeBytes", bytes.size)
            put("sha256", hash)
            put("timestampMs", ts)
        }.toString()

        val peerName = sendControlFrameImmediate(peer, identity, frame, timeoutMs)
        val elapsedMs = ((System.nanoTime() - startNs) / 1_000_000L).coerceAtLeast(1L)
        historyStore.prepend(
            TransferHistoryRecord(
                id = id,
                direction = "outgoing",
                kind = "image",
                peerName = peerName,
                fileName = normalizedName,
                sizeBytes = bytes.size.toLong(),
                elapsedMs = elapsedMs,
                timestampMs = ts,
            ),
        )
        return peerName
    }

    private fun sendControlFrameImmediate(
        peer: PinnedPeer,
        identity: LocalDeviceIdentity,
        frame: String,
        timeoutMs: Long,
    ): String {
        val peerName = activePeerName ?: peer.deviceName

        // Fast path: reuse live Control Lane socket if already connected.
        val existingSocket = activeSocket
        if (connected && existingSocket != null && existingSocket.send(frame)) {
            return peerName
        }

        // Cold-start / disconnected path: one-shot mTLS WebSocket send.
        val (sslContext, trustManager) = pairingClient.buildMtlsSslContext(peer)
        val cachedIp = peer.lastKnownIp?.trim()?.takeIf { it.isNotEmpty() }
        val candidates = mutableListOf<DiscoveredEndpoint>()
        if (cachedIp != null) {
            candidates.add(
                DiscoveredEndpoint(
                    host = cachedIp,
                    port = peer.lastKnownPort ?: FlickDiscoveryClient.DEFAULT_LAN_PORT,
                    deviceName = peer.deviceName,
                    source = "cached",
                ),
            )
        }

        var lastFailure: Throwable? = null
        for (candidate in candidates) {
            try {
                sendOneShotWebSocketFrame(candidate, sslContext, trustManager, identity, frame, minOf(timeoutMs, 3_500L))
                pairingClient.updatePinnedPeerEndpoint(candidate.host, candidate.port)
                return candidate.deviceName ?: peer.deviceName
            } catch (e: Exception) {
                lastFailure = e
            }
        }

        val discovered = discoveryClient.discoverPeer(peer, timeoutMs = 2_500L)
            ?: throw IllegalStateException(lastFailure?.message ?: "PC not reachable on Wi-Fi")

        sendOneShotWebSocketFrame(discovered, sslContext, trustManager, identity, frame, timeoutMs)
        pairingClient.updatePinnedPeerEndpoint(discovered.host, discovered.port)
        return discovered.deviceName ?: peer.deviceName
    }

    private fun sendOneShotWebSocketFrame(
        endpoint: DiscoveredEndpoint,
        sslContext: javax.net.ssl.SSLContext,
        trustManager: javax.net.ssl.X509TrustManager,
        identity: LocalDeviceIdentity,
        clipFrameJson: String,
        timeoutMs: Long,
    ) {
        val client = OkHttpClient.Builder()
            .sslSocketFactory(sslContext.socketFactory, trustManager)
            .hostnameVerifier(HostnameVerifier { _, _ -> true })
            .connectTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            .readTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            .writeTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            .build()

        val latch = CountDownLatch(1)
        val errorRef = AtomicReference<Throwable?>(null)
        val sent = AtomicBoolean(false)

        val request = Request.Builder()
            .url("wss://${endpoint.host}:${endpoint.port}/ws")
            .build()

        val ws = client.newWebSocket(request, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                try {
                    val hello = JSONObject().apply {
                        put("type", "hello")
                        put("protocolVersion", PROTOCOL_VERSION)
                        put("deviceId", identity.deviceId)
                        put("deviceName", identity.deviceName)
                        put("platform", "android")
                    }.toString()
                    webSocket.send(hello)
                    val ok = webSocket.send(clipFrameJson)
                    if (!ok) {
                        errorRef.set(IllegalStateException("Failed to enqueue frame"))
                    } else {
                        sent.set(true)
                    }
                    webSocket.close(1000, "done")
                } catch (e: Exception) {
                    errorRef.set(e)
                    webSocket.cancel()
                } finally {
                    latch.countDown()
                }
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                if (!sent.get()) {
                    val msg = if (response != null) "HTTP ${response.code}" else (t.message ?: t.javaClass.simpleName)
                    errorRef.compareAndSet(null, IllegalStateException(msg, t))
                }
                latch.countDown()
            }
        })

        try {
            val completed = latch.await(timeoutMs, TimeUnit.MILLISECONDS)
            if (!completed && !sent.get()) {
                ws.cancel()
                throw IllegalStateException("Timed out connecting to PC")
            }
            errorRef.get()?.let { throw it }
            if (!sent.get()) {
                throw IllegalStateException("Failed to deliver text to PC")
            }
        } finally {
            try {
                // Brief grace so the WebSocket close frame flushes cleanly.
                client.dispatcher.executorService.shutdown()
                client.connectionPool.evictAll()
            } catch (_: Exception) {
            }
        }
    }

    /**
     * Sends plain text over the mTLS Control Lane as a `clip_text` frame.
     * Returns `true` if queued onto the WebSocket, `false` if suppressed (paused, empty, or EchoGuard).
     * Throws [IllegalStateException] if not currently connected to the paired desktop.
     */
    fun sendClipboardText(text: String, bypassEchoGuard: Boolean = false): Boolean {
        if (paused || text.isEmpty()) {
            return false
        }

        val hash = sha256Hex(text)
        if (!bypassEchoGuard && echoGuard.shouldSuppressOutgoing(hash)) {
            return false
        }

        val socket = activeSocket
        if (!connected || socket == null) {
            throw IllegalStateException("Not connected to paired PC")
        }

        val identity = pairingClient.getOrCreateIdentity()
        val id = UUID.randomUUID().toString()
        val ts = System.currentTimeMillis()
        val frame = JSONObject().apply {
            put("type", "clip_text")
            put("id", id)
            put("originDeviceId", identity.deviceId)
            put("text", text)
            put("sha256", hash)
            put("timestampMs", ts)
        }.toString()

        if (!socket.send(frame)) {
            throw IllegalStateException("Failed to enqueue clipboard frame on Control Lane")
        }

        val peerName = activePeerName ?: pairingClient.getPinnedPeer()?.deviceName ?: "Windows PC"
        historyStore.prepend(
            TransferHistoryRecord(
                id = id,
                direction = "outgoing",
                kind = "text",
                peerName = peerName,
                previewText = text,
                sizeBytes = text.toByteArray(Charsets.UTF_8).size.toLong(),
                elapsedMs = latencyMs ?: 4L,
                timestampMs = ts,
            ),
        )
        return true
    }

    private fun triggerImmediateReconnect() {
        scheduler.execute {
            if (!shouldRun || connected) return@execute
            backoffIndex = 0
            cancelReconnectLocked()
            reconnectFuture = scheduler.schedule({
                if (shouldRun && !connected) {
                    attemptConnectLocked()
                }
            }, 300L, TimeUnit.MILLISECONDS)
        }
    }

    private fun attemptConnectLocked(tryDirectFirst: Boolean = true) {
        if (!shouldRun) return
        val peer = pairingClient.getPinnedPeer()
        if (peer == null) {
            shouldRun = false
            connected = false
            latencyMs = null
            return
        }

        activePeerName = peer.deviceName
        val currentGen = ++generation
        closeActiveSocketLocked(normal = false)

        val (sslContext, trustManager) = try {
            pairingClient.buildMtlsSslContext(peer)
        } catch (e: Exception) {
            lastError = "TLS setup failed: ${e.message ?: e.javaClass.simpleName}"
            scheduleNextBackoffLocked()
            return
        }

        val cachedIp = peer.lastKnownIp?.trim()?.takeIf { it.isNotEmpty() }
        if (tryDirectFirst && cachedIp != null) {
            val directEndpoint = DiscoveredEndpoint(
                host = cachedIp,
                port = peer.lastKnownPort ?: FlickDiscoveryClient.DEFAULT_LAN_PORT,
                deviceName = peer.deviceName,
                source = "direct-cached",
            )
            openWebSocketLocked(
                endpoint = directEndpoint,
                sslContext = sslContext,
                trustManager = trustManager,
                currentGen = currentGen,
                connectTimeoutMs = DIRECT_CONNECT_TIMEOUT_MS,
                fallbackToDiscoveryOnFailure = true,
            )
            return
        }

        val endpoint = discoveryClient.discoverPeer(peer)
        if (!shouldRun || currentGen != generation) return

        if (endpoint == null) {
            scheduleNextBackoffLocked()
            return
        }

        openWebSocketLocked(
            endpoint = endpoint,
            sslContext = sslContext,
            trustManager = trustManager,
            currentGen = currentGen,
            connectTimeoutMs = DISCOVERY_CONNECT_TIMEOUT_MS,
            fallbackToDiscoveryOnFailure = false,
        )
    }

    private fun openWebSocketLocked(
        endpoint: DiscoveredEndpoint,
        sslContext: javax.net.ssl.SSLContext,
        trustManager: javax.net.ssl.X509TrustManager,
        currentGen: Long,
        connectTimeoutMs: Long,
        fallbackToDiscoveryOnFailure: Boolean,
    ) {
        val client = OkHttpClient.Builder()
            .sslSocketFactory(sslContext.socketFactory, trustManager)
            // Identity is strictly verified via PinnedFingerprintTrustManager (SHA-256 cert pinning).
            .hostnameVerifier(HostnameVerifier { _, _ -> true })
            .connectTimeout(connectTimeoutMs, TimeUnit.MILLISECONDS)
            .readTimeout(0, TimeUnit.MILLISECONDS)
            .build()

        activeHttpClient = client
        activeHost = endpoint.host
        activePort = endpoint.port

        val request = Request.Builder()
            .url("wss://${endpoint.host}:${endpoint.port}/ws")
            .build()

        val opened = AtomicBoolean(false)

        val ws = client.newWebSocket(request, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                opened.set(true)
                scheduler.execute {
                    if (currentGen != generation || !shouldRun) {
                        webSocket.close(1000, "superseded")
                        return@execute
                    }
                    connected = true
                    lastError = null
                    backoffIndex = 0
                    activeHost = endpoint.host
                    activePort = endpoint.port
                    if (!endpoint.deviceName.isNullOrBlank()) {
                        activePeerName = endpoint.deviceName
                    }
                    pairingClient.updatePinnedPeerEndpoint(endpoint.host, endpoint.port)
                    sendHello(webSocket)
                    startPingLoopLocked(webSocket, currentGen)
                    notifyStatusChanged()
                }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                handleIncomingFrame(webSocket, text)
            }

            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                webSocket.close(code, reason)
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                onSocketTerminated(currentGen)
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                val detail = when {
                    response != null -> "HTTP ${response.code}: ${response.message}"
                    !t.message.isNullOrBlank() -> "${t.javaClass.simpleName}: ${t.message}"
                    else -> t.javaClass.simpleName
                }
                lastError = detail
                if (!opened.get() && fallbackToDiscoveryOnFailure) {
                    scheduler.execute {
                        if (currentGen != generation || !shouldRun) return@execute
                        connected = false
                        latencyMs = null
                        activeSocket = null
                        cancelPingLocked()
                        attemptConnectLocked(tryDirectFirst = false)
                    }
                } else {
                    onSocketTerminated(currentGen)
                }
            }
        })

        activeSocket = ws
    }

    private fun onSocketTerminated(socketGen: Long) {
        scheduler.execute {
            if (socketGen != generation) return@execute
            connected = false
            latencyMs = null
            activeSocket = null
            cancelPingLocked()
            notifyStatusChanged()
            if (shouldRun) {
                scheduleNextBackoffLocked()
            }
        }
    }

    private fun sendHello(webSocket: WebSocket) {
        val identity = pairingClient.getOrCreateIdentity()
        val hello = JSONObject().apply {
            put("type", "hello")
            put("protocolVersion", PROTOCOL_VERSION)
            put("deviceId", identity.deviceId)
            put("deviceName", identity.deviceName)
            put("platform", "android")
        }.toString()
        webSocket.send(hello)
    }

    private fun startPingLoopLocked(webSocket: WebSocket, socketGen: Long) {
        cancelPingLocked()
        pingFuture = scheduler.scheduleWithFixedDelay(
            {
                if (socketGen != generation || !connected || activeSocket !== webSocket) {
                    return@scheduleWithFixedDelay
                }
                val ping = JSONObject().apply {
                    put("type", "ping")
                    put("seq", pingSeq.getAndIncrement())
                    put("sentAtMs", System.currentTimeMillis())
                }.toString()
                webSocket.send(ping)
            },
            INITIAL_PING_DELAY_MS,
            PING_INTERVAL_MS,
            TimeUnit.MILLISECONDS,
        )
    }

    private fun handleIncomingFrame(webSocket: WebSocket, raw: String) {
        val obj = try {
            JSONObject(raw)
        } catch (_: Exception) {
            return
        }

        when (obj.optString("type", "")) {
            "ping" -> {
                val pong = JSONObject().apply {
                    put("type", "pong")
                    put("seq", obj.optLong("seq", 0L))
                    put("sentAtMs", obj.optLong("sentAtMs", 0L))
                    put("receivedAtMs", System.currentTimeMillis())
                }.toString()
                webSocket.send(pong)
            }

            "pong" -> {
                val sentAtMs = obj.optLong("sentAtMs", 0L)
                if (sentAtMs > 0L) {
                    val rtt = (System.currentTimeMillis() - sentAtMs).coerceAtLeast(0L)
                    latencyMs = rtt
                }
            }

            "clip_text" -> {
                if (paused) return
                val text = obj.optString("text", "")
                if (text.isEmpty()) return

                val hash = obj.optString("sha256", "").ifEmpty { sha256Hex(text) }
                // Mark before writing to Android clipboard to prevent any echo loop.
                echoGuard.markReceived(hash)
                val id = obj.optString("id", "").ifBlank { UUID.randomUUID().toString() }
                val ts = obj.optLong("timestampMs", 0L).let { if (it > 0L) it else System.currentTimeMillis() }
                val peerName = activePeerName ?: pairingClient.getPinnedPeer()?.deviceName ?: "Windows PC"
                historyStore.prepend(
                    TransferHistoryRecord(
                        id = id,
                        direction = "incoming",
                        kind = "text",
                        peerName = peerName,
                        previewText = text,
                        sizeBytes = text.toByteArray(Charsets.UTF_8).size.toLong(),
                        elapsedMs = latencyMs ?: 4L,
                        timestampMs = ts,
                    ),
                )
                mainHandler.post {
                    try {
                        clipboard.setPrimaryClip(ClipData.newPlainText("Flick", text))
                    } catch (_: Exception) {
                        // Ignore OS clipboard write errors in restricted states.
                    }
                }
            }

            "clip_image", "clip_image_inline" -> {
                if (paused) return
                handleIncomingClipImage(obj)
            }

            "file_offer" -> {
                if (paused) return
                handleIncomingFileOffer(webSocket, obj)
            }
        }
    }

    private fun handleIncomingFileOffer(webSocket: WebSocket, obj: JSONObject) {
        val id = obj.optString("id", "").trim()
        val fileName = obj.optString("fileName", "").trim()
        if (id.isEmpty() || fileName.isEmpty()) return

        val offer = FileOffer(
            id = id,
            fileName = fileName,
            mimeType = obj.optString("mimeType", "application/octet-stream").ifBlank { "application/octet-stream" },
            sizeBytes = obj.optLong("sizeBytes", 0L),
            sha256 = obj.optString("sha256", "").trim(),
            autoCopyToClipboard = obj.optBoolean("autoCopyToClipboard", false),
        )

        val peer = pairingClient.getPinnedPeer() ?: return
        val host = activeHost?.takeIf { it.isNotBlank() }
            ?: peer.lastKnownIp?.takeIf { it.isNotBlank() }
            ?: return
        val port = activePort?.takeIf { it in 1..65535 }
            ?: peer.lastKnownPort?.takeIf { it in 1..65535 }
            ?: FlickDiscoveryClient.DEFAULT_LAN_PORT

        downloadExecutor.execute {
            try {
                val result = fileDownloader.downloadFile(offer, host, port, peer)

                var copiedToClipboard = false
                if (offer.autoCopyToClipboard && result.mimeType.startsWith("image/", ignoreCase = true)) {
                    if (offer.sha256.isNotEmpty()) {
                        echoGuard.markReceived(offer.sha256)
                    }
                    copiedToClipboard = true
                    mainHandler.post {
                        try {
                            val clip = ClipData.newUri(context.contentResolver, "Flick Image", result.savedUri)
                            clipboard.setPrimaryClip(clip)
                        } catch (_: Exception) {
                            // Ignore OS clipboard write errors in restricted states.
                        }
                    }
                }

                val completeFrame = JSONObject().apply {
                    put("type", "transfer_complete")
                    put("id", result.id)
                    put("savedPath", result.savedPath)
                    put("copiedToClipboard", copiedToClipboard)
                    put("elapsedMs", result.elapsedMs)
                    put("sha256Verified", result.sha256Verified)
                }.toString()
                (activeSocket ?: webSocket).send(completeFrame)

                val kind = if (result.mimeType.startsWith("image/", ignoreCase = true)) "image" else "file"
                historyStore.prepend(
                    TransferHistoryRecord(
                        id = result.id,
                        direction = "incoming",
                        kind = kind,
                        peerName = activePeerName ?: peer.deviceName,
                        fileName = offer.fileName,
                        sizeBytes = offer.sizeBytes,
                        elapsedMs = result.elapsedMs,
                        timestampMs = System.currentTimeMillis(),
                    ),
                )
            } catch (e: Exception) {
                val failedFrame = JSONObject().apply {
                    put("type", "transfer_failed")
                    put("id", offer.id)
                    put("reason", e.message ?: e.javaClass.simpleName)
                }.toString()
                try {
                    (activeSocket ?: webSocket).send(failedFrame)
                } catch (_: Exception) {
                }
            }
        }
    }

    private fun handleIncomingClipImage(obj: JSONObject) {
        val rawB64 = obj.optString("dataBase64", "").ifEmpty { obj.optString("base64", "") }
        if (rawB64.isEmpty()) return

        val bytes = try {
            Base64.decode(rawB64, Base64.DEFAULT)
        } catch (_: Exception) {
            return
        }
        if (bytes.isEmpty() || bytes.size > MAX_INLINE_IMAGE_BYTES) return

        val actualHash = sha256Hex(bytes)
        val expectedHash = obj.optString("sha256", "").trim()
        if (expectedHash.isNotEmpty() && !expectedHash.equals(actualHash, ignoreCase = true)) {
            return
        }

        // Mark before saving/copying to prevent any echo loop.
        echoGuard.markReceived(actualHash)

        val mimeType = obj.optString("mimeType", "image/png").ifBlank { "image/png" }
        val ext = when (mimeType.lowercase()) {
            "image/jpeg", "image/jpg" -> ".jpg"
            "image/webp" -> ".webp"
            else -> ".png"
        }
        val rawFileName = obj.optString("fileName", "").trim()
        val sanitizedName = if (rawFileName.isBlank()) {
            "flick-screenshot-${System.currentTimeMillis()}$ext"
        } else {
            FlickFileDownloader.sanitizeFileName(rawFileName)
        }
        val fileName = if (sanitizedName.contains('.')) sanitizedName else "$sanitizedName$ext"

        val startNs = System.nanoTime()
        val savedUri = saveReceivedImageToGallery(bytes, fileName, mimeType) ?: return
        val elapsedMs = ((System.nanoTime() - startNs) / 1_000_000L).coerceAtLeast(1L)
        val id = obj.optString("id", "").ifBlank { UUID.randomUUID().toString() }
        val ts = obj.optLong("timestampMs", 0L).let { if (it > 0L) it else System.currentTimeMillis() }
        val peerName = activePeerName ?: pairingClient.getPinnedPeer()?.deviceName ?: "Windows PC"
        historyStore.prepend(
            TransferHistoryRecord(
                id = id,
                direction = "incoming",
                kind = "image",
                peerName = peerName,
                fileName = fileName,
                sizeBytes = bytes.size.toLong(),
                elapsedMs = elapsedMs,
                timestampMs = ts,
            ),
        )
        mainHandler.post {
            try {
                val clip = ClipData.newUri(context.contentResolver, "Flick Screenshot", savedUri)
                clipboard.setPrimaryClip(clip)
            } catch (_: Exception) {
                // Ignore OS clipboard write errors in restricted states.
            }
            try {
                Toast.makeText(context, "Flick: Screenshot saved & copied", Toast.LENGTH_SHORT).show()
            } catch (_: Exception) {
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun saveReceivedImageToGallery(bytes: ByteArray, fileName: String, mimeType: String): Uri? {
        return try {
            val resolver = context.contentResolver
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                val values = ContentValues().apply {
                    put(MediaStore.Images.Media.DISPLAY_NAME, fileName)
                    put(MediaStore.Images.Media.MIME_TYPE, mimeType)
                    put(MediaStore.Images.Media.RELATIVE_PATH, "${Environment.DIRECTORY_PICTURES}/Flick")
                    put(MediaStore.Images.Media.IS_PENDING, 1)
                }
                val uri = resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values) ?: return null
                try {
                    resolver.openOutputStream(uri)?.use { out ->
                        out.write(bytes)
                        out.flush()
                    } ?: throw IllegalStateException("Failed to open MediaStore OutputStream")
                    val ready = ContentValues().apply {
                        put(MediaStore.Images.Media.IS_PENDING, 0)
                    }
                    resolver.update(uri, ready, null, null)
                    uri
                } catch (e: Exception) {
                    resolver.delete(uri, null, null)
                    null
                }
            } else {
                val picturesDir = Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_PICTURES)
                val flickDir = File(picturesDir, "Flick").apply { mkdirs() }
                val targetFile = File(flickDir, fileName)
                val canonicalDir = flickDir.canonicalPath
                if (!targetFile.canonicalPath.startsWith(canonicalDir + File.separator)) {
                    return null
                }
                FileOutputStream(targetFile).use { out ->
                    out.write(bytes)
                    out.flush()
                }
                val values = ContentValues().apply {
                    put(MediaStore.Images.Media.DATA, targetFile.absolutePath)
                    put(MediaStore.Images.Media.DISPLAY_NAME, fileName)
                    put(MediaStore.Images.Media.MIME_TYPE, mimeType)
                }
                resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values)
                    ?: Uri.fromFile(targetFile)
            }
        } catch (_: Exception) {
            null
        }
    }

    private fun scheduleNextBackoffLocked() {
        val delayMs = BACKOFF_DELAYS_MS[backoffIndex.coerceAtMost(BACKOFF_DELAYS_MS.lastIndex)]
        if (backoffIndex < BACKOFF_DELAYS_MS.lastIndex) {
            backoffIndex++
        }
        scheduleReconnectLocked(delayMs)
    }

    private fun scheduleReconnectLocked(delayMs: Long) {
        cancelReconnectLocked()
        reconnectFuture = scheduler.schedule({
            if (shouldRun) {
                attemptConnectLocked()
            }
        }, delayMs, TimeUnit.MILLISECONDS)
    }

    private fun cancelReconnectLocked() {
        reconnectFuture?.cancel(false)
        reconnectFuture = null
    }

    private fun cancelPingLocked() {
        pingFuture?.cancel(false)
        pingFuture = null
    }

    private fun closeActiveSocketLocked(normal: Boolean) {
        val ws = activeSocket
        activeSocket = null
        if (ws != null) {
            try {
                if (normal) {
                    ws.close(1000, "client disconnect")
                } else {
                    ws.cancel()
                }
            } catch (_: Exception) {
            }
        }
        val client = activeHttpClient
        activeHttpClient = null
        if (client != null) {
            try {
                client.dispatcher.executorService.shutdown()
                client.connectionPool.evictAll()
            } catch (_: Exception) {
            }
        }
    }

    private fun registerWifiCallback() {
        val cm = connectivityManager ?: return
        if (!networkCallbackRegistered.compareAndSet(false, true)) return
        try {
            val request = NetworkRequest.Builder()
                .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
                .build()
            cm.registerNetworkCallback(request, wifiCallback)
        } catch (_: Exception) {
            networkCallbackRegistered.set(false)
        }
    }

    private fun unregisterWifiCallback() {
        val cm = connectivityManager ?: return
        if (!networkCallbackRegistered.compareAndSet(true, false)) return
        try {
            cm.unregisterNetworkCallback(wifiCallback)
        } catch (_: Exception) {
        }
    }

    private class EchoGuard(private val ttlMs: Long) {
        private val seen = HashMap<String, Long>()

        @Synchronized
        fun markReceived(sha256: String, nowMs: Long = System.currentTimeMillis()) {
            prune(nowMs)
            seen[sha256] = nowMs + ttlMs
        }

        @Synchronized
        fun shouldSuppressOutgoing(sha256: String, nowMs: Long = System.currentTimeMillis()): Boolean {
            prune(nowMs)
            val expiresAt = seen[sha256] ?: return false
            return nowMs <= expiresAt
        }

        private fun prune(nowMs: Long) {
            val iter = seen.entries.iterator()
            while (iter.hasNext()) {
                if (nowMs > iter.next().value) {
                    iter.remove()
                }
            }
        }
    }
}
