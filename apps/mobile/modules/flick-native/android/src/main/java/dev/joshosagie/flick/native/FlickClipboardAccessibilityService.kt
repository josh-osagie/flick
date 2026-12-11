package dev.joshosagie.flick.native

import android.accessibilityservice.AccessibilityService
import android.content.ComponentName
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.text.TextUtils
import android.view.accessibility.AccessibilityEvent
import java.util.Locale
import java.util.concurrent.atomic.AtomicLong

/**
 * Lightweight, battery-friendly `AccessibilityService` for Personal Auto-Sync.
 *
 * Listens for copy-related UI clicks and system/app "copied" toast/notification events
 * (without full window content scraping), then triggers [FlickClipboardReadActivity] in
 * silent mode to read and beam non-sensitive clipboard text to the paired Windows PC.
 */
class FlickClipboardAccessibilityService : AccessibilityService() {
    companion object {
        private const val COOLDOWN_MS = 600L
        private const val CLIPBOARD_SETTLE_DELAY_MS = 180L

        fun isServiceEnabled(context: Context): Boolean {
            val expectedComponent = ComponentName(context, FlickClipboardAccessibilityService::class.java)
            val enabledServices = Settings.Secure.getString(
                context.contentResolver,
                Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            ) ?: return false

            val splitter = TextUtils.SimpleStringSplitter(':')
            splitter.setString(enabledServices)
            while (splitter.hasNext()) {
                val component = ComponentName.unflattenFromString(splitter.next())
                if (component == expectedComponent) {
                    return true
                }
            }
            return false
        }
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private val lastTriggerMs = AtomicLong(0L)

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event == null) return

        // Ignore events originating from Flick itself.
        if (event.packageName?.toString() == packageName) return

        val bridge = FlickBridgeHolder.get(applicationContext)
        if (bridge.isPaused() || bridge.getPinnedDesktopPeer() == null || bridge.getSessionStatus().status == "disconnected") {
            return
        }

        val isCopySignal = when (event.eventType) {
            AccessibilityEvent.TYPE_VIEW_CLICKED -> matchesCopyClick(event)
            AccessibilityEvent.TYPE_NOTIFICATION_STATE_CHANGED -> matchesCopiedNotice(event)
            AccessibilityEvent.TYPE_WINDOW_CONTENT_CHANGED -> matchesCopiedNotice(event)
            else -> false
        }

        if (!isCopySignal) return

        val now = System.currentTimeMillis()
        val prev = lastTriggerMs.get()
        if (now - prev < COOLDOWN_MS) return
        if (!lastTriggerMs.compareAndSet(prev, now)) return

        // Brief settle delay so the source app completes ClipboardManager.setPrimaryClip().
        mainHandler.postDelayed({
            if (bridge.isPaused() || bridge.getPinnedDesktopPeer() == null || bridge.getSessionStatus().status == "disconnected") {
                return@postDelayed
            }
            try {
                startActivity(FlickClipboardReadActivity.createIntent(applicationContext, silent = true))
            } catch (_: Exception) {
                // Ignore if OS blocks background launch in restricted states.
            }
        }, CLIPBOARD_SETTLE_DELAY_MS)
    }

    override fun onInterrupt() {
        // No ongoing speech/feedback to interrupt.
    }

    override fun onDestroy() {
        mainHandler.removeCallbacksAndMessages(null)
        super.onDestroy()
    }

    private fun extractEventText(event: AccessibilityEvent): String {
        val sb = StringBuilder()
        event.contentDescription?.let { desc ->
            if (desc.isNotEmpty()) {
                sb.append(desc).append(' ')
            }
        }
        for (part in event.text) {
            if (!part.isNullOrEmpty()) {
                sb.append(part).append(' ')
            }
        }
        return sb.toString().lowercase(Locale.ROOT).trim()
    }

    private fun matchesCopyClick(event: AccessibilityEvent): Boolean {
        val text = extractEventText(event)
        if (text.isEmpty() || text.length > 80) return false
        if (text.contains("copyright")) return false
        return text == "copy" ||
            text.startsWith("copy ") ||
            text.endsWith(" copy") ||
            text.contains(" copy ") ||
            text.contains("copy link") ||
            text.contains("copy url") ||
            text.contains("copy text") ||
            text.contains("copy message")
    }

    private fun matchesCopiedNotice(event: AccessibilityEvent): Boolean {
        val text = extractEventText(event)
        if (text.isEmpty() || text.length > 120) return false
        return text.contains("copied") || text.contains("clipboard")
    }
}
