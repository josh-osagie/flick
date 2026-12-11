package dev.joshosagie.flick.native

import android.app.Activity
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.WindowManager
import android.widget.Toast
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Ultra-fast 1x1 transparent focusable Activity used to read Android's clipboard
 * from the background (Android 10+ requires window focus to read `ClipboardManager.primaryClip`).
 *
 * Triggered by:
 * - Quick Settings Tile (`FlickQuickTileService`)
 * - Ongoing Notification "Send Clipboard" action (`FlickSyncService`)
 * - Personal Auto-Sync (`FlickClipboardAccessibilityService`, with `EXTRA_SILENT = true`)
 *
 * Strictly ignores sensitive clips (`EXTRA_IS_SENSITIVE`), paused state, and EchoGuard hashes.
 */
class FlickClipboardReadActivity : Activity() {
    companion object {
        const val EXTRA_SILENT = "dev.joshosagie.flick.extra.SILENT"
        private const val FOCUS_TIMEOUT_MS = 1_500L
        private const val AUTO_DEDUPE_WINDOW_MS = 1_500L

        @Volatile
        private var lastAutoSentHash: String? = null

        @Volatile
        private var lastAutoSentAtMs: Long = 0L

        fun createIntent(context: Context, silent: Boolean): Intent {
            return Intent(context, FlickClipboardReadActivity::class.java).apply {
                putExtra(EXTRA_SILENT, silent)
                addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or
                        Intent.FLAG_ACTIVITY_NO_ANIMATION or
                        Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS,
                )
            }
        }
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private val handled = AtomicBoolean(false)

    private val timeoutRunnable = Runnable {
        if (handled.compareAndSet(false, true)) {
            finishSilently()
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        // 1x1 transparent focusable window so Android 10+ grants primaryClip read access
        // without visibly disturbing the user's current app.
        window.apply {
            setLayout(1, 1)
            setGravity(Gravity.TOP or Gravity.START)
            clearFlags(WindowManager.LayoutParams.FLAG_DIM_BEHIND)
            addFlags(WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL)
            val lp = attributes
            lp.dimAmount = 0f
            lp.alpha = 0f
            attributes = lp
        }

        @Suppress("DEPRECATION")
        overridePendingTransition(0, 0)
        mainHandler.postDelayed(timeoutRunnable, FOCUS_TIMEOUT_MS)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus || !handled.compareAndSet(false, true)) {
            return
        }
        mainHandler.removeCallbacks(timeoutRunnable)

        val silent = intent?.getBooleanExtra(EXTRA_SILENT, false) == true
        val appCtx = applicationContext
        val bridge = FlickBridgeHolder.get(appCtx)

        if (bridge.getPinnedDesktopPeer() == null) {
            if (!silent) {
                Toast.makeText(appCtx, "Flick: No paired PC — open Flick to pair", Toast.LENGTH_SHORT).show()
            }
            finishSilently()
            return
        }

        if (bridge.isPaused()) {
            if (!silent) {
                Toast.makeText(appCtx, "Flick is paused", Toast.LENGTH_SHORT).show()
            }
            finishSilently()
            return
        }

        val clipboard = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        if (clipboard == null) {
            finishSilently()
            return
        }

        if (bridge.isSensitiveClip(clipboard.primaryClipDescription)) {
            finishSilently()
            return
        }

        val clip = try {
            clipboard.primaryClip
        } catch (_: Exception) {
            null
        }

        if (clip == null || clip.itemCount == 0) {
            if (!silent) {
                Toast.makeText(appCtx, "Flick: Clipboard is empty", Toast.LENGTH_SHORT).show()
            }
            finishSilently()
            return
        }

        val text = try {
            clip.getItemAt(0).coerceToText(this)?.toString()
        } catch (_: Exception) {
            null
        }

        if (text.isNullOrEmpty()) {
            if (!silent) {
                Toast.makeText(appCtx, "Flick: Nothing to send", Toast.LENGTH_SHORT).show()
            }
            finishSilently()
            return
        }

        if (bridge.isEchoSuppressed(text)) {
            if (!silent) {
                Toast.makeText(appCtx, "Flick: Already synced", Toast.LENGTH_SHORT).show()
            }
            finishSilently()
            return
        }

        if (silent) {
            val hash = FlickControlClient.sha256Hex(text)
            val now = System.currentTimeMillis()
            if (hash == lastAutoSentHash && (now - lastAutoSentAtMs) < AUTO_DEDUPE_WINDOW_MS) {
                finishSilently()
                return
            }
            lastAutoSentHash = hash
            lastAutoSentAtMs = now
        }

        // Release focus immediately now that clipboard text has been captured.
        finishSilently()

        Thread({
            try {
                val peerName = bridge.sendClipboardImmediateGuarded(text)
                if (!silent && peerName != null) {
                    mainHandler.post {
                        Toast.makeText(appCtx, "Flicked to $peerName", Toast.LENGTH_SHORT).show()
                    }
                }
            } catch (e: Exception) {
                if (!silent) {
                    val msg = e.message?.takeIf { it.isNotBlank() } ?: "Could not reach paired PC"
                    mainHandler.post {
                        Toast.makeText(appCtx, "Flick: $msg", Toast.LENGTH_SHORT).show()
                    }
                }
            }
        }, "flick-clipboard-read").apply {
            isDaemon = true
            start()
        }
    }

    override fun onDestroy() {
        mainHandler.removeCallbacks(timeoutRunnable)
        super.onDestroy()
    }

    private fun finishSilently() {
        if (!isFinishing) {
            finish()
        }
        @Suppress("DEPRECATION")
        overridePendingTransition(0, 0)
    }
}
