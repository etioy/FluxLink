package com.fluxlink.downloader

import admmobile.Admmobile
import android.content.Context
import android.content.SharedPreferences
import android.os.SystemClock
import org.json.JSONArray
import org.json.JSONObject

// Main-thread only. Accumulate monotonic engine deltas, never snapshots of job history.
internal object TransferStats {
    private lateinit var prefs: SharedPreferences
    private val keys = listOf("wifi", "cellular", "other", "completed")
    private val totals = LongArray(4)
    private var previous = LongArray(4)
    private var since = 0L
    private var peak = 0L
    private var weighted = 0.0
    private var duration = 0L
    private var lastTick = 0L
    private var sinceTick = 0L
    private var lastSave = 0L
    private var lastDisplay = 0L
    private var dirty = false
    var observer: ((JSONObject) -> Unit)? = null

    fun start(context: Context) {
        prefs = context.getSharedPreferences("transfer-statistics-v1", Context.MODE_PRIVATE)
        keys.forEachIndexed { i, key -> totals[i] = prefs.getLong(key, 0) }
        peak = prefs.getLong("peak", 0)
        duration = prefs.getLong("duration", 0)
        weighted = prefs.getString("weighted", null)?.toDoubleOrNull() ?: 0.0
        since = prefs.getLong("since", System.currentTimeMillis())
        dirty = !prefs.contains("since")
        previous.fill(0)
        flush()
    }

    private fun read(): LongArray? = runCatching {
        val data = JSONArray(Admmobile.transferCounters())
        LongArray(4) { data.getLong(it).also { value -> require(value >= 0) } }
    }.getOrNull()

    fun reset(): Boolean {
        previous = read() ?: return false
        sinceTick = SystemClock.elapsedRealtime()
        totals.fill(0)
        peak = 0
        weighted = 0.0
        duration = 0
        lastTick = 0
        since = System.currentTimeMillis()
        dirty = true
        publish()
        save()
        return true
    }

    fun progress(rate: Long, tick: Long) {
        if (tick < sinceTick) return
        val interval = tick - lastTick
        // Time-weighted active samples only. Never integrate idle or suspended intervals.
        if (rate > 0 && lastTick > 0 && interval in 1L..2000L) {
            duration += interval
            weighted += rate.toDouble() * interval
            dirty = true
        }
        lastTick = if (rate > 0) tick else 0
        if (rate > peak) { peak = rate; dirty = true }
        if (tick - lastSave >= 10000) flush()
        else if (observer != null && tick - lastDisplay >= 1000) publish()
    }

    fun flush() {
        if (!::prefs.isInitialized) return
        publish()
        save()
    }

    private fun save() {
        lastSave = SystemClock.elapsedRealtime()
        if (!dirty) return
        val edit = prefs.edit().putLong("since", since).putLong("peak", peak)
            .putLong("duration", duration).putString("weighted", weighted.toString())
        keys.forEachIndexed { i, key -> edit.putLong(key, totals[i]) }
        edit.apply()
        dirty = false
    }

    fun publish() {
        val values = read() ?: return
        keys.indices.forEach { i ->
            val delta = if (values[i] < previous[i]) values[i] else values[i] - previous[i]
            totals[i] += delta
            if (delta > 0) dirty = true
        }
        previous = values
        lastDisplay = SystemClock.elapsedRealtime()
        observer?.let { send ->
            val data = JSONObject().put("since", since).put("peak", peak)
            if (duration > 0) data.put("average", weighted / duration)
            keys.forEachIndexed { i, key -> data.put(key, totals[i]) }
            runCatching { send(data) }
        }
    }
}
