package dev.joshosagie.flick.native

import android.content.Context
import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.io.OutputStreamWriter
import java.math.BigInteger
import java.net.URL
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.MessageDigest
import java.security.Principal
import java.security.PrivateKey
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.security.spec.ECGenParameterSpec
import java.util.Calendar
import java.util.UUID
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.KeyManager
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLEngine
import javax.net.ssl.TrustManager
import javax.net.ssl.X509ExtendedKeyManager
import javax.net.ssl.X509TrustManager
import javax.security.auth.x500.X500Principal
import java.net.Socket

data class QrPairingPayload(
    val v: Int,
    val ip: String,
    val port: Int,
    val deviceId: String,
    val deviceName: String,
    val platform: String,
    val certFingerprint: String,
    val pairingToken: String,
    val expiresAtMs: Long,
)

data class PinnedPeer(
    val deviceId: String,
    val deviceName: String,
    val platform: String,
    val certFingerprint: String,
    val lastKnownIp: String?,
    val lastKnownPort: Int?,
    val pairedAtMs: Long,
)

data class LocalDeviceIdentity(
    val deviceId: String,
    val deviceName: String,
    val certPem: String,
    val certFingerprint: String,
)

class PairingException(message: String, cause: Throwable? = null) : Exception(message, cause)

/**
 * Handles Android Keystore EC identity generation/persistence, QR pairing payload parsing,
 * server certificate fingerprint pinning during `/pair`, and mTLS 1.3 SSLContext construction.
 */
class FlickPairingClient(private val context: Context) {
    companion object {
        private const val PROTOCOL_VERSION = 1
        private const val ANDROID_KEYSTORE = "AndroidKeyStore"
        private const val KEY_ALIAS = "flick_device_identity_v2"
        private const val PREFS_NAME = "flick_pairing_store"
        private const val KEY_DEVICE_ID = "device_id"
        private const val KEY_PINNED_PEER = "pinned_peer_json"
        private const val KEY_PREVIOUS_PEERS = "previous_peers_json"
        private const val MAX_PREVIOUS_PEERS = 5
        private const val CONNECT_TIMEOUT_MS = 10_000
        private const val READ_TIMEOUT_MS = 10_000

        fun computeCertFingerprint(cert: X509Certificate): String {
            val digest = MessageDigest.getInstance("SHA-256").digest(cert.encoded)
            val hex = digest.joinToString(separator = "") { byte -> "%02x".format(byte) }
            return "sha256:$hex"
        }

        fun normalizeFingerprint(fp: String): String = fp.trim().lowercase()

        fun encodeCertToPem(cert: X509Certificate): String {
            val b64 = Base64.encodeToString(cert.encoded, Base64.NO_WRAP)
            val wrapped = b64.chunked(64).joinToString("\n")
            return "-----BEGIN CERTIFICATE-----\n$wrapped\n-----END CERTIFICATE-----\n"
        }

        fun isValidLanIpLiteral(ip: String): Boolean {
            if (ip.isEmpty()) return false
            return if (ip.contains(':')) {
                isValidIpv6Literal(ip)
            } else {
                isValidIpv4Literal(ip)
            }
        }

        private fun isValidIpv4Literal(ip: String): Boolean {
            val parts = ip.split('.')
            if (parts.size != 4) return false
            for (part in parts) {
                if (part.isEmpty() || part.length > 3) return false
                if (part.length > 1 && part[0] == '0') return false
                if (!part.all { it in '0'..'9' }) return false
                val value = part.toIntOrNull() ?: return false
                if (value !in 0..255) return false
            }
            return true
        }

        private fun isValidIpv6Literal(ip: String): Boolean {
            if (ip.length !in 2..39) return false
            if (!ip.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' || it == ':' }) return false
            if (ip.contains(":::")) return false
            if (ip.startsWith(':') && !ip.startsWith("::")) return false
            if (ip.endsWith(':') && !ip.endsWith("::")) return false

            val firstDoubleColon = ip.indexOf("::")
            if (firstDoubleColon != ip.lastIndexOf("::")) return false

            fun isValidGroup(group: String): Boolean =
                group.length in 1..4 && group.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }

            return if (firstDoubleColon == -1) {
                val groups = ip.split(':')
                groups.size == 8 && groups.all(::isValidGroup)
            } else {
                val left = ip.substring(0, firstDoubleColon)
                val right = ip.substring(firstDoubleColon + 2)
                val leftGroups = if (left.isEmpty()) emptyList() else left.split(':')
                val rightGroups = if (right.isEmpty()) emptyList() else right.split(':')
                (leftGroups.size + rightGroups.size) < 8 &&
                    leftGroups.all(::isValidGroup) &&
                    rightGroups.all(::isValidGroup)
            }
        }
    }

