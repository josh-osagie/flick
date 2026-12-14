package dev.joshosagie.flick.native

import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.Build
import javax.net.ssl.SSLContext

data class DetectedPreviousPeer(
    val deviceId: String,
    val deviceName: String,
    val ip: String,
    val port: Int,
    val certFingerprint: String,
)

/**
 * Android native bridge for:
 * 1. NsdManager mDNS discovery of `_flick._tcp.` Windows peers on LAN.
 * 2. Background clipboard write (PC -> Android) & sensitive-flag filtering.
 * 3. QR pairing, Android Keystore identity persistence, and pinned-key mTLS SSLContext.
 * 4. Personal auto-sync hook (AccessibilityService / ADB READ_LOGS) + Share Sheet intent.
 */
class FlickLanBridge(private val context: Context) {
    private val nsdManager = context.getSystemService(Context.NSD_SERVICE) as NsdManager
    private val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
    private val pairingClient = FlickPairingClient(context)
    private val discoveryClient = FlickDiscoveryClient(context)
    private val historyStore = FlickHistoryStore(context)
    private val controlClient = FlickControlClient(context, pairingClient, discoveryClient, historyStore)
    private val fileUploader = FlickFileUploader(context, pairingClient, discoveryClient, controlClient, historyStore)

    fun getLocalIdentity(): LocalDeviceIdentity = pairingClient.getOrCreateIdentity()

    fun getPinnedDesktopPeer(): PinnedPeer? = pairingClient.getPinnedPeer()

    fun parseQrPairingPayload(rawJson: String): QrPairingPayload =
        pairingClient.parseQrPairingPayload(rawJson)

    fun pairWithQrJson(rawJson: String, deviceNameOverride: String? = null): PinnedPeer {
        val payload = pairingClient.parseQrPairingPayload(rawJson)
        return pairingClient.pairWithDesktop(payload, deviceNameOverride)
    }

    fun createMtlsSslContextForPinnedPeer(): SSLContext {
        val peer = pairingClient.getPinnedPeer()
            ?: throw PairingException("No paired desktop peer found")
        return pairingClient.createPinnedMtlsSslContext(peer)
    }

    fun unpairDesktopPeer() {
        controlClient.disconnectPeer()
        pairingClient.clearPinnedPeer()
    }

    /**
     * Scans the local Wi-Fi for active Flick desktop beacons and intersects them with previously
     * paired peers. Never connects or auto-pairs — purely passive detection for the unpaired UI.
     */
    fun detectPreviouslyPairedPeers(timeoutMs: Long = 1500L): List<DetectedPreviousPeer> {
        val previousPeers = pairingClient.getPreviousPeers()
        if (previousPeers.isEmpty()) {
            return emptyList()
        }

        val beacons = discoveryClient.scanNearbyDevices(
            timeoutMs = timeoutMs,
            knownPeers = previousPeers,
        )
        if (beacons.isEmpty()) {
            return emptyList()
        }

        val matched = linkedMapOf<String, DetectedPreviousPeer>()
        for (beacon in beacons) {
            val beaconFp = FlickPairingClient.normalizeFingerprint(beacon.certFingerprint)
            val previous = previousPeers.firstOrNull { peer ->
                val matchesId = beacon.deviceId.isNotEmpty() && peer.deviceId == beacon.deviceId
                val matchesFp = beaconFp.isNotEmpty() &&
                    FlickPairingClient.normalizeFingerprint(peer.certFingerprint) == beaconFp
                matchesId || matchesFp
            } ?: continue

            val effectiveId = beacon.deviceId.ifEmpty { previous.deviceId }
            if (effectiveId.isEmpty() || matched.containsKey(effectiveId)) continue

            matched[effectiveId] = DetectedPreviousPeer(
                deviceId = effectiveId,
                deviceName = beacon.deviceName.ifEmpty { previous.deviceName },
                ip = beacon.ip,
                port = beacon.port,
                certFingerprint = beacon.certFingerprint.ifEmpty { previous.certFingerprint },
            )
        }

        return matched.values.toList()
    }

    fun forgetPreviousPeer(deviceId: String) {
        pairingClient.forgetPreviousPeer(deviceId)
    }

    fun connectToPairedPeer() {
        controlClient.connectToPairedPeer()
    }

    fun disconnectPeer() {
        controlClient.disconnectPeer()
    }

    fun setPaused(paused: Boolean) {
        controlClient.setPaused(paused)
    }

    fun isPaused(): Boolean = controlClient.isPaused()

    fun isEchoSuppressed(text: String): Boolean = controlClient.isEchoSuppressed(text)

    fun addStatusListener(listener: () -> Unit) {
        controlClient.addStatusListener(listener)
    }

    fun removeStatusListener(listener: () -> Unit) {
        controlClient.removeStatusListener(listener)
    }

    fun getSessionStatus(): SessionStatus = controlClient.getSessionStatus()

    fun sendClipboardText(text: String): Boolean {
        if (isSensitiveClip(clipboard.primaryClipDescription)) {
            return false
        }
        return controlClient.sendClipboardText(text)
    }

    fun sendTextImmediate(text: String): String = controlClient.sendClipboardTextImmediate(text)

    /**
     * Guarded immediate clipboard send for background Auto-Sync, Quick Settings Tile,
     * and Notification action. Respects pause state and EchoGuard so received text from
     * Windows never bounces back. Returns the paired PC name if sent, or `null` if suppressed.
     */
    fun sendClipboardImmediateGuarded(text: String): String? {
        if (text.isEmpty() || controlClient.isPaused() || controlClient.isEchoSuppressed(text)) {
            return null
        }
        return controlClient.sendClipboardTextImmediate(text)
    }

    fun sendImageImmediate(bytes: ByteArray, mimeType: String, fileName: String): String =
        controlClient.sendClipboardImageImmediate(bytes, mimeType, fileName)

    fun getFileUploader(): FlickFileUploader = fileUploader

    fun getTransferHistory(): List<TransferHistoryRecord> = historyStore.list()

    fun clearTransferHistory() {
        historyStore.clear()
    }

    fun rebeamHistoryText(text: String): Boolean =
        controlClient.sendClipboardText(text, bypassEchoGuard = true)

    fun isSensitiveClip(description: ClipDescription?): Boolean {
        if (description == null) return false
        val key = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            ClipDescription.EXTRA_IS_SENSITIVE
        } else {
            "android.content.extra.IS_SENSITIVE"
        }
        return description.extras?.getBoolean(key, false) == true
    }

    fun writeIncomingText(text: String) {
        val clip = android.content.ClipData.newPlainText("Flick", text)
        clipboard.setPrimaryClip(clip)
    }

    fun discoverDesktopPeers(onFound: (host: String, port: Int, name: String) -> Unit): NsdManager.DiscoveryListener {
        val listener = object : NsdManager.DiscoveryListener {
            override fun onDiscoveryStarted(regType: String) {}
            override fun onServiceFound(service: NsdServiceInfo) {
                nsdManager.resolveService(service, object : NsdManager.ResolveListener {
                    override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {}
                    override fun onServiceResolved(serviceInfo: NsdServiceInfo) {
                        val host = serviceInfo.host?.hostAddress ?: return
                        onFound(host, serviceInfo.port, serviceInfo.serviceName)
                    }
                })
            }
            override fun onServiceLost(service: NsdServiceInfo) {}
            override fun onDiscoveryStopped(serviceType: String) {}
            override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {}
            override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) {}
        }
        nsdManager.discoverServices("_flick._tcp.", NsdManager.PROTOCOL_DNS_SD, listener)
        return listener
    }
}
