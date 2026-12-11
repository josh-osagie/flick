package dev.joshosagie.flick.native

import android.content.ContentResolver
import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import okhttp3.Call
import okhttp3.MediaType
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okio.BufferedSink
import org.json.JSONObject
import java.io.IOException
import java.security.MessageDigest
import java.util.UUID
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import javax.net.ssl.HostnameVerifier

enum class UploadPhase {
    HASHING,
    UPLOADING,
    FINALIZING,
}

data class UploadProgress(
    val phase: UploadPhase,
    val fileIndex: Int,
    val fileCount: Int,
    val fileName: String,
    val bytesTransferred: Long,
    val totalBytes: Long,
    val progress: Float, // 0f..1f
    val speedBytesPerSec: Double,
)

data class UploadResult(
    val id: String,
    val fileName: String,
    val savedPath: String?,
    val sizeBytes: Long,
    val elapsedMs: Long,
    val speedBytesPerSec: Double,
    val copiedToClipboard: Boolean,
    val peerName: String,
)

class UploadException(message: String, cause: Throwable? = null) : Exception(message, cause)

/**
 * High-speed mTLS Bulk Data Lane uploader for Android -> Windows.
 *
 * Streams directly from Android's [ContentResolver] with a flat 256 KB buffer
 * (never loading the file into RAM) to `PUT https://<host>:<port>/upload/<fileName>?id=...&sha256=...`.
 */
