package dev.joshosagie.flick.native

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import org.json.JSONObject
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.net.NetworkInterface
import java.net.SocketTimeoutException
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

data class DiscoveredEndpoint(
    val host: String,
    val port: Int,
    val deviceName: String?,
    val source: String,
)

data class DiscoveredBeacon(
    val deviceId: String,
    val deviceName: String,
    val ip: String,
    val port: Int,
    val certFingerprint: String,
)

/**
 * Discovers a paired Flick Windows desktop peer on the local Wi-Fi network using:
 * 1. Android NsdManager mDNS (`_flick._tcp.`) matching TXT `device_id` / `pub_fp`.
 * 2. UDP discovery probe (`FLICK_DISCOVER_V1` on UDP 41731) both directly to `lastKnownIp`
 *    and via subnet/global broadcast.
 * 3. Direct cached `lastKnownIp` fallback if mDNS and UDP are both blocked by the router.
 */
class FlickDiscoveryClient(private val context: Context) {
    companion object {
        const val MDNS_SERVICE_TYPE = "_flick._tcp."
        const val UDP_PROBE_MAGIC = "FLICK_DISCOVER_V1"
        const val DEFAULT_LAN_PORT = 41731
        private const val DEFAULT_TIMEOUT_MS = 2_500L
    }

    private val nsdManager = context.getSystemService(Context.NSD_SERVICE) as NsdManager
    private val wifiManager = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager

    /**
     * Runs mDNS and UDP probes in parallel and returns the first endpoint matching [peer],
     * falling back to [peer.lastKnownIp] if neither replies within [timeoutMs].
     */
    fun discoverPeer(peer: PinnedPeer, timeoutMs: Long = DEFAULT_TIMEOUT_MS): DiscoveredEndpoint? {
        val found = AtomicReference<DiscoveredEndpoint?>(null)
        val latch = CountDownLatch(1)
        val stopped = AtomicBoolean(false)

        fun accept(endpoint: DiscoveredEndpoint) {
            if (found.compareAndSet(null, endpoint)) {
                stopped.set(true)
                latch.countDown()
            }
        }

        val mdnsListener = startMdnsDiscovery(peer, stopped, ::accept)
        val multicastLock = acquireMulticastLock()

        val udpThread = Thread({
            val udpHit = probeUdp(peer, timeoutMs, stopped)
            if (udpHit != null) {
                accept(udpHit)
            }
        }, "flick-udp-probe").apply {
            isDaemon = true
            start()
        }

        try {
            latch.await(timeoutMs, TimeUnit.MILLISECONDS)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
        } finally {
            stopped.set(true)
            stopMdnsDiscovery(mdnsListener)
            releaseMulticastLock(multicastLock)
            udpThread.interrupt()
        }

        found.get()?.let { return it }

        // Router may drop both mDNS multicast and UDP broadcast; try cached lastKnownIp directly.
        val cachedIp = peer.lastKnownIp?.trim()?.takeIf { it.isNotEmpty() }
        if (cachedIp != null) {
            return DiscoveredEndpoint(
                host = cachedIp,
                port = peer.lastKnownPort ?: DEFAULT_LAN_PORT,
                deviceName = peer.deviceName,
                source = "cached-ip",
            )
        }

        return null
    }