    private val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    /**
     * Parses and validates a QR pairing payload JSON string produced by the Windows desktop app.
     */
    fun parseQrPairingPayload(rawJson: String): QrPairingPayload {
        val obj = try {
            JSONObject(rawJson)
        } catch (e: Exception) {
            throw PairingException("Invalid QR payload JSON", e)
        }

        val version = obj.optInt("v", -1)
        if (version != PROTOCOL_VERSION) {
            throw PairingException("Unsupported protocol version: $version")
        }

        val ip = obj.optString("ip", "").trim()
        val port = obj.optInt("port", -1)
        val deviceId = obj.optString("deviceId", "").trim()
        val deviceName = obj.optString("deviceName", "").trim()
        val platform = obj.optString("platform", "").trim()
        val certFingerprint = obj.optString("certFingerprint", "").trim()
        val pairingToken = obj.optString("pairingToken", "").trim()
        val expiresAtMs = obj.optLong("expiresAtMs", 0L)

        if (port !in 1..65535) {
            throw PairingException("QR payload contains invalid LAN endpoint")
        }
        if (!isValidLanIpLiteral(ip)) {
            throw PairingException("QR payload contains invalid LAN IP address")
        }
        if (deviceId.isEmpty() || deviceName.isEmpty() || platform.isEmpty()) {
            throw PairingException("QR payload missing device metadata")
        }
        if (certFingerprint.length < 16 || pairingToken.length < 16) {
            throw PairingException("QR payload missing certificate fingerprint or pairing token")
        }
        if (expiresAtMs <= 0L) {
            throw PairingException("QR payload missing expiry timestamp")
        }

        return QrPairingPayload(
            v = version,
            ip = ip,
            port = port,
            deviceId = deviceId,
            deviceName = deviceName,
            platform = platform,
            certFingerprint = certFingerprint,
            pairingToken = pairingToken,
            expiresAtMs = expiresAtMs,
        )
    }

    /**
     * Returns the persistent Android Keystore identity (EC P-256 keypair + self-signed X.509 cert),
     * creating it on first run.
     */
    fun getOrCreateIdentity(): LocalDeviceIdentity {
        val deviceId = prefs.getString(KEY_DEVICE_ID, null) ?: run {
            val generated = "and-${UUID.randomUUID().toString().substring(0, 8)}"
            prefs.edit().putString(KEY_DEVICE_ID, generated).apply()
            generated
        }

        val cert = getOrCreateKeystoreCertificate(deviceId)
        val deviceName = "${Build.MANUFACTURER} ${Build.MODEL}".trim().ifEmpty { "Android" }

        return LocalDeviceIdentity(
            deviceId = deviceId,
            deviceName = deviceName,
            certPem = encodeCertToPem(cert),
            certFingerprint = computeCertFingerprint(cert),
        )
    }

