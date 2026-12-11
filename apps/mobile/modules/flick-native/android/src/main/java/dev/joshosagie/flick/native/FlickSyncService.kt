package dev.joshosagie.flick.native

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.drawable.Icon
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.service.quicksettings.TileService
import dev.joshosagie.flick.module.R

/**
 * Persistent low-overhead `ForegroundService` (`dataSync`) that keeps the mTLS Control Lane
 * WebSocket alive when Flick is minimized or the screen locks.
 *
 * Displays a quiet ongoing notification showing paired PC connection status with 3 actions:
 * - Send Clipboard (launches [FlickClipboardReadActivity])
 * - Pause / Resume (toggles pause and updates notification)
 * - Disconnect (disconnects peer and stops the service cleanly)
 */
class FlickSyncService : Service() {
    companion object {
        const val CHANNEL_ID = "flick_sync_service"
        private const val CHANNEL_NAME = "Flick Sync"
        private const val NOTIFICATION_ID = 1001

        const val ACTION_START = "dev.joshosagie.flick.action.SYNC_START"
        const val ACTION_STOP = "dev.joshosagie.flick.action.SYNC_STOP"
        const val ACTION_TOGGLE_PAUSE = "dev.joshosagie.flick.action.SYNC_TOGGLE_PAUSE"
        const val ACTION_DISCONNECT = "dev.joshosagie.flick.action.SYNC_DISCONNECT"

        private const val REQ_OPEN_APP = 100
        private const val REQ_SEND_CLIPBOARD = 101
        private const val REQ_TOGGLE_PAUSE = 102
        private const val REQ_DISCONNECT = 103

        @Volatile
        var isRunning: Boolean = false
            private set

        fun start(context: Context) {
            val appCtx = context.applicationContext
            val intent = Intent(appCtx, FlickSyncService::class.java).apply {
                action = ACTION_START
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                appCtx.startForegroundService(intent)
            } else {
                appCtx.startService(intent)
            }
        }

        fun stop(context: Context) {
            val appCtx = context.applicationContext
            if (!isRunning) {
                return
            }
            try {
                appCtx.stopService(Intent(appCtx, FlickSyncService::class.java))
            } catch (_: Exception) {
            }
        }
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private lateinit var notificationManager: NotificationManager
    private lateinit var bridge: FlickLanBridge

    private val statusListener: () -> Unit = {
        mainHandler.post {
            if (isRunning) {
                updateNotification()
            }
            requestTileRefresh()
        }
    }

    override fun onCreate() {
        super.onCreate()
        isRunning = true
        notificationManager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        bridge = FlickBridgeHolder.get(applicationContext)
        ensureNotificationChannel()
        bridge.addStatusListener(statusListener)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        ensureNotificationChannel()

        when (intent?.action) {
            ACTION_DISCONNECT -> {
                bridge.disconnectPeer()
                stopForegroundCompat()
                stopSelf()
                return START_NOT_STICKY
            }

            ACTION_STOP -> {
                stopForegroundCompat()
                stopSelf()
                return START_NOT_STICKY
            }

            ACTION_TOGGLE_PAUSE -> {
                val nextPaused = !bridge.isPaused()
                bridge.setPaused(nextPaused)
                startForegroundCompat(buildNotification())
                return START_STICKY
            }

            else -> {
                if (bridge.getPinnedDesktopPeer() == null) {
                    // Android O+ requires startForeground before stopSelf if started via startForegroundService.
                    startForegroundCompat(buildNotification())
                    stopForegroundCompat()
                    stopSelf()
                    return START_NOT_STICKY
                }
                startForegroundCompat(buildNotification())
                bridge.connectToPairedPeer()
                updateNotification()
                return START_STICKY
            }
        }
    }

    override fun onDestroy() {
        isRunning = false
        bridge.removeStatusListener(statusListener)
        mainHandler.removeCallbacksAndMessages(null)
        requestTileRefresh()
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    private fun ensureNotificationChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val existing = notificationManager.getNotificationChannel(CHANNEL_ID)
            if (existing == null) {
                val channel = NotificationChannel(
                    CHANNEL_ID,
                    CHANNEL_NAME,
                    NotificationManager.IMPORTANCE_LOW,
                ).apply {
                    description = "Keeps Flick connected to your Windows PC over local Wi-Fi"
                    setShowBadge(false)
                    enableLights(false)
                    enableVibration(false)
                    setSound(null, null)
                }
                notificationManager.createNotificationChannel(channel)
            }
        }
    }

