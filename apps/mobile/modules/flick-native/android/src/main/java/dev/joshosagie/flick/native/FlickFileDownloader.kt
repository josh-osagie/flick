package dev.joshosagie.flick.native

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.media.MediaScannerConnection
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.security.MessageDigest
import java.util.Locale
import java.util.UUID
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import javax.net.ssl.HostnameVerifier

data class FileOffer(
    val id: String,
    val fileName: String,
    val mimeType: String,
    val sizeBytes: Long,
    val sha256: String,
    val autoCopyToClipboard: Boolean,
)

data class DownloadResult(
    val id: String,
    val fileName: String,
    val mimeType: String,
    val savedUri: Uri,
    val savedPath: String,
    val sizeBytes: Long,
    val elapsedMs: Long,
    val sha256Verified: Boolean,
)

/**
 * High-speed mTLS Bulk Data Lane downloader for Windows -> Android.
 *
 * Streams `GET https://<host>:<port>/download/<id>` with a flat 256 KB buffer and
 * incremental SHA-256 verification directly into Android's public `Downloads/Flick`
 * directory (indexed by MediaStore so photos/videos appear immediately in Gallery),
 * then posts a completion notification with 1-tap Open and Share actions.
 */
class FlickFileDownloader(
    private val context: Context,
    private val pairingClient: FlickPairingClient,
) {
    companion object {
        private const val STREAM_BUFFER_BYTES = 256 * 1024 // 256 KB flat buffer
        private const val MAX_FILE_BYTES = 500L * 1024L * 1024L // 500 MB
        private const val CONNECT_TIMEOUT_SEC = 5L
        private const val IO_TIMEOUT_SEC = 60L
        private const val NOTIFICATION_CHANNEL_ID = "flick_transfers"
        private const val NOTIFICATION_CHANNEL_NAME = "Flick Transfers"
        private val notificationCounter = AtomicInteger(4000)

        fun sanitizeFileName(raw: String): String {
            val base = raw.replace('\\', '/')
                .substringAfterLast('/')
                .trim()
                .replace(Regex("[<>:\"|?*\\x00-\\x1F\\x7F]"), "_")
                .replace(Regex("\\.{2,}"), ".")
                .trim(' ', '.')
            return if (base.isEmpty() || base == "." || base == "..") "flick_file.bin" else base
        }

        private fun formatSize(bytes: Long): String {
            if (bytes < 1024L) return "$bytes B"
            val kb = bytes / 1024.0
            if (kb < 1024.0) return String.format(Locale.US, "%.1f KB", kb)
            val mb = kb / 1024.0
            if (mb < 1024.0) return String.format(Locale.US, "%.1f MB", mb)
            return String.format(Locale.US, "%.2f GB", mb / 1024.0)
        }
    }

    fun downloadFile(
        offer: FileOffer,
        host: String,
        port: Int,
        peer: PinnedPeer,
    ): DownloadResult {
        if (offer.id.isBlank()) {
            throw IllegalArgumentException("file_offer missing id")
        }
        if (offer.sizeBytes > MAX_FILE_BYTES) {
            throw IOException("File exceeds maximum allowed size of 500 MB")
        }

        val safeName = sanitizeFileName(offer.fileName)
        val (sslContext, trustManager) = pairingClient.buildMtlsSslContext(peer)

        val client = OkHttpClient.Builder()
            .sslSocketFactory(sslContext.socketFactory, trustManager)
            // Identity is verified via PinnedFingerprintTrustManager (SHA-256 cert pinning).
            .hostnameVerifier(HostnameVerifier { _, _ -> true })
            .connectTimeout(CONNECT_TIMEOUT_SEC, TimeUnit.SECONDS)
            .readTimeout(IO_TIMEOUT_SEC, TimeUnit.SECONDS)
            .writeTimeout(IO_TIMEOUT_SEC, TimeUnit.SECONDS)
            .callTimeout(0, TimeUnit.MILLISECONDS)
            .build()

        val url = "https://$host:$port/download/${Uri.encode(offer.id)}"
        val request = Request.Builder().url(url).get().build()
        val startMs = System.currentTimeMillis()

        try {
            client.newCall(request).execute().use { response ->
                if (!response.isSuccessful) {
                    throw IOException("Download failed with HTTP ${response.code}")
                }
                val body = response.body ?: throw IOException("Empty response body")
                val effectiveMime = offer.mimeType.ifBlank {
                    response.header("Content-Type")?.substringBefore(';')?.trim()
                        ?: "application/octet-stream"
                }
                val expectedSha256 = offer.sha256.ifBlank {
                    response.header("X-Flick-SHA256").orEmpty()
                }.trim()

                val saved = body.byteStream().use { input ->
                    saveStreamToDownloads(
                        input = input,
                        fileName = safeName,
                        mimeType = effectiveMime,
                        expectedSha256 = expectedSha256,
                    )
                }

                val elapsedMs = (System.currentTimeMillis() - startMs).coerceAtLeast(1L)
                postCompletionNotification(
                    fileName = safeName,
                    mimeType = effectiveMime,
                    savedUri = saved.uri,
                    sizeBytes = saved.bytesWritten,
                    elapsedMs = elapsedMs,
                )

                return DownloadResult(
                    id = offer.id,
                    fileName = safeName,
                    mimeType = effectiveMime,
                    savedUri = saved.uri,
                    savedPath = saved.displayPath,
                    sizeBytes = saved.bytesWritten,
                    elapsedMs = elapsedMs,
                    sha256Verified = saved.sha256Verified,
                )
            }
        } finally {
            try {
                client.dispatcher.executorService.shutdown()
                client.connectionPool.evictAll()
            } catch (_: Exception) {
            }
        }
    }

    private data class SavedFile(
        val uri: Uri,
        val displayPath: String,
        val bytesWritten: Long,
        val sha256Verified: Boolean,
    )

    @Suppress("DEPRECATION")
    private fun saveStreamToDownloads(
        input: InputStream,
        fileName: String,
        mimeType: String,
        expectedSha256: String,
    ): SavedFile {
        val resolver = context.contentResolver
        val isMedia = mimeType.startsWith("image/", ignoreCase = true) ||
            mimeType.startsWith("video/", ignoreCase = true)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val relPath = "${Environment.DIRECTORY_DOWNLOADS}/Flick"
            val values = ContentValues().apply {
                put(MediaStore.Downloads.DISPLAY_NAME, fileName)
                put(MediaStore.Downloads.MIME_TYPE, mimeType)
                put(MediaStore.Downloads.RELATIVE_PATH, relPath)
                put(MediaStore.Downloads.IS_PENDING, 1)
            }
            val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values)
                ?: throw IOException("Failed to create MediaStore entry in Downloads/Flick")

            try {
                val (bytesWritten, actualSha256) = resolver.openOutputStream(uri)?.use { out ->
                    streamAndHash(input, out)
                } ?: throw IOException("Failed to open MediaStore OutputStream")

                val verified = verifyDigest(expectedSha256, actualSha256)
                val ready = ContentValues().apply {
                    put(MediaStore.Downloads.IS_PENDING, 0)
                }
                resolver.update(uri, ready, null, null)

                if (isMedia) {
                    triggerMediaScanForUri(uri, mimeType)
                }

                return SavedFile(
                    uri = uri,
                    displayPath = "$relPath/$fileName",
                    bytesWritten = bytesWritten,
                    sha256Verified = verified,
                )
            } catch (e: Exception) {
                try {
                    resolver.delete(uri, null, null)
                } catch (_: Exception) {
                }
                throw e
            }
        } else {
            val downloadsDir = Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS)
            val flickDir = File(downloadsDir, "Flick").apply { mkdirs() }
            val tmpFile = File(flickDir, ".flick-${UUID.randomUUID()}.tmp")

            try {
                val (bytesWritten, actualSha256) = FileOutputStream(tmpFile).use { out ->
                    streamAndHash(input, out)
                }
                val verified = verifyDigest(expectedSha256, actualSha256)
                val targetFile = resolveCollisionFile(flickDir, fileName)
                if (!tmpFile.renameTo(targetFile)) {
                    throw IOException("Failed to finalize downloaded file")
                }

                MediaScannerConnection.scanFile(
                    context,
                    arrayOf(targetFile.absolutePath),
                    arrayOf(mimeType),
                    null,
                )

                return SavedFile(
                    uri = Uri.fromFile(targetFile),
                    displayPath = targetFile.absolutePath,
                    bytesWritten = bytesWritten,
                    sha256Verified = verified,
                )
            } catch (e: Exception) {
                if (tmpFile.exists()) {
                    tmpFile.delete()
                }
                throw e
            }
        }
    }

    private fun streamAndHash(input: InputStream, output: OutputStream): Pair<Long, String> {
        val digest = MessageDigest.getInstance("SHA-256")
        val buffer = ByteArray(STREAM_BUFFER_BYTES)
        var totalBytes = 0L

        while (true) {
            val read = input.read(buffer)
            if (read == -1) break
            totalBytes += read
            if (totalBytes > MAX_FILE_BYTES) {
                throw IOException("Stream exceeded maximum allowed size of 500 MB")
            }
            output.write(buffer, 0, read)
            digest.update(buffer, 0, read)
        }
        output.flush()

        val shaHex = digest.digest().joinToString(separator = "") { b -> "%02x".format(b) }
        return totalBytes to shaHex
    }

    private fun verifyDigest(expected: String, actual: String): Boolean {
        if (expected.isEmpty()) return false
        if (!expected.equals(actual, ignoreCase = true)) {
            throw IOException("SHA-256 mismatch: expected $expected, got $actual")
        }
        return true
    }

    @Suppress("DEPRECATION")
    private fun triggerMediaScanForUri(uri: Uri, mimeType: String) {
        try {
            val projection = arrayOf(MediaStore.MediaColumns.DATA)
            context.contentResolver.query(uri, projection, null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val idx = cursor.getColumnIndex(MediaStore.MediaColumns.DATA)
                    if (idx >= 0) {
                        val filePath = cursor.getString(idx)
                        if (!filePath.isNullOrBlank()) {
                            MediaScannerConnection.scanFile(
                                context,
                                arrayOf(filePath),
                                arrayOf(mimeType),
                                null,
                            )
                        }
                    }
                }
            }
        } catch (_: Exception) {
            // MediaProvider already indexes Downloads on API 29+.
        }
    }

    private fun resolveCollisionFile(dir: File, safeName: String): File {
        val canonicalDirPrefix = dir.canonicalPath + File.separator
        fun verifiedCandidate(name: String): File {
            val file = File(dir, name)
            if (!file.canonicalPath.startsWith(canonicalDirPrefix)) {
                throw IOException("Refusing to write outside target directory")
            }
            return file
        }

        var candidate = verifiedCandidate(safeName)
        if (!candidate.exists()) return candidate

        val dotIdx = safeName.lastIndexOf('.')
        val stem = if (dotIdx > 0) safeName.substring(0, dotIdx) else safeName
        val ext = if (dotIdx > 0) safeName.substring(dotIdx) else ""

        for (i in 1..10_000) {
            candidate = verifiedCandidate("$stem ($i)$ext")
            if (!candidate.exists()) return candidate
        }
        return verifiedCandidate("${UUID.randomUUID()}-$safeName")
    }

    @Suppress("DEPRECATION")
    private fun postCompletionNotification(
        fileName: String,
        mimeType: String,
        savedUri: Uri,
        sizeBytes: Long,
        elapsedMs: Long,
    ) {
        val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
            ?: return

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val existing = manager.getNotificationChannel(NOTIFICATION_CHANNEL_ID)
            if (existing == null) {
                val channel = NotificationChannel(
                    NOTIFICATION_CHANNEL_ID,
                    NOTIFICATION_CHANNEL_NAME,
                    NotificationManager.IMPORTANCE_DEFAULT,
                ).apply {
                    description = "Completed file transfers received from Flick desktop"
                }
                manager.createNotificationChannel(channel)
            }
        }

        val notifId = notificationCounter.incrementAndGet()
        val pendingFlags = PendingIntent.FLAG_UPDATE_CURRENT or
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) PendingIntent.FLAG_IMMUTABLE else 0

        val openIntent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(savedUri, mimeType)
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        val openPendingIntent = PendingIntent.getActivity(
            context,
            notifId * 2,
            openIntent,
            pendingFlags,
        )

        val shareBase = Intent(Intent.ACTION_SEND).apply {
            type = mimeType
            putExtra(Intent.EXTRA_STREAM, savedUri)
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        }
        val shareChooser = Intent.createChooser(shareBase, "Share $fileName").apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
        }
        val sharePendingIntent = PendingIntent.getActivity(
            context,
            notifId * 2 + 1,
            shareChooser,
            pendingFlags,
        )

        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(context, NOTIFICATION_CHANNEL_ID)
        } else {
            Notification.Builder(context)
        }

        val speedMBps = (sizeBytes.toDouble() / (elapsedMs.coerceAtLeast(1L) / 1000.0)) / (1024.0 * 1024.0)
        val subtitle = "${formatSize(sizeBytes)} · ${String.format(Locale.US, "%.1f", speedMBps)} MB/s · Downloads/Flick"

        builder
            .setSmallIcon(android.R.drawable.stat_sys_download_done)
            .setContentTitle("Received $fileName")
            .setContentText(subtitle)
            .setAutoCancel(true)
            .setContentIntent(openPendingIntent)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            builder.addAction(
                Notification.Action.Builder(
                    null,
                    "Share",
                    sharePendingIntent,
                ).build(),
            )
        } else {
            builder.addAction(0, "Share", sharePendingIntent)
        }

        try {
            manager.notify(notifId, builder.build())
        } catch (_: SecurityException) {
            // POST_NOTIFICATIONS permission not yet granted on Android 13+.
        }
    }
}