    /**
     * Verifies the Windows PC's TLS certificate against `payload.certFingerprint`,
     * submits Android's certificate + single-use pairing token to `POST /pair`,
     * and persists the pinned peer locally.
     */
    fun pairWithDesktop(payload: QrPairingPayload, deviceNameOverride: String? = null): PinnedPeer {
        if (System.currentTimeMillis() > payload.expiresAtMs) {
            throw PairingException("Pairing QR code has expired")
        }
        if (!isValidLanIpLiteral(payload.ip)) {
            throw PairingException("QR payload contains invalid LAN IP address")
        }

        val identity = getOrCreateIdentity()
        val effectiveDeviceName = deviceNameOverride?.trim()?.takeIf { it.isNotEmpty() } ?: identity.deviceName
        val sslContext = createServerPinnedSslContext(payload.certFingerprint)
        val urlHost = if (payload.ip.contains(':')) "[${payload.ip}]" else payload.ip
        val endpoint = URL("https://$urlHost:${payload.port}/pair")

        val conn = (endpoint.openConnection() as HttpsURLConnection).apply {
            sslSocketFactory = sslContext.socketFactory
            // LAN pairing uses self-signed IP certificates pinned by SHA-256 fingerprint.
            hostnameVerifier = HostnameVerifier { _, _ -> true }
            requestMethod = "POST"
            connectTimeout = CONNECT_TIMEOUT_MS
            readTimeout = READ_TIMEOUT_MS
            doOutput = true
            setRequestProperty("Content-Type", "application/json; charset=utf-8")
        }

        try {
            val requestBody = JSONObject().apply {
                put("pairingToken", payload.pairingToken)
                put("deviceId", identity.deviceId)
                put("deviceName", effectiveDeviceName)
                put("platform", "android")
                put("certPem", identity.certPem)
            }.toString()

            OutputStreamWriter(conn.outputStream, Charsets.UTF_8).use { writer ->
                writer.write(requestBody)
                writer.flush()
            }

            val status = conn.responseCode
            val stream = if (status in 200..299) conn.inputStream else conn.errorStream
            val bodyText = stream?.let {
                BufferedReader(InputStreamReader(it, Charsets.UTF_8)).use { r -> r.readText() }
            }.orEmpty()

            if (status !in 200..299) {
                throw PairingException("Desktop rejected pairing (HTTP $status): $bodyText")
            }

            val resp = JSONObject(bodyText)
            val respFingerprint = resp.optString("certFingerprint", "")
            if (normalizeFingerprint(respFingerprint) != normalizeFingerprint(payload.certFingerprint)) {
                throw PairingException("Desktop response fingerprint did not match QR fingerprint")
            }

            val pinned = PinnedPeer(
                deviceId = resp.optString("deviceId", payload.deviceId),
                deviceName = resp.optString("deviceName", payload.deviceName),
                platform = resp.optString("platform", payload.platform),
                certFingerprint = normalizeFingerprint(respFingerprint),
                lastKnownIp = payload.ip,
                lastKnownPort = payload.port,
                pairedAtMs = resp.optLong("pairedAtMs", System.currentTimeMillis()),
            )
            savePinnedPeer(pinned)
            return pinned
        } finally {
            conn.disconnect()
        }
    }

    /**
     * Builds an mTLS SSLContext and its pinned X509TrustManager for OkHttp / HttpsURLConnection.
     * Presents Android's Keystore client certificate and verifies the desktop server certificate
     * against the pinned SHA-256 fingerprint.
     */
    fun buildMtlsSslContext(peer: PinnedPeer): Pair<SSLContext, X509TrustManager> {
        // Ensure our Android Keystore keypair + cert exist before reading private key & chain.
        getOrCreateIdentity()

        val keyStore = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        val privateKey = keyStore.getKey(KEY_ALIAS, null) as? PrivateKey
            ?: throw PairingException("AndroidKeyStore private key missing for $KEY_ALIAS")
        val certChain = keyStore.getCertificateChain(KEY_ALIAS)
            ?.mapNotNull { it as? X509Certificate }
            ?.toTypedArray()
            ?.takeIf { it.isNotEmpty() }
            ?: throw PairingException("AndroidKeyStore certificate chain missing for $KEY_ALIAS")

        // Use a direct X509ExtendedKeyManager instead of KeyManagerFactory.init(AndroidKeyStore, null),
        // which fails on Android 10+ / MIUI when accessing hardware-backed AndroidKeyStore keys.
        val keyManager = object : X509ExtendedKeyManager() {
            override fun getClientAliases(keyType: String?, issuers: Array<out Principal>?): Array<String> =
                arrayOf(KEY_ALIAS)

            override fun chooseClientAlias(
                keyType: Array<out String>?,
                issuers: Array<out Principal>?,
                socket: Socket?,
            ): String = KEY_ALIAS

            override fun chooseEngineClientAlias(
                keyType: Array<out String>?,
                issuers: Array<out Principal>?,
                engine: SSLEngine?,
            ): String = KEY_ALIAS

            override fun getServerAliases(keyType: String?, issuers: Array<out Principal>?): Array<String>? = null

            override fun chooseServerAlias(
                keyType: String?,
                issuers: Array<out Principal>?,
                socket: Socket?,
            ): String? = null

            override fun getCertificateChain(alias: String?): Array<X509Certificate>? =
                if (alias == KEY_ALIAS) certChain else null

            override fun getPrivateKey(alias: String?): PrivateKey? =
                if (alias == KEY_ALIAS) privateKey else null
        }

        val trustManager = PinnedFingerprintTrustManager(peer.certFingerprint)
        val keyManagers = arrayOf<KeyManager>(keyManager)
        val trustManagers = arrayOf<TrustManager>(trustManager)

        val sslContext = SSLContext.getInstance("TLSv1.3").apply {
            init(keyManagers, trustManagers, SecureRandom())
        }
        return sslContext to trustManager
    }

