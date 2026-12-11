package dev.joshosagie.flick.native

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject

data class TransferHistoryRecord(
    val id: String,
    val direction: String,
    val kind: String,
    val peerName: String,
    val previewText: String? = null,
    val fileName: String? = null,
    val sizeBytes: Long = 0L,
    val elapsedMs: Long = 0L,
    val timestampMs: Long = System.currentTimeMillis(),
)

/**
 * Local persistent transfer history store backed by SharedPreferences.
 * Retains up to [MAX_HISTORY_ITEMS] (20) recent transfers across app restarts.
 */
class FlickHistoryStore(context: Context) {
    companion object {
        const val MAX_HISTORY_ITEMS = 20
        private const val PREFS_NAME = "flick_transfer_history"
        private const val KEY_ITEMS = "items"
    }

    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    @Synchronized
    fun list(): List<TransferHistoryRecord> {
        val raw = prefs.getString(KEY_ITEMS, null) ?: return emptyList()
        return try {
            val arr = JSONArray(raw)
            val result = ArrayList<TransferHistoryRecord>(arr.length().coerceAtMost(MAX_HISTORY_ITEMS))
            for (i in 0 until arr.length()) {
                if (result.size >= MAX_HISTORY_ITEMS) break
                val obj = arr.optJSONObject(i) ?: continue
                val id = obj.optString("id", "").trim()
                if (id.isEmpty()) continue
                result.add(
                    TransferHistoryRecord(
                        id = id,
                        direction = obj.optString("direction", "incoming"),
                        kind = obj.optString("kind", "text"),
                        peerName = obj.optString("peerName", "Windows PC"),
                        previewText = obj.optString("previewText", "").ifEmpty { null },
                        fileName = obj.optString("fileName", "").ifEmpty { null },
                        sizeBytes = obj.optLong("sizeBytes", 0L),
                        elapsedMs = obj.optLong("elapsedMs", 0L),
                        timestampMs = obj.optLong("timestampMs", 0L),
                    ),
                )
            }
            result
        } catch (_: Exception) {
            emptyList()
        }
    }

    @Synchronized
    fun prepend(record: TransferHistoryRecord) {
        val current = list().toMutableList()
        current.removeAll { it.id == record.id }
        current.add(0, record)
        val trimmed = if (current.size > MAX_HISTORY_ITEMS) {
            current.subList(0, MAX_HISTORY_ITEMS)
        } else {
            current
        }
        saveLocked(trimmed)
    }

    @Synchronized
    fun clear() {
        prefs.edit().putString(KEY_ITEMS, "[]").apply()
    }

    private fun saveLocked(items: List<TransferHistoryRecord>) {
        val arr = JSONArray()
        for (item in items) {
            val obj = JSONObject().apply {
                put("id", item.id)
                put("direction", item.direction)
                put("kind", item.kind)
                put("peerName", item.peerName)
                if (!item.previewText.isNullOrEmpty()) {
                    put("previewText", item.previewText)
                }
                if (!item.fileName.isNullOrEmpty()) {
                    put("fileName", item.fileName)
                }
                put("sizeBytes", item.sizeBytes)
                put("elapsedMs", item.elapsedMs)
                put("timestampMs", item.timestampMs)
            }
            arr.put(obj)
        }
        prefs.edit().putString(KEY_ITEMS, arr.toString()).apply()
    }
}
