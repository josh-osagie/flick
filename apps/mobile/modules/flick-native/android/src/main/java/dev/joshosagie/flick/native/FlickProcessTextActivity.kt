package dev.joshosagie.flick.native

import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.WindowManager
import android.widget.Toast

/**
 * Lightweight transparent Activity handling Android's native text-selection action
 * (`android.intent.action.PROCESS_TEXT`).
 *
 * Appears alongside `Copy | Share | Flick` in any Android app's text-selection toolbar.
 * Reads `EXTRA_PROCESS_TEXT` (read-only), beams it to the paired Windows PC over the
 * encrypted mTLS Control Lane, shows a brief Toast, and finishes without opening the main UI.
 */
class FlickProcessTextActivity : Activity() {
    private val mainHandler = Handler(Looper.getMainLooper())

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        // Keep completely invisible and non-intrusive over the source app while sending.
        window.addFlags(
            WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE or
                WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE,
        )

        val selectedText = intent?.getCharSequenceExtra(Intent.EXTRA_PROCESS_TEXT)?.toString()
        if (selectedText.isNullOrEmpty()) {
            Toast.makeText(applicationContext, "Nothing selected to flick", Toast.LENGTH_SHORT).show()
            finish()
            return
        }

        val appCtx = applicationContext
        Thread({
            try {
                val peerName = FlickBridgeHolder.get(appCtx).sendTextImmediate(selectedText)
                mainHandler.post {
                    Toast.makeText(appCtx, "Flicked to $peerName", Toast.LENGTH_SHORT).show()
                    if (!isFinishing) {
                        finish()
                    }
                }
            } catch (e: Exception) {
                val msg = e.message?.takeIf { it.isNotBlank() } ?: "Could not reach paired PC"
                mainHandler.post {
                    Toast.makeText(appCtx, "Flick: $msg", Toast.LENGTH_SHORT).show()
                    if (!isFinishing) {
                        finish()
                    }
                }
            }
        }, "flick-process-text").apply {
            isDaemon = true
            start()
        }
    }
}