    /**
     * Broadcasts a UDP `FLICK_DISCOVER_V1` probe on port 41731 (plus optional unicast hints for
     * previously known peers) and collects all responding LAN beacons within [timeoutMs],
     * deduplicated by `deviceId`.
     */
    fun scanNearbyDevices(
        timeoutMs: Long = 1500L,
        knownPeers: List<PinnedPeer> = emptyList(),
    ): List<DiscoveredBeacon> {
        val probeBytes = UDP_PROBE_MAGIC.toByteArray(Charsets.UTF_8)
        val deadline = System.currentTimeMillis() + timeoutMs.coerceAtLeast(200L)
        val discovered = linkedMapOf<String, DiscoveredBeacon>()

        var socket: DatagramSocket? = null
        try {
            socket = DatagramSocket().apply {
                broadcast = true
                soTimeout = 250
            }

            // Direct unicast probes to previously known IPs (fast path on routers that drop broadcast).
            for (peer in knownPeers) {
                val cachedIp = peer.lastKnownIp?.trim()?.takeIf { it.isNotEmpty() } ?: continue
                try {
                    val addr = InetAddress.getByName(cachedIp)
                    val targetPort = peer.lastKnownPort ?: DEFAULT_LAN_PORT
                    socket.send(DatagramPacket(probeBytes, probeBytes.size, addr, targetPort))
                    if (targetPort != DEFAULT_LAN_PORT) {
                        socket.send(DatagramPacket(probeBytes, probeBytes.size, addr, DEFAULT_LAN_PORT))
                    }
                } catch (_: Exception) {
                    // Continue with broadcast probes.
                }
            }

            // Broadcast probe to all active IPv4 subnet broadcast addresses + 255.255.255.255.
            for (broadcastAddr in collectBroadcastAddresses()) {
                try {
                    socket.send(DatagramPacket(probeBytes, probeBytes.size, broadcastAddr, DEFAULT_LAN_PORT))
                } catch (_: Exception) {
                    // Ignore interface-specific send errors.
                }
            }

            val recvBuf = ByteArray(2048)
            while (System.currentTimeMillis() < deadline) {
                val packet = DatagramPacket(recvBuf, recvBuf.size)
                try {
                    socket.receive(packet)
                } catch (_: SocketTimeoutException) {
                    continue
                } catch (_: Exception) {
                    break
                }

                val raw = String(packet.data, packet.offset, packet.length, Charsets.UTF_8).trim()
                val parsed = parseBeaconResponse(raw, packet.address?.hostAddress) ?: continue
                val dedupKey = parsed.deviceId.ifEmpty {
                    FlickPairingClient.normalizeFingerprint(parsed.certFingerprint)
                }
                if (dedupKey.isEmpty() || discovered.containsKey(dedupKey)) continue

                discovered[dedupKey] = DiscoveredBeacon(
                    deviceId = parsed.deviceId,
                    deviceName = parsed.deviceName,
                    ip = parsed.ip,
                    port = parsed.port,
                    certFingerprint = parsed.certFingerprint,
                )
            }
        } catch (_: Exception) {
            // Return any beacons collected before error.
        } finally {
            try {
                socket?.close()
            } catch (_: Exception) {
            }
        }

        return discovered.values.toList()
    }

    @Suppress("DEPRECATION")
    private fun startMdnsDiscovery(
        peer: PinnedPeer,
        stopped: AtomicBoolean,
        onMatch: (DiscoveredEndpoint) -> Unit,
    ): NsdManager.DiscoveryListener? {
        val expectedFp = FlickPairingClient.normalizeFingerprint(peer.certFingerprint)
        val listener = object : NsdManager.DiscoveryListener {
            override fun onDiscoveryStarted(regType: String) {}

            override fun onServiceFound(service: NsdServiceInfo) {
                if (stopped.get()) return
                if (!service.serviceType.startsWith("_flick._tcp")) return

                try {
                    nsdManager.resolveService(service, object : NsdManager.ResolveListener {
                        override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {}

                        override fun onServiceResolved(serviceInfo: NsdServiceInfo) {
                            if (stopped.get()) return
                            val host = serviceInfo.host?.hostAddress?.takeIf { it.isNotEmpty() } ?: return
                            val port = serviceInfo.port.takeIf { it in 1..65535 } ?: return

                            val attrs = serviceInfo.attributes
                            val txtDeviceId = attrs["device_id"]?.toString(Charsets.UTF_8)?.trim()
                            val txtPubFp = attrs["pub_fp"]?.toString(Charsets.UTF_8)?.trim()
                            val txtDeviceName = attrs["device_name"]?.toString(Charsets.UTF_8)?.trim()

                            val hasTxtIdentity = !txtDeviceId.isNullOrEmpty() || !txtPubFp.isNullOrEmpty()
                            val matchesId = !txtDeviceId.isNullOrEmpty() && txtDeviceId == peer.deviceId
                            val matchesFp = !txtPubFp.isNullOrEmpty() &&
                                FlickPairingClient.normalizeFingerprint(txtPubFp) == expectedFp

                            // If TXT metadata is present, require an identity match.
                            // If absent on an older stack, still allow candidate (mTLS verifies pinned cert).
                            if (!hasTxtIdentity || matchesId || matchesFp) {
                                onMatch(
                                    DiscoveredEndpoint(
                                        host = host,
                                        port = port,
                                        deviceName = txtDeviceName?.ifEmpty { null } ?: serviceInfo.serviceName,
                                        source = "mdns",
                                    ),
                                )
                            }
                        }
                    })
                } catch (_: Exception) {
                    // Ignore transient NsdManager resolve races.
                }
            }

            override fun onServiceLost(service: NsdServiceInfo) {}
            override fun onDiscoveryStopped(serviceType: String) {}
            override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {}
            override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) {}
        }

