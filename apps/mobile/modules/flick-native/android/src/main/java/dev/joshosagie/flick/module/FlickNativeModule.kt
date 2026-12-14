package dev.joshosagie.flick.module

import android.content.Context
import android.content.Intent
import android.provider.Settings
import dev.joshosagie.flick.native.FlickBridgeHolder
import dev.joshosagie.flick.native.FlickClipboardAccessibilityService
import dev.joshosagie.flick.native.FlickLanBridge
import dev.joshosagie.flick.native.FlickSyncService
import dev.joshosagie.flick.native.PairingException
import expo.modules.kotlin.exception.CodedException
import expo.modules.kotlin.functions.Queues
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition

class FlickNativeModule : Module() {
    @Volatile
    private var bridgeInstance: FlickLanBridge? = null

    private fun requireAppContext(): Context {
        val context = appContext.reactContext
            ?: throw CodedException("ERR_CONTEXT_UNAVAILABLE", "Android application context is not ready", null)
        return context.applicationContext
    }

    private fun requireBridge(): FlickLanBridge {
        bridgeInstance?.let { return it }
        return FlickBridgeHolder.get(requireAppContext()).also { bridgeInstance = it }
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
            FlickSyncService.stop(requireAppContext())
            requireBridge().disconnectPeer()
        }

        AsyncFunction("startBackgroundService") {
            val ctx = requireAppContext()
            if (requireBridge().getPinnedDesktopPeer() != null) {
                FlickSyncService.start(ctx)
            }
        }

        AsyncFunction("stopBackgroundService") {
            FlickSyncService.stop(requireAppContext())
        }

        AsyncFunction("unpairPeer") {
            FlickSyncService.stop(requireAppContext())
            requireBridge().unpairDesktopPeer()
        }

        AsyncFunction("detectPreviouslyPairedPeers") {
            requireBridge().detectPreviouslyPairedPeers().map { peer ->
                mapOf(
                    "deviceId" to peer.deviceId,
                    "deviceName" to peer.deviceName,
                    "ip" to peer.ip,
                    "port" to peer.port,
                    "certFingerprint" to peer.certFingerprint,
                )
            }
        }

        AsyncFunction("forgetPreviousPeer") { deviceId: String ->
            requireBridge().forgetPreviousPeer(deviceId)
        }

        AsyncFunction("isAutoSyncEnabled") {
            FlickClipboardAccessibilityService.isServiceEnabled(requireAppContext())
        }

        AsyncFunction("openAccessibilitySettings") {
            val ctx = requireAppContext()
            val intent = Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            ctx.startActivity(intent)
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

        AsyncFunction("getTransferHistory") {
            requireBridge().getTransferHistory().map { item ->
                buildMap<String, Any> {
                    put("id", item.id)
                    put("direction", item.direction)
                    put("kind", item.kind)
                    put("peerName", item.peerName)
                    item.previewText?.let { put("previewText", it) }
                    item.fileName?.let { put("fileName", it) }
                    put("sizeBytes", item.sizeBytes.toDouble())
                    put("elapsedMs", item.elapsedMs.toDouble())
                    put("timestampMs", item.timestampMs.toDouble())
                }
            }
        }

        AsyncFunction("clearTransferHistory") {
            requireBridge().clearTransferHistory()
        }

        AsyncFunction("rebeamHistoryText") { text: String ->
            try {
                requireBridge().rebeamHistoryText(text)
            } catch (e: IllegalStateException) {
                throw CodedException("ERR_NOT_CONNECTED", e.message ?: "Not connected to paired PC", e)
            } catch (e: Exception) {
                throw CodedException("ERR_REBEAM_TEXT", e.message ?: "Failed to re-beam text", e)
            }
        }

        OnDestroy {
            if (!FlickSyncService.isRunning) {
                bridgeInstance?.disconnectPeer()
            }
        }
    }
}