class FlickFileUploader(
    private val context: Context,
    private val pairingClient: FlickPairingClient,
    private val discoveryClient: FlickDiscoveryClient,
    private val controlClient: FlickControlClient,
    private val historyStore: FlickHistoryStore = FlickHistoryStore(context),
) {
    companion object {
        private const val STREAM_BUFFER_BYTES = 256 * 1024 // 256 KB flat buffer
        private const val MAX_FILE_BYTES = 500L * 1024L * 1024L // 500 MB
        private const val PROGRESS_THROTTLE_MS = 100L
        private const val CONNECT_TIMEOUT_SEC = 5L
        private const val IO_TIMEOUT_SEC = 60L
    }

    private val resolver: ContentResolver = context.contentResolver

    fun uploadFiles(
        uris: List<Uri>,
        cancelled: AtomicBoolean = AtomicBoolean(false),
        activeCallRef: AtomicReference<Call?> = AtomicReference(null),
        onProgress: (UploadProgress) -> Unit = {},
    ): List<UploadResult> {
        if (uris.isEmpty()) {
            throw UploadException("No files to send")
        }

        val peer = pairingClient.getPinnedPeer()
            ?: throw UploadException("No paired PC — open Flick to pair")

        val (sslContext, trustManager) = try {
            pairingClient.buildMtlsSslContext(peer)
        } catch (e: Exception) {
            throw UploadException("TLS setup failed: ${e.message ?: e.javaClass.simpleName}", e)
        }

        val client = OkHttpClient.Builder()
            .sslSocketFactory(sslContext.socketFactory, trustManager)
            // Identity is verified via PinnedFingerprintTrustManager (SHA-256 cert pinning).
            .hostnameVerifier(HostnameVerifier { _, _ -> true })
            .connectTimeout(CONNECT_TIMEOUT_SEC, TimeUnit.SECONDS)
            .writeTimeout(IO_TIMEOUT_SEC, TimeUnit.SECONDS)
            .readTimeout(IO_TIMEOUT_SEC, TimeUnit.SECONDS)
            .callTimeout(0, TimeUnit.MILLISECONDS)
            .build()

        var endpoint = resolveInitialEndpoint(peer)
            ?: throw UploadException("PC not reachable on Wi-Fi")

        val results = mutableListOf<UploadResult>()
        try {
            val totalFiles = uris.size
            for ((index, uri) in uris.withIndex()) {
                if (cancelled.get()) {
                    throw UploadException("Transfer cancelled")
                }

                val result = try {
                    uploadSingleFile(
                        client = client,
                        endpoint = endpoint,
                        peer = peer,
                        uri = uri,
                        fileIndex = index,
                        fileCount = totalFiles,
                        cancelled = cancelled,
                        activeCallRef = activeCallRef,
                        onProgress = onProgress,
                    )
                } catch (e: IOException) {
                    if (cancelled.get()) {
                        throw UploadException("Transfer cancelled", e)
                    }
                    // Cached IP may have changed on Wi-Fi; rediscover once and retry.
                    val rediscovered = discoveryClient.discoverPeer(peer, timeoutMs = 2_500L)
                        ?: throw UploadException("Could not reach ${peer.deviceName}: ${e.message ?: "network error"}", e)
                    endpoint = rediscovered
                    uploadSingleFile(
                        client = client,
                        endpoint = endpoint,
                        peer = peer,
                        uri = uri,
                        fileIndex = index,
                        fileCount = totalFiles,
                        cancelled = cancelled,
                        activeCallRef = activeCallRef,
                        onProgress = onProgress,
                    )
                }

                pairingClient.updatePinnedPeerEndpoint(endpoint.host, endpoint.port)
                results.add(result)
            }
            return results
        } finally {
            activeCallRef.set(null)
            try {
                client.dispatcher.executorService.shutdown()
                client.connectionPool.evictAll()
            } catch (_: Exception) {
            }
        }
    }

    private fun resolveInitialEndpoint(peer: PinnedPeer): DiscoveredEndpoint? {
        controlClient.getActiveEndpoint()?.let { (host, port) ->
            return DiscoveredEndpoint(
                host = host,
                port = port,
                deviceName = peer.deviceName,
                source = "control-lane",
            )
        }

        val cachedIp = peer.lastKnownIp?.trim()?.takeIf { it.isNotEmpty() }
        if (cachedIp != null) {
            return DiscoveredEndpoint(
                host = cachedIp,
                port = peer.lastKnownPort ?: FlickDiscoveryClient.DEFAULT_LAN_PORT,
                deviceName = peer.deviceName,
                source = "cached-ip",
            )
        }

        return discoveryClient.discoverPeer(peer, timeoutMs = 2_500L)
    }

    private fun uploadSingleFile(
        client: OkHttpClient,
        endpoint: DiscoveredEndpoint,
        peer: PinnedPeer,
        uri: Uri,
        fileIndex: Int,
        fileCount: Int,
        cancelled: AtomicBoolean,
        activeCallRef: AtomicReference<Call?>,
        onProgress: (UploadProgress) -> Unit,
    ): UploadResult {
        val meta = queryFileMetadata(uri)
        val fileName = meta.fileName
        val mimeType = meta.mimeType

        onProgress(
            UploadProgress(
                phase = UploadPhase.HASHING,
                fileIndex = fileIndex,
                fileCount = fileCount,
                fileName = fileName,
                bytesTransferred = 0L,
                totalBytes = meta.reportedSize.coerceAtLeast(0L),
                progress = 0f,
                speedBytesPerSec = 0.0,
            ),
        )

        val (sha256Hex, exactSize) = computeStreamingSha256AndSize(uri, cancelled)
        if (exactSize > MAX_FILE_BYTES) {
            throw UploadException("$fileName exceeds the 500 MB limit")
        }

        val transferId = UUID.randomUUID().toString()
        val encodedName = Uri.encode(fileName)
        val url = "https://${endpoint.host}:${endpoint.port}/upload/$encodedName" +
            "?id=$transferId&sha256=$sha256Hex&size=$exactSize"

        val startNs = System.nanoTime()
        val requestBody = StreamingUriRequestBody(
            resolver = resolver,
            uri = uri,
            contentType = mimeType.toMediaTypeOrNull() ?: "application/octet-stream".toMediaType(),
            exactSize = exactSize,
            fileIndex = fileIndex,
            fileCount = fileCount,
            fileName = fileName,
            cancelled = cancelled,
            onProgress = onProgress,
        )

        val request = Request.Builder()
            .url(url)
            .put(requestBody)
            .build()

        val call = client.newCall(request)
        activeCallRef.set(call)

        call.execute().use { response ->
            val bodyStr = response.body?.string().orEmpty()
            if (!response.isSuccessful) {
                val serverErr = try {
                    JSONObject(bodyStr).optString("error", "").ifBlank { null }
                } catch (_: Exception) {
                    null
                }
                throw UploadException(serverErr ?: "Upload rejected (HTTP ${response.code})")
            }

            onProgress(
                UploadProgress(
                    phase = UploadPhase.FINALIZING,
                    fileIndex = fileIndex,
                    fileCount = fileCount,
                    fileName = fileName,
                    bytesTransferred = exactSize,
                    totalBytes = exactSize,
                    progress = 1f,
                    speedBytesPerSec = computeSpeed(exactSize, startNs),
                ),
            )

            val respJson = try {
                JSONObject(bodyStr)
            } catch (_: Exception) {
                JSONObject()
            }

            val elapsedMs = respJson.optLong("elapsedMs", ((System.nanoTime() - startNs) / 1_000_000L).coerceAtLeast(1L))
            val speed = if (respJson.has("speedBytesPerSec")) {
                respJson.optDouble("speedBytesPerSec", computeSpeed(exactSize, startNs))
            } else {
                computeSpeed(exactSize, startNs)
            }

            val uploadResult = UploadResult(
                id = respJson.optString("id", transferId),
                fileName = respJson.optString("fileName", fileName),
                savedPath = respJson.optString("savedPath", "").ifEmpty { null },
                sizeBytes = respJson.optLong("sizeBytes", exactSize),
                elapsedMs = elapsedMs,
                speedBytesPerSec = speed,
                copiedToClipboard = respJson.optBoolean("copiedToClipboard", true),
                peerName = endpoint.deviceName ?: peer.deviceName,
            )

            val kind = if (mimeType.startsWith("image/", ignoreCase = true)) "image" else "file"
            historyStore.prepend(
                TransferHistoryRecord(
                    id = uploadResult.id,
                    direction = "outgoing",
                    kind = kind,
                    peerName = uploadResult.peerName,
                    fileName = uploadResult.fileName,
                    sizeBytes = uploadResult.sizeBytes,
                    elapsedMs = uploadResult.elapsedMs,
                    timestampMs = System.currentTimeMillis(),
                ),
            )
            return uploadResult
        }
    }

    private fun computeStreamingSha256AndSize(uri: Uri, cancelled: AtomicBoolean): Pair<String, Long> {
        val digest = MessageDigest.getInstance("SHA-256")
        val buffer = ByteArray(STREAM_BUFFER_BYTES)
        var total = 0L

        val input = resolver.openInputStream(uri)
            ?: throw UploadException("Could not read shared file")

        input.use { stream ->
            while (true) {
                if (cancelled.get()) {
                    throw UploadException("Transfer cancelled")
                }
                val read = stream.read(buffer)
                if (read <= 0) break
                digest.update(buffer, 0, read)
                total += read
                if (total > MAX_FILE_BYTES) {
                    throw UploadException("File exceeds the 500 MB limit")
                }
            }
        }

        val hex = digest.digest().joinToString(separator = "") { b -> "%02x".format(b) }
        return hex to total
    }

    private data class FileMetadata(
        val fileName: String,
        val mimeType: String,
        val reportedSize: Long,
    )

    private fun queryFileMetadata(uri: Uri): FileMetadata {
        val mimeType = resolver.getType(uri) ?: "application/octet-stream"
        var displayName: String? = null
        var size = -1L

        try {
            resolver.query(
                uri,
                arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE),
                null,
                null,
                null,
            )?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val nameIdx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (nameIdx >= 0) {
                        displayName = cursor.getString(nameIdx)
                    }
                    val sizeIdx = cursor.getColumnIndex(OpenableColumns.SIZE)
                    if (sizeIdx >= 0 && !cursor.isNull(sizeIdx)) {
                        size = cursor.getLong(sizeIdx)
                    }
                }
            }
        } catch (_: Exception) {
            // Fall back to URI path segment.
        }

        val resolvedName = displayName?.trim()?.takeIf { it.isNotEmpty() }
            ?: uri.lastPathSegment?.substringAfterLast('/')?.trim()?.takeIf { it.isNotEmpty() }
            ?: run {
                val ext = MimeTypeMap.getSingleton().getExtensionFromMimeType(mimeType)
                if (!ext.isNullOrBlank()) "flick_file.$ext" else "flick_file.bin"
            }

        return FileMetadata(
            fileName = resolvedName,
            mimeType = mimeType,
            reportedSize = size,
        )
    }

    private fun computeSpeed(bytes: Long, startNs: Long): Double {
        val elapsedSec = ((System.nanoTime() - startNs) / 1_000_000_000.0).coerceAtLeast(0.001)
        return bytes.toDouble() / elapsedSec
    }

    private class StreamingUriRequestBody(
        private val resolver: ContentResolver,
        private val uri: Uri,
        private val contentType: MediaType,
        private val exactSize: Long,
        private val fileIndex: Int,
        private val fileCount: Int,
        private val fileName: String,
        private val cancelled: AtomicBoolean,
        private val onProgress: (UploadProgress) -> Unit,
    ) : RequestBody() {
        override fun contentType(): MediaType = contentType

        override fun contentLength(): Long = exactSize

        override fun isOneShot(): Boolean = true

        override fun writeTo(sink: BufferedSink) {
            val input = resolver.openInputStream(uri)
                ?: throw IOException("Unable to open shared file stream")

            val buffer = ByteArray(STREAM_BUFFER_BYTES)
            val startNs = System.nanoTime()
            var transferred = 0L
            var lastEmitMs = 0L

            input.use { stream ->
                while (true) {
                    if (cancelled.get()) {
                        throw IOException("Transfer cancelled")
                    }
                    val read = stream.read(buffer)
                    if (read <= 0) break

                    sink.write(buffer, 0, read)
                    transferred += read

                    val nowMs = System.currentTimeMillis()
                    if (nowMs - lastEmitMs >= PROGRESS_THROTTLE_MS || transferred >= exactSize) {
                        lastEmitMs = nowMs
                        val elapsedSec = ((System.nanoTime() - startNs) / 1_000_000_000.0).coerceAtLeast(0.001)
                        val speed = transferred.toDouble() / elapsedSec
                        val progress = if (exactSize > 0L) {
                            (transferred.toDouble() / exactSize.toDouble()).toFloat().coerceIn(0f, 1f)
                        } else {
                            1f
                        }
                        onProgress(
                            UploadProgress(
                                phase = UploadPhase.UPLOADING,
                                fileIndex = fileIndex,
                                fileCount = fileCount,
                                fileName = fileName,
                                bytesTransferred = transferred,
                                totalBytes = exactSize,
                                progress = progress,
                                speedBytesPerSec = speed,
                            ),
                        )
                    }
                }
                sink.flush()
            }
        }
    }
}