    private fun startForegroundCompat(notification: Notification) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(
                NOTIFICATION_ID,
                notification,
                ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC,
            )
        } else {
            startForeground(NOTIFICATION_ID, notification)
        }
    }

    private fun stopForegroundCompat() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
            stopForeground(STOP_FOREGROUND_REMOVE)
        } else {
            @Suppress("DEPRECATION")
            stopForeground(true)
        }
    }

    private fun updateNotification() {
        try {
            notificationManager.notify(NOTIFICATION_ID, buildNotification())
        } catch (_: Exception) {
        }
    }

    private fun requestTileRefresh() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
            try {
                TileService.requestListeningState(
                    applicationContext,
                    ComponentName(applicationContext, FlickQuickTileService::class.java),
                )
            } catch (_: Exception) {
            }
        }
    }

    private fun buildNotification(): Notification {
        val status = bridge.getSessionStatus()
        val peerName = status.peerName ?: bridge.getPinnedDesktopPeer()?.deviceName ?: "PC"
        val isPaused = status.status == "paused" || bridge.isPaused()

        val title = when {
            isPaused -> "Paused ($peerName)"
            status.status == "connected" -> "Connected to $peerName"
            else -> "Connecting to $peerName…"
        }

        val subtitle = when {
            isPaused -> "Clipboard sync paused · tap Resume to continue"
            status.status == "connected" -> {
                val rtt = status.latencyMs
                if (rtt != null) "LAN clipboard live · ${rtt}ms" else "LAN clipboard live"
            }
            else -> "Waiting for $peerName on local Wi-Fi"
        }

        val mutableFlags = PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE

        val launchIntent = packageManager.getLaunchIntentForPackage(packageName)?.apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        }
        val contentPendingIntent = launchIntent?.let {
            PendingIntent.getActivity(this, REQ_OPEN_APP, it, mutableFlags)
        }

        val sendClipIntent = FlickClipboardReadActivity.createIntent(this, silent = false)
        val sendClipPendingIntent = PendingIntent.getActivity(
            this,
            REQ_SEND_CLIPBOARD,
            sendClipIntent,
            mutableFlags,
        )

        val togglePauseIntent = Intent(this, FlickSyncService::class.java).apply {
            action = ACTION_TOGGLE_PAUSE
        }
        val togglePausePendingIntent = PendingIntent.getService(
            this,
            REQ_TOGGLE_PAUSE,
            togglePauseIntent,
            mutableFlags,
        )

        val disconnectIntent = Intent(this, FlickSyncService::class.java).apply {
            action = ACTION_DISCONNECT
        }
        val disconnectPendingIntent = PendingIntent.getService(
            this,
            REQ_DISCONNECT,
            disconnectIntent,
            mutableFlags,
        )

        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(this, CHANNEL_ID)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this).setPriority(Notification.PRIORITY_LOW)
        }

        builder
            .setSmallIcon(R.drawable.ic_flick_bolt)
            .setContentTitle(title)
            .setContentText(subtitle)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setCategory(Notification.CATEGORY_SERVICE)
            .setVisibility(Notification.VISIBILITY_PUBLIC)

        if (contentPendingIntent != null) {
            builder.setContentIntent(contentPendingIntent)
        }

        val pauseLabel = if (isPaused) "Resume" else "Pause"

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            val icon = Icon.createWithResource(this, R.drawable.ic_flick_bolt)
            builder.addAction(Notification.Action.Builder(icon, "Send Clipboard", sendClipPendingIntent).build())
            builder.addAction(Notification.Action.Builder(icon, pauseLabel, togglePausePendingIntent).build())
            builder.addAction(Notification.Action.Builder(icon, "Disconnect", disconnectPendingIntent).build())
        } else {
            @Suppress("DEPRECATION")
            builder.addAction(R.drawable.ic_flick_bolt, "Send Clipboard", sendClipPendingIntent)
            @Suppress("DEPRECATION")
            builder.addAction(R.drawable.ic_flick_bolt, pauseLabel, togglePausePendingIntent)
            @Suppress("DEPRECATION")
            builder.addAction(R.drawable.ic_flick_bolt, "Disconnect", disconnectPendingIntent)
        }

        return builder.build()
    }
}
