package dev.joshosagie.flick.native

import android.app.Activity
import android.content.Intent
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.OpenableColumns
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.webkit.MimeTypeMap
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import okhttp3.Call
import java.io.ByteArrayOutputStream
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

/**
 * Lightweight transparent overlay Activity for Android's Share Sheet
 * (`ACTION_SEND` and `ACTION_SEND_MULTIPLE`).
 *
 * Immediately streams shared file(s) directly from [android.content.ContentResolver] to
 * the paired Windows PC over the mTLS Bulk Data Lane with a compact progress/MB/s card,
 * or beams shared plain text over the Control Lane, then auto-dismisses cleanly.
 */
class FlickShareActivity : Activity() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val cancelled = AtomicBoolean(false)
    private val activeCallRef = AtomicReference<Call?>(null)

    private lateinit var dotView: View
    private lateinit var titleView: TextView
    private lateinit var countBadgeView: TextView
    private lateinit var cancelButton: TextView
    private lateinit var fileNameView: TextView
    private lateinit var progressTrack: FrameLayout
    private lateinit var progressFill: View
    private lateinit var leftStatView: TextView
    private lateinit var speedView: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(buildOverlayView())

        val incoming = intent
        if (incoming == null) {
            finish()
            return
        }

        val uris = extractSharedUris(incoming)
        if (uris.isNotEmpty()) {
            startFileUpload(uris, incoming.type)
            return
        }

        val sharedText = incoming.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
        if (!sharedText.isNullOrEmpty()) {
            startTextShare(sharedText)
            return
        }

        showErrorAndDismiss("Nothing supported to flick")
    }

    override fun onDestroy() {
        cancelled.set(true)
        activeCallRef.getAndSet(null)?.cancel()
        mainHandler.removeCallbacksAndMessages(null)
        super.onDestroy()
    }

    @Suppress("DEPRECATION")
    private fun extractSharedUris(intent: Intent): List<Uri> {
        return when (intent.action) {
            Intent.ACTION_SEND -> {
                val uri = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                    intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
                } else {
                    intent.getParcelableExtra(Intent.EXTRA_STREAM)
                }
                if (uri != null) listOf(uri) else emptyList()
            }

            Intent.ACTION_SEND_MULTIPLE -> {
                val list = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                    intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java)
                } else {
                    intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM)
                }
                list?.filterNotNull().orEmpty()
            }

            else -> emptyList()
        }
    }

    private fun startTextShare(text: String) {
        val bridge = FlickBridgeHolder.get(applicationContext)
        val peerName = bridge.getPinnedDesktopPeer()?.deviceName ?: "PC"
        titleView.text = "Flicking to $peerName"
        fileNameView.text = text.replace('\n', ' ').trim()
        leftStatView.text = "Sending text…"
        speedView.text = ""
        setProgressBar(0.35f, Color.parseColor("#7C3AED"))

        Thread({
            try {
                val deliveredTo = bridge.sendTextImmediate(text)
                mainHandler.post {
                    if (isFinishing) return@post
                    showSuccessAndDismiss(
                        title = "Flicked to $deliveredTo",
                        subtitle = "Copied to Windows clipboard",
                        speedText = "Ctrl+V ready",
                    )
                }
            } catch (e: Exception) {
                mainHandler.post {
                    if (isFinishing) return@post
                    showErrorAndDismiss(e.message ?: "Could not reach paired PC")
                }
            }
        }, "flick-share-text").apply {
            isDaemon = true
            start()
        }
    }

    private fun startFileUpload(uris: List<Uri>, intentMimeType: String?) {
        val bridge = FlickBridgeHolder.get(applicationContext)
        val peerName = bridge.getPinnedDesktopPeer()?.deviceName ?: "PC"
        titleView.text = "Flicking to $peerName"
        if (uris.size > 1) {
            countBadgeView.visibility = View.VISIBLE
            countBadgeView.text = "1 / ${uris.size}"
        }
        fileNameView.text = "Preparing…"
        leftStatView.text = "Preparing…"
        speedView.text = ""

        Thread({
            try {
                // Fast inline Control Lane path for a single image <= 2 MB so Ctrl+V
                // pastes the image pixels directly into browsers, Slack/Discord, and Figma.
                if (uris.size == 1) {
                    val inlineCandidate = tryReadInlineImage(uris[0], intentMimeType)
                    if (inlineCandidate != null) {
                        mainHandler.post {
                            if (isFinishing) return@post
                            fileNameView.text = inlineCandidate.fileName
                            leftStatView.text = "Beaming screenshot…"
                            setProgressBar(0.45f, Color.parseColor("#7C3AED"))
                        }
                        val deliveredTo = bridge.sendImageImmediate(
                            bytes = inlineCandidate.bytes,
                            mimeType = inlineCandidate.mimeType,
                            fileName = inlineCandidate.fileName,
                        )
                        mainHandler.post {
                            if (isFinishing) return@post
                            showSuccessAndDismiss(
                                title = "Flicked to $deliveredTo",
                                subtitle = "${formatBytes(inlineCandidate.bytes.size.toLong())} · Ctrl+V ready",
                                speedText = "Inline",
                            )
                        }
                        return@Thread
                    }
                }

                val results = bridge.getFileUploader().uploadFiles(
                    uris = uris,
                    cancelled = cancelled,
                    activeCallRef = activeCallRef,
                    onProgress = { p ->
                        mainHandler.post {
                            if (isFinishing) return@post
                            renderProgress(p, peerName)
                        }
                    },
                )

                val totalBytes = results.sumOf { it.sizeBytes }
                val totalElapsedMs = results.sumOf { it.elapsedMs }.coerceAtLeast(1L)
                val avgSpeed = (totalBytes.toDouble() * 1000.0) / totalElapsedMs.toDouble()
                val targetName = results.lastOrNull()?.peerName ?: peerName
                val headline = if (results.size == 1) {
                    "Flicked to $targetName"
                } else {
                    "Flicked ${results.size} files to $targetName"
                }
                val detail = if (results.lastOrNull()?.copiedToClipboard == true) {
                    "${formatBytes(totalBytes)} · Ctrl+V ready"
                } else {
                    "${formatBytes(totalBytes)} · Saved to Downloads/Flick"
                }

                mainHandler.post {
                    if (isFinishing) return@post
                    showSuccessAndDismiss(
                        title = headline,
                        subtitle = detail,
                        speedText = formatSpeed(avgSpeed),
                    )
                }
            } catch (e: Exception) {
                mainHandler.post {
                    if (isFinishing) return@post
                    if (cancelled.get()) {
                        finish()
                    } else {
                        showErrorAndDismiss(e.message ?: "Upload failed")
                    }
                }
            }
        }, "flick-share-upload").apply {
            isDaemon = true
            start()
        }
    }

    private data class InlineImageCandidate(
        val bytes: ByteArray,
        val mimeType: String,
        val fileName: String,
    )

    /**
     * Checks whether a single shared URI is an image <= 2 MB suitable for inline
     * Control Lane syncing. Returns `null` for non-images or images > 2 MB so the
     * caller transparently routes them through [FlickFileUploader] (Bulk Data Lane).
     */
    private fun tryReadInlineImage(uri: Uri, intentMimeType: String?): InlineImageCandidate? {
        val resolvedMime = contentResolver.getType(uri)?.takeIf { it.isNotBlank() }
            ?: intentMimeType?.takeIf { it.isNotBlank() && !it.endsWith("/*") }
            ?: return null
        if (!resolvedMime.startsWith("image/", ignoreCase = true)) {
            return null
        }

        var displayName: String? = null
        var reportedSize = -1L
        try {
            contentResolver.query(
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
                        reportedSize = cursor.getLong(sizeIdx)
                    }
                }
            }
        } catch (_: Exception) {
        }

        val maxBytes = FlickControlClient.MAX_INLINE_IMAGE_BYTES
        if (reportedSize > maxBytes.toLong()) {
            return null
        }

        val input = contentResolver.openInputStream(uri) ?: return null
        val out = ByteArrayOutputStream(if (reportedSize > 0) reportedSize.toInt() else 64 * 1024)
        val buf = ByteArray(32 * 1024)
        var total = 0
        input.use { stream ->
            while (true) {
                if (cancelled.get()) return null
                val read = stream.read(buf)
                if (read <= 0) break
                total += read
                if (total > maxBytes) {
                    // Exceeds 2 MB threshold -> transparently fall back to Bulk Data Lane.
                    return null
                }
                out.write(buf, 0, read)
            }
        }
        val bytes = out.toByteArray()
        if (bytes.isEmpty()) return null

        val ext = MimeTypeMap.getSingleton().getExtensionFromMimeType(resolvedMime)?.ifBlank { null } ?: "png"
        val fileName = displayName?.trim()?.takeIf { it.isNotEmpty() }
            ?: uri.lastPathSegment?.substringAfterLast('/')?.trim()?.takeIf { it.isNotEmpty() }
            ?: "screenshot-${System.currentTimeMillis()}.$ext"

        return InlineImageCandidate(
            bytes = bytes,
            mimeType = resolvedMime,
            fileName = fileName,
        )
    }

    private fun renderProgress(p: UploadProgress, peerName: String) {
        titleView.text = "Flicking to $peerName"
        fileNameView.text = p.fileName
        if (p.fileCount > 1) {
            countBadgeView.visibility = View.VISIBLE
            countBadgeView.text = "${p.fileIndex + 1} / ${p.fileCount}"
        } else {
            countBadgeView.visibility = View.GONE
        }

        when (p.phase) {
            UploadPhase.HASHING -> {
                setProgressBar(0.08f, Color.parseColor("#7C3AED"))
                leftStatView.text = "Preparing SHA-256…"
                speedView.text = ""
            }

            UploadPhase.UPLOADING -> {
                setProgressBar(p.progress.coerceAtLeast(0.04f), Color.parseColor("#7C3AED"))
                val pct = (p.progress * 100f).toInt().coerceIn(0, 100)
                leftStatView.text = "$pct% · ${formatBytes(p.bytesTransferred)} / ${formatBytes(p.totalBytes)}"
                speedView.text = formatSpeed(p.speedBytesPerSec)
            }

            UploadPhase.FINALIZING -> {
                setProgressBar(1f, Color.parseColor("#7C3AED"))
                leftStatView.text = "Verifying checksum…"
                speedView.text = formatSpeed(p.speedBytesPerSec)
            }
        }
    }

    private fun showSuccessAndDismiss(title: String, subtitle: String, speedText: String) {
        dotView.background = circleDrawable(Color.parseColor("#10B981"))
        titleView.text = title
        cancelButton.visibility = View.GONE
        setProgressBar(1f, Color.parseColor("#10B981"))
        leftStatView.text = subtitle
        speedView.setTextColor(Color.parseColor("#34D399"))
        speedView.text = speedText

        mainHandler.postDelayed({
            if (!isFinishing) {
                finish()
            }
        }, 900L)
    }

    private fun showErrorAndDismiss(message: String) {
        dotView.background = circleDrawable(Color.parseColor("#EF4444"))
        titleView.text = "Flick failed"
        fileNameView.text = message
        setProgressBar(1f, Color.parseColor("#EF4444"))
        leftStatView.text = "Tap to dismiss"
        speedView.text = ""

        mainHandler.postDelayed({
            if (!isFinishing) {
                finish()
            }
        }, 2_200L)
    }

    private fun setProgressBar(fraction: Float, color: Int) {
        val clamped = fraction.coerceIn(0f, 1f)
        progressFill.background = roundedRectDrawable(color, dp(4).toFloat())
        progressTrack.post {
            val trackWidth = progressTrack.width
            if (trackWidth > 0) {
                val lp = progressFill.layoutParams
                lp.width = (trackWidth * clamped).toInt().coerceAtLeast(dp(6))
                progressFill.layoutParams = lp
            }
        }
    }

    private fun buildOverlayView(): View {
        val root = FrameLayout(this).apply {
            setBackgroundColor(Color.parseColor("#40000000"))
            setOnClickListener {
                // Allow tapping outside only if already failed/finished; cancel button handles active abort.
            }
        }

        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = GradientDrawable().apply {
                shape = GradientDrawable.RECTANGLE
                cornerRadius = dp(22).toFloat()
                setColor(Color.parseColor("#141416"))
                setStroke(dp(1), Color.parseColor("#2A2A2E"))
            }
            setPadding(dp(20), dp(18), dp(20), dp(18))
            elevation = dp(12).toFloat()
            setOnClickListener {
                if (cancelButton.visibility == View.GONE) {
                    finish()
                }
            }
        }

        // Top row: status dot + title + optional file count badge + cancel button
        val headerRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }

        dotView = View(this).apply {
            background = circleDrawable(Color.parseColor("#7C3AED"))
        }
        headerRow.addView(dotView, LinearLayout.LayoutParams(dp(10), dp(10)).apply {
            marginEnd = dp(10)
        })

        titleView = TextView(this).apply {
            setTextColor(Color.parseColor("#FAF9F5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            typeface = Typeface.DEFAULT_BOLD
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
            text = "Flicking…"
        }
        headerRow.addView(titleView, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))

        countBadgeView = TextView(this).apply {
            setTextColor(Color.parseColor("#C4B5FD"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
            typeface = Typeface.MONOSPACE
            background = roundedRectDrawable(Color.parseColor("#2E1065"), dp(10).toFloat())
            setPadding(dp(8), dp(2), dp(8), dp(2))
            visibility = View.GONE
        }
        headerRow.addView(
            countBadgeView,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                marginStart = dp(8)
            },
        )

        cancelButton = TextView(this).apply {
            text = "×"
            setTextColor(Color.parseColor("#A1A1AA"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 20f)
            setPadding(dp(10), dp(0), dp(2), dp(0))
            setOnClickListener {
                cancelled.set(true)
                activeCallRef.getAndSet(null)?.cancel()
                finish()
            }
        }
        headerRow.addView(
            cancelButton,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                marginStart = dp(6)
            },
        )

        card.addView(headerRow, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT))

        // File name
        fileNameView = TextView(this).apply {
            setTextColor(Color.parseColor("#D4D4D8"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.MIDDLE
            text = ""
        }
        card.addView(
            fileNameView,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                topMargin = dp(8)
            },
        )

        // Progress bar
        progressTrack = FrameLayout(this).apply {
            background = roundedRectDrawable(Color.parseColor("#27272A"), dp(4).toFloat())
        }
        progressFill = View(this).apply {
            background = roundedRectDrawable(Color.parseColor("#7C3AED"), dp(4).toFloat())
        }
        progressTrack.addView(progressFill, FrameLayout.LayoutParams(dp(12), ViewGroup.LayoutParams.MATCH_PARENT))
        card.addView(
            progressTrack,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(6)).apply {
                topMargin = dp(12)
            },
        )

        // Footer stats row: left = percentage & size, right = MB/s
        val statsRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }

        leftStatView = TextView(this).apply {
            setTextColor(Color.parseColor("#A1A1AA"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
        }
        statsRow.addView(leftStatView, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))

        speedView = TextView(this).apply {
            setTextColor(Color.parseColor("#A78BFA"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            typeface = Typeface.MONOSPACE
            maxLines = 1
        }
        statsRow.addView(
            speedView,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                marginStart = dp(12)
            },
        )

        card.addView(
            statsRow,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                topMargin = dp(10)
            },
        )

        val cardParams = FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
            Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL,
        ).apply {
            marginStart = dp(16)
            marginEnd = dp(16)
            bottomMargin = dp(28)
        }
        root.addView(card, cardParams)
        return root
    }

    private fun dp(value: Int): Int =
        TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, value.toFloat(), resources.displayMetrics).toInt()

    private fun circleDrawable(color: Int): GradientDrawable =
        GradientDrawable().apply {
            shape = GradientDrawable.OVAL
            setColor(color)
        }

    private fun roundedRectDrawable(color: Int, radiusPx: Float): GradientDrawable =
        GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = radiusPx
            setColor(color)
        }

    private fun formatBytes(bytes: Long): String {
        if (bytes < 1024L) return "$bytes B"
        val kb = bytes / 1024.0
        if (kb < 1024.0) return String.format(Locale.US, "%.1f KB", kb)
        val mb = kb / 1024.0
        if (mb < 1024.0) return String.format(Locale.US, "%.1f MB", mb)
        return String.format(Locale.US, "%.2f GB", mb / 1024.0)
    }

    private fun formatSpeed(bytesPerSec: Double): String {
        if (bytesPerSec <= 0.0) return ""
        val mbPerSec = bytesPerSec / (1024.0 * 1024.0)
        return if (mbPerSec >= 1.0) {
            String.format(Locale.US, "%.1f MB/s", mbPerSec)
        } else {
            val kbPerSec = bytesPerSec / 1024.0
            String.format(Locale.US, "%.0f KB/s", kbPerSec)
        }
    }
}
