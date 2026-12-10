package dev.joshosagie.flick.native

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Handler
import android.os.Looper
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject
import java.security.MessageDigest
import java.util.UUID
import java.util.concurrent.Executors
import java.util.concurrent.ScheduledFuture
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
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
) {
    companion object {
        private const val PROTOCOL_VERSION = 1
        private const val ECHO_TTL_MS = 3_000L
        private const val INITIAL_PING_DELAY_MS = 250L
        private const val PING_INTERVAL_MS = 15_000L
        private const val DIRECT_CONNECT_TIMEOUT_MS = 2_500L
        private const val DISCOVERY_CONNECT_TIMEOUT_MS = 5_000L
        private val BACKOFF_DELAYS_MS = longArrayOf(1_000L, 2_000L, 4_000L, 8_000L, 15_000L)

        fun sha256Hex(text: String): String {
            val digest = MessageDigest.getInstance("SHA-256").digest(text.toByteArray(Charsets.UTF_8))
            return digest.joinToString(separator = "") { b -> "%02x".format(b) }
        }
    }

    private val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
    private val mainHandler = Handler(Looper.getMainLooper())
    private val scheduler = Executors.newSingleThreadScheduledExecutor { r ->
        Thread(r, "flick-control-lane").apply { isDaemon = true }
    }

    private val echoGuard = EchoGuard(ECHO_TTL_MS)
    private val pingSeq = AtomicLong(1L)
    private val networkCallbackRegistered = AtomicBoolean(false)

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
            registerWifiCallback()
            cancelReconnectLocked()
            attemptConnectLocked(tryDirectFirst = true)
        }
    }

    fun disconnectPeer() {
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
        }
    }

    fun setPaused(isPaused: Boolean) {
        paused = isPaused
    }

    fun isPaused(): Boolean = paused

    fun getSessionStatus(): SessionStatus {
        val peer = pairingClient.getPinnedPeer()
        val status = when {
            peer == null -> "unpaired"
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

    /**
     * Sends plain text over the mTLS Control Lane as a `clip_text` frame.
     * Returns `true` if queued onto the WebSocket, `false` if suppressed (paused, empty, or EchoGuard).
     * Throws [IllegalStateException] if not currently connected to the paired desktop.
     */
    fun sendClipboardText(text: String): Boolean {
        if (paused || text.isEmpty()) {
            return false
        }

        val hash = sha256Hex(text)
        if (echoGuard.shouldSuppressOutgoing(hash)) {
            return false
        }

        val socket = activeSocket
        if (!connected || socket == null) {
            throw IllegalStateException("Not connected to paired PC")
        }

        val identity = pairingClient.getOrCreateIdentity()
        val frame = JSONObject().apply {
            put("type", "clip_text")
            put("id", UUID.randomUUID().toString())
            put("originDeviceId", identity.deviceId)
            put("text", text)
            put("sha256", hash)
            put("timestampMs", System.currentTimeMillis())
        }.toString()

        if (!socket.send(frame)) {
            throw IllegalStateException("Failed to enqueue clipboard frame on Control Lane")
        }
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
                mainHandler.post {
                    try {
                        clipboard.setPrimaryClip(ClipData.newPlainText("Flick", text))
                    } catch (_: Exception) {
                        // Ignore OS clipboard write errors in restricted states.
                    }
                }
            }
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
