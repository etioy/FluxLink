package com.fluxlink.downloader

import admmobile.Admmobile
import admmobile.Listener
import android.content.Context
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.io.File
import java.security.KeyStore
import java.security.SecureRandom
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.spec.GCMParameterSpec
import android.util.Base64
import android.util.Log
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONTokener
import org.json.JSONObject

/**
 * Owns the Go engine (compiled from ../mobile with gomobile). It lives as
 * long as the process; the UI and the foreground service both attach to it.
 */
object Engine : Listener {
    @Volatile
    private var url: String? = null
    private lateinit var app: Context
    private val main = Handler(Looper.getMainLooper())

    /** App-scoped download storage; export is explicit through Android providers. */
    fun downloadDir(): File =
        File(app.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: File(app.filesDir, "downloads"), "FluxLink")

    /** Starts the engine (once) and returns the URL the WebView should load. */
    @Synchronized
    fun start(context: Context): String {
        url?.let { return it }
        app = context.applicationContext
        val dataDir = File(app.filesDir, "engine")
        NetworkMonitor.start(app)
        check(NetworkMonitor.awaitReady()) { "Android network snapshot could not be initialized" }
        val u = Admmobile.start(dataDir.absolutePath, downloadDir().absolutePath, stateKey())
        TransferStats.start(app)
        Admmobile.setListener(this)
        url = u
        retryExports()
        return u
    }

    fun retryExports() {
        val ids = try {
            exportIds(Admmobile.completedIDs())
        } catch (_: JSONException) {
            // Leave the optional export queue and staged files untouched.
            Log.e("FluxLink", "Invalid completed-download export queue")
            return
        }
        for (id in ids) {
            val path = Admmobile.completedPath(id)
            if (path.isNotEmpty()) FileExport.enqueue(app, id, File(path))
        }
    }

    private fun exportIds(payload: String?): List<String> {
        if (payload.isNullOrBlank()) return emptyList()
        val tokens = JSONTokener(payload)
        val value = tokens.nextValue()
        if (tokens.nextClean() != '\u0000') throw JSONException("Invalid export queue")
        if (value === JSONObject.NULL) return emptyList() // Legacy Go nil slice.
        if (value !is JSONArray) throw JSONException("Expected an export queue array")
        return List(value.length()) { index ->
            (value.get(index) as? String)?.takeIf { it.isNotBlank() }
                ?: throw JSONException("Invalid completed-download ID")
        }
    }

    private fun stateKey(): String {
        val alias = "fluxlink-state-wrap"
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        val prefs = app.getSharedPreferences("engine-secrets", Context.MODE_PRIVATE)
        val stateFile = File(app.filesDir, "engine/state.json")
        val stored = prefs.getString("state-key", null)
        val hasState = stateFile.isFile && stateFile.length() > 0
        fun fail(message: String): Nothing = throw IllegalStateException(message)

        if (stored == null && hasState) {
            fail("encrypted state key is missing; existing state was preserved")
        }

        if (stored == null) {
            // Fresh install: create the wrapping key and a random 256-bit state key.
            if (ks.containsAlias(alias)) ks.deleteEntry(alias)
            val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
            gen.init(
                KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    .setUserAuthenticationRequired(false)
                    .build(),
            )
            gen.generateKey()
            val raw = ByteArray(32).also { SecureRandom().nextBytes(it) }
            val c = Cipher.getInstance("AES/GCM/NoPadding")
            c.init(Cipher.ENCRYPT_MODE, ks.getKey(alias, null))
            val packed = c.iv + c.doFinal(raw)
            prefs.edit().putString("state-key", Base64.encodeToString(packed, Base64.NO_WRAP)).apply()
            return Base64.encodeToString(raw, Base64.NO_WRAP or Base64.NO_PADDING)
        }

        val raw = try {
            if (!ks.containsAlias(alias)) fail("state wrapping key is missing; existing state was preserved")
            val packed = Base64.decode(stored, Base64.NO_WRAP)
            if (packed.size < 12 + 16) fail("stored state key is corrupted; existing state was preserved")
            val c = Cipher.getInstance("AES/GCM/NoPadding")
            c.init(Cipher.DECRYPT_MODE, ks.getKey(alias, null), GCMParameterSpec(128, packed.copyOfRange(0, 12)))
            c.doFinal(packed.copyOfRange(12, packed.size))
        } catch (e: Exception) {
            if (!hasState) {
                runCatching { if (ks.containsAlias(alias)) ks.deleteEntry(alias) }
                prefs.edit().remove("state-key").apply()
                return stateKey()
            }
            fail("state encryption key cannot be unwrapped; existing state was preserved")
        }
        if (raw.size != 32) fail("stored state key has invalid length; existing state was preserved")
        // Go uses RawStdEncoding, so the capability must not contain '=' padding.
        return Base64.encodeToString(raw, Base64.NO_WRAP or Base64.NO_PADDING)
    }

    // ---- callbacks from Go (arbitrary threads) ----

    override fun onActiveChanged(active: Long) {
        main.post {
            val running = Admmobile.activeCount() > 0
            TransferStats.flush()
            NetworkMonitor.setTransferActive(running)
            if (running) DownloadService.ensureRunning(app) else DownloadService.instance?.stopWhenIdle()
        }
    }

    override fun onProgress(active: Long, bytesPerSec: Long, downloaded: Long, total: Long, elapsedSeconds: Long) {
        val tick = android.os.SystemClock.elapsedRealtime()
        main.post {
            DownloadService.instance?.showProgress(active, bytesPerSec, downloaded, total, elapsedSeconds)
            TransferStats.progress(bytesPerSec, tick)
        }
    }

    override fun onMultiLinkChanged(enabled: Boolean) = Unit

    override fun onNetworkPolicyChanged(enabled: Boolean, cellularConsent: Boolean) {
        main.post { NetworkMonitor.setNetworkPolicy(enabled, cellularConsent) }
    }

    override fun onDownloadComplete(id: String, filename: String, path: String, inBatch: Boolean, elapsedSeconds: Long) {
        main.post { TransferStats.flush() }
        val file = File(path)
        FileExport.enqueue(app, id, file) { published ->
            if (!inBatch) Notifications.showComplete(app, filename, file, id, published, elapsedSeconds)
        }
    }

    override fun onDeleteExport(id: String) = FileExport.delete(app, id)
}
