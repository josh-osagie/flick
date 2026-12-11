package dev.joshosagie.flick.native

import android.app.PendingIntent
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import androidx.annotation.RequiresApi

/**
 * Native Android Quick Settings Tile ("Flick Clipboard").
 *
 * Lets the user push their current Android clipboard to the paired Windows PC in one tap
 * from the notification shade without leaving WhatsApp, Telegram, or any other app.
 */
@RequiresApi(Build.VERSION_CODES.N)
class FlickQuickTileService : TileService() {
    companion object {
        private const val REQUEST_CODE_TILE_CLICK = 201
    }

    override fun onStartListening() {
        super.onStartListening()
        updateTileState()
    }

    override fun onClick() {
        super.onClick()
        val readIntent = FlickClipboardReadActivity.createIntent(this, silent = false)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            val pendingIntent = PendingIntent.getActivity(
                this,
                REQUEST_CODE_TILE_CLICK,
                readIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            startActivityAndCollapse(pendingIntent)
        } else {
            @Suppress("DEPRECATION")
            startActivityAndCollapse(readIntent)
        }
    }

    private fun updateTileState() {
        val tile = qsTile ?: return
        val bridge = FlickBridgeHolder.get(applicationContext)
        val status = bridge.getSessionStatus()

        tile.label = "Flick Clipboard"
        tile.state = if (status.status == "connected") {
            Tile.STATE_ACTIVE
        } else {
            Tile.STATE_INACTIVE
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            tile.subtitle = status.peerName ?: "Not paired"
        }

        tile.updateTile()
    }
}