        return try {
            nsdManager.discoverServices(MDNS_SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, listener)
            listener
        } catch (_: Exception) {
            null
        }
    }

    private fun stopMdnsDiscovery(listener: NsdManager.DiscoveryListener?) {
        if (listener == null) return
        try {
            nsdManager.stopServiceDiscovery(listener)
        } catch (_: Exception) {
            // Already stopped or never started.
        }
    }

    private fun probeUdp(
        peer: PinnedPeer,
        timeoutMs: Long,
        stopped: AtomicBoolean,
    ): DiscoveredEndpoint? {
        val expectedFp = FlickPairingClient.normalizeFingerprint(peer.certFingerprint)
        val probeBytes = UDP_PROBE_MAGIC.toByteArray(Charsets.UTF_8)
        val deadline = System.currentTimeMillis() + timeoutMs

        var socket: DatagramSocket? = null
        try {
            socket = DatagramSocket().apply {
                broadcast = true
                soTimeout = 400
            }

            // 1. Direct unicast probe to peer's cached lastKnownIp (fast path on routers that drop broadcast).
            val cachedIp = peer.lastKnownIp?.trim()?.takeIf { it.isNotEmpty() }
            if (cachedIp != null) {
                try {
                    val addr = InetAddress.getByName(cachedIp)
                    val targetPort = peer.lastKnownPort ?: DEFAULT_LAN_PORT
                    socket.send(DatagramPacket(probeBytes, probeBytes.size, addr, targetPort))
                    if (targetPort != DEFAULT_LAN_PORT) {
                        socket.send(DatagramPacket(probeBytes, probeBytes.size, addr, DEFAULT_LAN_PORT))
                    }
                } catch (_: Exception) {
                    // Continue with broadcast probes.
                }
            }

            // 2. Broadcast probe to all active IPv4 subnet broadcast addresses + 255.255.255.255.
            for (broadcastAddr in collectBroadcastAddresses()) {
                try {
                    socket.send(DatagramPacket(probeBytes, probeBytes.size, broadcastAddr, DEFAULT_LAN_PORT))
                } catch (_: Exception) {
                    // Ignore interface-specific send errors.
                }
            }

            val recvBuf = ByteArray(2048)
            while (!stopped.get() && System.currentTimeMillis() < deadline) {
                val packet = DatagramPacket(recvBuf, recvBuf.size)
                try {
                    socket.receive(packet)
                } catch (_: SocketTimeoutException) {
                    continue
                } catch (_: Exception) {
                    break
                }

                val raw = String(packet.data, packet.offset, packet.length, Charsets.UTF_8).trim()
                val parsed = parseBeaconResponse(raw, packet.address?.hostAddress) ?: continue
                val matchesId = parsed.deviceId == peer.deviceId
                val matchesFp = FlickPairingClient.normalizeFingerprint(parsed.certFingerprint) == expectedFp

                if (matchesId || matchesFp) {
                    return DiscoveredEndpoint(
                        host = parsed.ip,
                        port = parsed.port,
                        deviceName = parsed.deviceName.ifEmpty { null },
                        source = "udp",
                    )
                }
            }
        } catch (_: Exception) {
            return null
        } finally {
            try {
                socket?.close()
            } catch (_: Exception) {
            }
        }
        return null
    }

    private data class BeaconResponse(
        val deviceId: String,
        val deviceName: String,
        val ip: String,
        val port: Int,
        val certFingerprint: String,
    )

    private fun parseBeaconResponse(rawJson: String, senderIp: String?): BeaconResponse? {
        return try {
            val obj = JSONObject(rawJson)
            val deviceId = obj.optString("deviceId", "").trim()
            val deviceName = obj.optString("deviceName", "").trim()
            val ip = obj.optString("ip", "").trim().ifEmpty { senderIp.orEmpty() }
            val port = obj.optInt("port", DEFAULT_LAN_PORT).takeIf { it in 1..65535 } ?: DEFAULT_LAN_PORT
            val certFingerprint = obj.optString("certFingerprint", "").trim()
            if (ip.isEmpty() || (deviceId.isEmpty() && certFingerprint.isEmpty())) {
                null
            } else {
                BeaconResponse(deviceId, deviceName, ip, port, certFingerprint)
            }
        } catch (_: Exception) {
            null
        }
    }

    private fun collectBroadcastAddresses(): List<InetAddress> {
        val results = linkedSetOf<InetAddress>()
        try {
            val interfaces = NetworkInterface.getNetworkInterfaces()
            while (interfaces != null && interfaces.hasMoreElements()) {
                val nif = interfaces.nextElement()
                if (!nif.isUp || nif.isLoopback) continue
                for (ifaceAddr in nif.interfaceAddresses) {
                    val bcast = ifaceAddr.broadcast ?: continue
                    results.add(bcast)
                }
            }
        } catch (_: Exception) {
            // Fall through to global broadcast.
        }
        try {
            results.add(InetAddress.getByName("255.255.255.255"))
        } catch (_: Exception) {
        }
        return results.toList()
    }

    private fun acquireMulticastLock(): WifiManager.MulticastLock? {
        return try {
            wifiManager?.createMulticastLock("flick-mdns-lock")?.apply {
                setReferenceCounted(false)
                acquire()
            }
        } catch (_: Exception) {
            null
        }
    }

    private fun releaseMulticastLock(lock: WifiManager.MulticastLock?) {
        try {
            if (lock != null && lock.isHeld) {
                lock.release()
            }
        } catch (_: Exception) {
        }
    }
}