    /**
     * Builds an mTLS SSLContext presenting Android's Keystore client certificate and
     * verifying the desktop server certificate against the pinned SHA-256 fingerprint.
     */
    fun createPinnedMtlsSslContext(peer: PinnedPeer): SSLContext =
        buildMtlsSslContext(peer).first

    fun updatePinnedPeerEndpoint(ip: String, port: Int) {
        val current = getPinnedPeer() ?: return
        if (current.lastKnownIp == ip && current.lastKnownPort == port) return
        savePinnedPeer(current.copy(lastKnownIp = ip, lastKnownPort = port))
    }

    fun getPinnedPeer(): PinnedPeer? {
        val raw = prefs.getString(KEY_PINNED_PEER, null) ?: return null
        return try {
            val obj = JSONObject(raw)
            PinnedPeer(
                deviceId = obj.getString("deviceId"),
                deviceName = obj.getString("deviceName"),
                platform = obj.getString("platform"),
                certFingerprint = obj.getString("certFingerprint"),
                lastKnownIp = obj.optString("lastKnownIp", "").ifEmpty { null },
                lastKnownPort = obj.optInt("lastKnownPort", -1).takeIf { it > 0 },
                pairedAtMs = obj.getLong("pairedAtMs"),
            )
        } catch (_: Exception) {
            null
        }
    }

    fun clearPinnedPeer() {
        getPinnedPeer()?.let { recordPreviousPeer(it) }
        prefs.edit().remove(KEY_PINNED_PEER).apply()
    }

