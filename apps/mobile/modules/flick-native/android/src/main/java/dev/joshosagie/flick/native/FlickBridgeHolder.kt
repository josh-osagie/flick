package dev.joshosagie.flick.native

import android.content.Context

/**
 * Process-wide singleton holder for [FlickLanBridge] so Expo's [FlickNativeModule],
 * [FlickProcessTextActivity], and [FlickShareActivity] share the same mTLS Control Lane
 * connection and pairing store.
 */
object FlickBridgeHolder {
    @Volatile
    private var instance: FlickLanBridge? = null

    fun get(context: Context): FlickLanBridge {
        instance?.let { return it }
        return synchronized(this) {
            instance ?: FlickLanBridge(context.applicationContext).also { instance = it }
        }
    }
}
