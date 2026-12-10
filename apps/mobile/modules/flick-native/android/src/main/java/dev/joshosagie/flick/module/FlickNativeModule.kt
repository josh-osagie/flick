package dev.joshosagie.flick.module

import dev.joshosagie.flick.native.FlickLanBridge
import dev.joshosagie.flick.native.PairingException
import expo.modules.kotlin.exception.CodedException
import expo.modules.kotlin.functions.Queues
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition

class FlickNativeModule : Module() {
    @Volatile
    private var bridgeInstance: FlickLanBridge? = null

    private fun requireBridge(): FlickLanBridge {
        bridgeInstance?.let { return it }
        val context = appContext.reactContext
            ?: throw CodedException("ERR_CONTEXT_UNAVAILABLE", "Android application context is not ready", null)
        return synchronized(this) {
            bridgeInstance ?: FlickLanBridge(context.applicationContext).also { bridgeInstance = it }
        }
    }

    override fun definition() = ModuleDefinition {
        Name("FlickNative")

        AsyncFunction("pairWithQrJson") { qrJson: String, deviceName: String ->
            try {
                val peer = requireBridge().pairWithQrJson(qrJson, deviceName)
                mapOf(
                    "deviceId" to peer.deviceId,
                    "deviceName" to peer.deviceName,
                    "host" to (peer.lastKnownIp ?: ""),
                    "port" to (peer.lastKnownPort ?: 0),
                    "certFingerprint" to peer.certFingerprint,
                )
            } catch (e: PairingException) {
                throw CodedException("ERR_PAIRING_FAILED", e.message ?: "Pairing failed", e)
            } catch (e: Exception) {
                throw CodedException("ERR_PAIRING_UNEXPECTED", e.message ?: "Unexpected pairing error", e)
            }
        }

        AsyncFunction("getPairedPeer") {
            val peer = requireBridge().getPinnedDesktopPeer() ?: return@AsyncFunction null
            buildMap<String, Any> {
                put("deviceId", peer.deviceId)
                put("deviceName", peer.deviceName)
                put("platform", peer.platform)
                put("certFingerprint", peer.certFingerprint)
                peer.lastKnownIp?.let { put("lastKnownIp", it) }
                peer.lastKnownPort?.let { put("lastKnownPort", it) }
                put("pairedAtMs", peer.pairedAtMs.toDouble())
            }
        }

        AsyncFunction("writeClipboardText") { text: String ->
            requireBridge().writeIncomingText(text)
        }.runOnQueue(Queues.MAIN)

        AsyncFunction("connectToPairedPeer") {
            requireBridge().connectToPairedPeer()
        }

        AsyncFunction("disconnectPeer") {
            requireBridge().disconnectPeer()
        }

        AsyncFunction("sendClipboardText") { text: String ->
            try {
                requireBridge().sendClipboardText(text)
            } catch (e: IllegalStateException) {
                throw CodedException("ERR_NOT_CONNECTED", e.message ?: "Not connected to paired PC", e)
            } catch (e: Exception) {
                throw CodedException("ERR_SEND_CLIPBOARD", e.message ?: "Failed to send clipboard text", e)
            }
        }

        AsyncFunction("setPaused") { paused: Boolean ->
            requireBridge().setPaused(paused)
        }

        AsyncFunction("getSessionStatus") {
            val status = requireBridge().getSessionStatus()
            buildMap<String, Any> {
                put("status", status.status)
                status.latencyMs?.let { put("latencyMs", it.toDouble()) }
                status.host?.let { put("host", it) }
                status.peerName?.let { put("peerName", it) }
                status.lastError?.let { put("lastError", it) }
            }
        }

        OnDestroy {
            bridgeInstance?.disconnectPeer()
        }
    }
}