    fun getPreviousPeers(): List<PinnedPeer> {
        val raw = prefs.getString(KEY_PREVIOUS_PEERS, null) ?: return emptyList()
        return try {
            val arr = JSONArray(raw)
            val result = mutableListOf<PinnedPeer>()
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                val deviceId = obj.optString("deviceId", "").trim()
                val deviceName = obj.optString("deviceName", "").trim()
                val platform = obj.optString("platform", "windows").trim().ifEmpty { "windows" }
                val certFingerprint = obj.optString("certFingerprint", "").trim()
                if (deviceId.isEmpty() && certFingerprint.isEmpty()) continue
                result.add(
                    PinnedPeer(
                        deviceId = deviceId,
                        deviceName = deviceName.ifEmpty { "Windows PC" },
                        platform = platform,
                        certFingerprint = certFingerprint,
                        lastKnownIp = obj.optString("lastKnownIp", "").ifEmpty { null },
                        lastKnownPort = obj.optInt("lastKnownPort", -1).takeIf { it > 0 },
                        pairedAtMs = obj.optLong("lastSeenMs", obj.optLong("pairedAtMs", 0L)),
                    ),
                )
            }
            result
        } catch (_: Exception) {
            emptyList()
        }
    }

    fun forgetPreviousPeer(deviceId: String) {
        val targetId = deviceId.trim()
        if (targetId.isEmpty()) return
        val remaining = getPreviousPeers().filterNot { it.deviceId == targetId }
        savePreviousPeers(remaining)
    }

    private fun recordPreviousPeer(peer: PinnedPeer) {
        val normalizedFp = normalizeFingerprint(peer.certFingerprint)
        val existing = getPreviousPeers().filterNot { candidate ->
            (peer.deviceId.isNotEmpty() && candidate.deviceId == peer.deviceId) ||
                (normalizedFp.isNotEmpty() && normalizeFingerprint(candidate.certFingerprint) == normalizedFp)
        }
        val updatedEntry = peer.copy(pairedAtMs = System.currentTimeMillis())
        val updated = (listOf(updatedEntry) + existing).take(MAX_PREVIOUS_PEERS)
        savePreviousPeers(updated)
    }

    private fun savePreviousPeers(peers: List<PinnedPeer>) {
        val arr = JSONArray()
        for (peer in peers.take(MAX_PREVIOUS_PEERS)) {
            val obj = JSONObject().apply {
                put("deviceId", peer.deviceId)
                put("deviceName", peer.deviceName)
                put("platform", peer.platform)
                put("certFingerprint", peer.certFingerprint)
                if (peer.lastKnownIp != null) put("lastKnownIp", peer.lastKnownIp)
                if (peer.lastKnownPort != null) put("lastKnownPort", peer.lastKnownPort)
                put("lastSeenMs", peer.pairedAtMs)
            }
            arr.put(obj)
        }
        prefs.edit().putString(KEY_PREVIOUS_PEERS, arr.toString()).apply()
    }

    private fun savePinnedPeer(peer: PinnedPeer) {
        val obj = JSONObject().apply {
            put("deviceId", peer.deviceId)
            put("deviceName", peer.deviceName)
            put("platform", peer.platform)
            put("certFingerprint", peer.certFingerprint)
            if (peer.lastKnownIp != null) put("lastKnownIp", peer.lastKnownIp)
            if (peer.lastKnownPort != null) put("lastKnownPort", peer.lastKnownPort)
            put("pairedAtMs", peer.pairedAtMs)
        }
        prefs.edit().putString(KEY_PINNED_PEER, obj.toString()).apply()
        recordPreviousPeer(peer)
    }

    private fun createServerPinnedSslContext(expectedFingerprint: String): SSLContext {
        val trustManagers = arrayOf<TrustManager>(PinnedFingerprintTrustManager(expectedFingerprint))
        return SSLContext.getInstance("TLSv1.3").apply {
            init(null, trustManagers, SecureRandom())
        }
    }

    private fun getOrCreateKeystoreCertificate(deviceId: String): X509Certificate {
        val keyStore = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        val existing = keyStore.getCertificate(KEY_ALIAS) as? X509Certificate
        if (existing != null) {
            return existing
        }

        val notBefore = Calendar.getInstance()
        val notAfter = Calendar.getInstance().apply { add(Calendar.YEAR, 10) }

        val spec = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_SIGN or KeyProperties.PURPOSE_VERIFY,
        )
            .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
            // Conscrypt TLS 1.3 signs CertificateVerify via NONEwithECDSA (DIGEST_NONE),
            // while X.509 / TLS 1.2 paths use SHA-256/384/512.
            .setDigests(
                KeyProperties.DIGEST_NONE,
                KeyProperties.DIGEST_SHA256,
                KeyProperties.DIGEST_SHA384,
                KeyProperties.DIGEST_SHA512,
            )
            .setCertificateSubject(X500Principal("CN=$deviceId, O=Flick"))
            .setCertificateSerialNumber(BigInteger(64, SecureRandom()))
            .setCertificateNotBefore(notBefore.time)
            .setCertificateNotAfter(notAfter.time)
            .build()

        val kpg = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, ANDROID_KEYSTORE)
        kpg.initialize(spec)
        kpg.generateKeyPair()

        return (keyStore.getCertificate(KEY_ALIAS) as? X509Certificate)
            ?: throw PairingException("Failed to load generated Android Keystore certificate")
    }

    private class PinnedFingerprintTrustManager(expectedFingerprint: String) : X509TrustManager {
        private val expected = normalizeFingerprint(expectedFingerprint)

        override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) {
            throw CertificateException("Client trust check not supported on client TrustManager")
        }

        override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
            val leaf = chain?.firstOrNull()
                ?: throw CertificateException("Server presented an empty certificate chain")
            val actual = computeCertFingerprint(leaf)
            if (!MessageDigest.isEqual(actual.toByteArray(), expected.toByteArray())) {
                throw CertificateException(
                    "Server certificate fingerprint mismatch: expected $expected, got $actual",
                )
            }
        }

        override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    }
}
