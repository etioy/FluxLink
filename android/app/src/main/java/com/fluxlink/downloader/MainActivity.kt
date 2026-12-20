package com.fluxlink.downloader

import admmobile.Admmobile
import android.Manifest
import android.annotation.SuppressLint
import android.app.DownloadManager
import android.content.ActivityNotFoundException
import android.content.ClipboardManager
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.Gravity
import android.view.ViewGroup.LayoutParams.MATCH_PARENT
import android.webkit.RenderProcessGoneDetail
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebMessage
import android.webkit.WebMessagePort
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.TextView
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import java.io.File
import org.json.JSONException
import org.json.JSONObject

/**
 * A full-screen WebView hosting the Svelte interface from the embedded Go
 * engine on a private loopback port.
 */
class MainActivity : ComponentActivity() {
    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) NetworkMonitor.refreshObservation()
    }

    private lateinit var web: WebView
    private lateinit var apiOrigin: String
    private var nativePort: WebMessagePort? = null
    private var exitPending = false
    private var fileCallback: ValueCallback<Array<Uri>>? = null

    private val pickFile = registerForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        fileCallback?.onReceiveValue(uri?.let { arrayOf(it) })
        fileCallback = null
    }
    private val askPermissions = registerForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { Engine.retryExports() }
    private val pickDestination = registerForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri ->
        if (uri != null) changeDestination(uri)
    }

    private fun changeDestination(uri: Uri?) {
        try {
            FileExport.select(this, uri)
            Engine.retryExports()
            nativePort?.postMessage(WebMessage(JSONObject().put("destination", FileExport.destination(this)).toString()))
        } catch (_: Exception) {
            Toast.makeText(this, R.string.export_failed, Toast.LENGTH_SHORT).show()
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)

        val url = try {
            Engine.start(this)
        } catch (e: Exception) {
            showFatal(e)
            return
        }
        val parsed = Uri.parse(url)
        apiOrigin = "${parsed.scheme}://${parsed.host}:${parsed.port}"
        val token = parsed.fragment?.removePrefix("token=")
        if (parsed.scheme != "http" || parsed.host != "127.0.0.1" || parsed.port !in 1..65535 ||
            token == null || !token.matches(Regex("[0-9a-f]{64}"))
        ) {
            showFatal(IllegalStateException("Invalid local engine address or capability"))
            return
        }

        web = WebView(this)
        val root = FrameLayout(this).apply { addView(web, FrameLayout.LayoutParams(MATCH_PARENT, MATCH_PARENT)) }
        setContentView(root)
        configureWebView(token)

        // Keep the whole viewport inside the safe area, including the first paint.
        ViewCompat.setOnApplyWindowInsetsListener(root) { v, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout())
            val ime = insets.getInsets(WindowInsetsCompat.Type.ime()).bottom
            v.setPadding(bars.left, bars.top, bars.right, maxOf(ime, bars.bottom))
            WindowInsetsCompat.CONSUMED
        }
        ViewCompat.requestApplyInsets(root)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                // Let the UI close dialogs/drawers first; otherwise keep running in the background.
                web.evaluateJavascript("window.__admBack ? window.__admBack() : false") { handled ->
                    if (handled != "true") moveTaskToBack(true)
                }
            }
        })

        requestRuntimePermissions()
        web.loadUrl("$apiOrigin/")
        handleShare(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleShare(intent)
    }

    override fun onStop() {
        TransferStats.flush()
        super.onStop()
    }

    override fun onDestroy() {
        closeNativePort()
        if (::web.isInitialized) web.destroy()
        super.onDestroy()
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun configureWebView(token: String) {
        web.setBackgroundColor(Color.TRANSPARENT)
        with(web.settings) {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            useWideViewPort = true
            loadWithOverviewMode = false
            setSupportZoom(false)
        }
        web.webViewClient = object : WebViewClient() {
            override fun onPageStarted(view: WebView, url: String, favicon: android.graphics.Bitmap?) {
                closeNativePort()
            }

            override fun onPageFinished(view: WebView, url: String) {
                if (url == "$apiOrigin/" && view.url == url && nativePort == null) connectNativePort(view, token)
            }

            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                if (!request.isForMainFrame) return true
                val origin = "${request.url.scheme}://${request.url.host}:${request.url.port}"
                if (origin == apiOrigin) return request.url.toString() != "$apiOrigin/"
                if (!request.hasGesture() || request.url.scheme !in listOf("http", "https")) return true
                // Anything else (e.g. a link in the UI) opens in the browser.
                try {
                    startActivity(Intent(Intent.ACTION_VIEW, request.url))
                } catch (_: ActivityNotFoundException) {
                }
                return true
            }

            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                closeNativePort()
                recreate() // the engine keeps running; just rebuild the UI
                return true
            }
        }

        web.webChromeClient = object : WebChromeClient() {
            // "Import file" in the batch dialog uses <input type=file>.
            override fun onShowFileChooser(
                view: WebView,
                callback: ValueCallback<Array<Uri>>,
                params: FileChooserParams,
            ): Boolean {
                if (view.url != "$apiOrigin/" || nativePort == null) return false
                fileCallback?.onReceiveValue(null)
                fileCallback = callback
                return try {
                    // Keep the batch dialog's multi-format picker and narrow TXT imports.
                    pickFile.launch(if (params.acceptTypes.singleOrNull() == "text/plain") "text/plain" else "*/*")
                    true
                } catch (_: ActivityNotFoundException) {
                    fileCallback = null
                    false
                }
            }
        }
    }

    /** "Share → FluxLink": hand the shared text to the engine, which extracts links. */
    private fun handleShare(intent: Intent?) {
        if (intent?.action != Intent.ACTION_SEND) return
        intent.getStringExtra(Intent.EXTRA_TEXT)?.let { Admmobile.openURLs(it) }
        intent.action = null // don't re-handle on recreation
    }

    private fun requestRuntimePermissions() {
        val wanted = buildList {
            if (Build.VERSION.SDK_INT >= 33) add(Manifest.permission.POST_NOTIFICATIONS)
            if (Build.VERSION.SDK_INT <= 28) add(Manifest.permission.WRITE_EXTERNAL_STORAGE)
        }.filter { ContextCompat.checkSelfPermission(this, it) != PackageManager.PERMISSION_GRANTED }
        if (wanted.isNotEmpty()) askPermissions.launch(wanted.toTypedArray())
    }

    private fun showFatal(e: Exception) {
        setContentView(TextView(this).apply {
            text = getString(R.string.engine_failed, e.message ?: e.toString())
            gravity = Gravity.CENTER
            setPadding(48, 48, 48, 48)
        })
    }

    private fun closeNativePort() {
        TransferStats.observer = null
        val port = nativePort
        nativePort = null
        port?.close()
    }

    private fun requestExit(port: WebMessagePort, choice: String?) {
        if (exitPending || isFinishing || isDestroyed) return
        fun current() = nativePort === port && !isFinishing && !isDestroyed && web.url == "$apiOrigin/"
        fun reply(result: String) {
            if (current()) port.postMessage(WebMessage(JSONObject().put("exitResult", result).toString()))
        }
        if (!web.hasWindowFocus()) return reply("failed")
        fun busy() = Admmobile.activeCount() > 0L || Admmobile.hasQueued()
        when (choice) {
            "check" -> if (busy()) reply("confirm") else finish()
            "background" -> {
                if (!busy()) return finish()
                if (DownloadService.instance == null) DownloadService.ensureRunning(applicationContext)
                exitPending = true
                val deadline = android.os.SystemClock.elapsedRealtime() + 3000
                fun background() {
                    if (current() && web.hasWindowFocus() && busy() && DownloadService.instance == null &&
                        android.os.SystemClock.elapsedRealtime() < deadline) {
                        web.postDelayed({ background() }, 100)
                        return
                    }
                    exitPending = false
                    if (!current()) return
                    if (!web.hasWindowFocus()) return reply("failed")
                    if (!busy()) return finish()
                    if (DownloadService.instance == null) return reply("failed")
                    reply("background")
                    if (!moveTaskToBack(true)) finish()
                }
                background()
            }
            "pause" -> {
                exitPending = true
                Thread({
                    val saved = runCatching { Admmobile.pauseForExit() }.getOrDefault(false)
                    runOnUiThread {
                        exitPending = false
                        if (current()) {
                            if (saved && !busy() && web.hasWindowFocus()) finish()
                            else reply("failed")
                        }
                    }
                }, "FluxLink-PauseExit").start()
            }
        }
    }

    private fun connectNativePort(view: WebView, token: String) {
        val (local, remote) = view.createWebMessageChannel()
        val bridge = Bridge()
        nativePort = local
        local.setWebMessageCallback(object : WebMessagePort.WebMessageCallback() {
            override fun onMessage(port: WebMessagePort, message: WebMessage) {
                if (nativePort !== port || view.url != "$apiOrigin/") return
                val payload = message.data ?: return
                // Category assignments can exceed the command limit. Keep that exception isolated.
                if (payload.startsWith("categories:")) {
                    val saved = saveCategories(payload.removePrefix("categories:"))
                    port.postMessage(WebMessage(JSONObject().put("categoriesSaved", saved).toString()))
                    return
                }
                if (payload.length > 1024) return
                val request = try { JSONObject(payload) } catch (_: JSONException) { return }
                val id = request.opt("value") as? String
                when (request.optString("action")) {
                    "exitApp" -> requestExit(port, id)
                    "inspectFile", "openExisting" -> {
                        val name = request.opt("name") as? String ?: return
                        if (id == null || id.length > 32 || name.length > 255) return
                        val match = if (request.optString("action") == "openExisting")
                            request.opt("match") as? String ?: return else null
                        FileExport.inspect(applicationContext, name, match, request.optString("leaf", "")) { result, intent ->
                            runOnUiThread {
                                if (nativePort === port && view.url == "$apiOrigin/") {
                                    if (intent != null) {
                                        try { startActivity(Intent.createChooser(intent, null)) }
                                        catch (_: Exception) { result.put("error", "No application could open the file.") }
                                    }
                                    port.postMessage(WebMessage(result.put("inspection", id).toString()))
                                }
                            }
                        }
                    }
                    "renameCompleted" -> {
                        val name = request.opt("name") as? String ?: return
                        val previous = request.opt("previous") as? String ?: return
                        val ticket = request.opt("ticket") as? String ?: return
                        if (ticket.length !in 1..20) return
                        if (id == null || !id.matches(Regex("[0-9a-f]{16}")) || !view.hasWindowFocus()) return
                        FileExport.renameCompleted(applicationContext, id, previous, name) { error ->
                            runOnUiThread {
                                if (nativePort === port && view.url == "$apiOrigin/") {
                                    val result = JSONObject().put("renamed", ticket).put("ok", error == null)
                                    if (error != null) result.put("error", error)
                                    port.postMessage(WebMessage(result.toString()))
                                }
                            }
                        }
                    }
                    "openFile" -> if (id != null) bridge.openFile(id)
                    "exportFile" -> if (id != null) bridge.exportFile(id)
                    "chooseDestination" -> (request.opt("value") as? Boolean)?.let(bridge::chooseDestination)
                    "libraryOrder" -> if (id != null && id.matches(Regex("(queue|name|size|added|completed|progress|status):(asc|desc):(day|flat)"))) {
                        getPreferences(MODE_PRIVATE).edit().putString("libraryOrder", id).apply()
                    }
                    "watchStatistics" -> {
                        if (request.opt("value") == true) {
                            TransferStats.observer = { stats ->
                                if (nativePort === port && view.url == "$apiOrigin/") {
                                    port.postMessage(WebMessage(JSONObject().put("statistics", stats).toString()))
                                }
                            }
                            TransferStats.publish()
                        } else TransferStats.observer = null
                    }
                    "resetStatistics" -> {
                        val reset = view.hasWindowFocus() && TransferStats.reset()
                        port.postMessage(WebMessage(JSONObject().put("statisticsReset", reset).toString()))
                    }
                    "displayPreferences" -> {
                        val saved = id != null && saveDisplayPreferences(id)
                        port.postMessage(WebMessage(JSONObject().put("displaySaved", saved).toString()))
                    }
                    "showDownloads" -> bridge.showDownloads(id)
                    "shareFile" -> if (id != null && id.matches(Regex("[0-9a-f]{16}")) && view.hasWindowFocus()) {
                        bridge.shareFile(id) { nativePort === port && view.url == "$apiOrigin/" && view.hasWindowFocus() }
                    }
                    "pasteUrl" -> if (id != null) {
                        val text = if (view.hasWindowFocus()) clipboardUrl() else null
                        port.postMessage(WebMessage(JSONObject().put("pasteId", id)
                            .put("url", text ?: JSONObject.NULL).toString()))
                    }
                }
            }
        })
        // Android transfers the peer only to the main frame at this exact origin.
        val hello = JSONObject().put("kind", "fluxlink-native").put("token", token)
            .put("order", getPreferences(MODE_PRIVATE).getString("libraryOrder", ""))
            .put("display", getPreferences(MODE_PRIVATE).getString("display.v1", null))
            .put("categories", getPreferences(MODE_PRIVATE).getString("categories.v1", null))
            .put("destination", FileExport.destination(this))
        view.postWebMessage(WebMessage(hello.toString(), arrayOf(remote)), Uri.parse(apiOrigin))
    }

    private fun saveDisplayPreferences(value: String): Boolean {
        val data = try { JSONObject(value) } catch (_: JSONException) { return false }
        val options = mapOf(
            "theme" to setOf("system", "light", "dark", "amoled"),
            "accent" to setOf("purple", "blue", "green", "teal", "orange", "pink", "red"),
            "layout" to setOf("Compact", "Comfortable", "Detailed"),
            "unit" to setOf("MB/s", "MiB/s", "Mbps"),
            "start" to setOf("Downloads", "Dashboard")
        )
        val flags = setOf("animations", "swipe", "icons", "networks", "shares", "eta", "sizes", "connections")
        for (key in data.keys()) {
            val item = data.opt(key)
            if (key in flags) {
                if (item !is Boolean) return false
            } else if (item !is String || options[key]?.contains(item) != true) return false
        }
        if (!options.keys.all { data.has(it) } || !data.has("swipe") || !data.has("animations")) return false
        getPreferences(MODE_PRIVATE).edit().putString("display.v1", data.toString()).apply()
        return true
    }

    private fun saveCategories(value: String): Boolean {
        if (value.length > 512 * 1024) return false
        try {
            val data = JSONObject(value)
            val names = data.getJSONArray("names")
            val assignments = data.getJSONArray("assigned")
            val allowed = mutableSetOf("Videos", "Audio", "Documents", "Archives", "Apps", "Other")
            // An initial migration may contain more than four legacy categories.
            val prefs = getPreferences(MODE_PRIVATE)
            val previous = prefs.getString("categories.v1", null)
            if (names.length() > 4 && previous != null &&
                names.length() > JSONObject(previous).getJSONArray("names").length()) return false
            for (i in 0 until names.length()) {
                val name = names.opt(i) as? String ?: return false
                if (name.length !in 1..64 || name.any { it.code < 32 } || !allowed.add(name)) return false
            }
            val jobId = Regex("[0-9a-f]{16}")
            for (i in 0 until assignments.length()) {
                val pair = assignments.getJSONArray(i)
                if (pair.length() != 2 || !jobId.matches(pair.optString(0)) ||
                    pair.optString(1) !in allowed) return false
            }
            val clean = JSONObject().put("names", names).put("assigned", assignments)
            clean.put("automatic",data.optBoolean("automatic",true)).put("subfolders",data.optBoolean("subfolders",false))
            for (key in listOf("rules","folders")) {
                val pairs = data.optJSONArray(key) ?: continue
                if (pairs.length() > allowed.size) return false
                for (i in 0 until pairs.length()) {
                    val pair = pairs.getJSONArray(i)
                    val rule = pair.opt(1) as? String ?: return false
                    if (pair.length() != 2 || pair.optString(0) !in allowed) return false
                    if (key == "folders") {
                        if (!Destination.validLeaf(rule)) return false
                    } else if (rule.length > 160 || !Regex("[a-z0-9]{1,16}(,[a-z0-9]{1,16})*").matches(rule)) return false
                }
                clean.put(key,pairs)
            }
            prefs.edit().putString("categories.v1", clean.toString()).apply()
            return true
        } catch (_: JSONException) {
            return false
        }
    }

    private fun clipboardUrl(): String? {
        val clipboard = getSystemService(ClipboardManager::class.java) ?: return null
        val clip = clipboard.primaryClip ?: return null
        if (clip.itemCount != 1) return null
        val item = clip.getItemAt(0).text ?: return null
        if (item.length > 32768) return null
        val text = item.toString().trim()
        if (text.any { it.isWhitespace() || it.isISOControl() }) return null
        val uri = Uri.parse(text)
        return text.takeIf {
            uri.scheme.orEmpty().lowercase() in setOf("http", "https", "ftp", "ftps", "sftp") &&
                !uri.host.isNullOrEmpty() && uri.userInfo == null
        }
    }

    private inner class Bridge {
        fun openFile(id: String) {
            val path = Admmobile.completedPath(id)
            if (path.isEmpty()) return
            runOnUiThread {
                val intent = FileExport.openIntent(this@MainActivity, id)
                    ?: Notifications.openFileIntent(this@MainActivity, File(path))
                if (intent == null) {
                    Toast.makeText(this@MainActivity, R.string.no_app_to_open, Toast.LENGTH_SHORT).show()
                    return@runOnUiThread
                }
                try {
                    startActivity(Intent.createChooser(intent, null))
                } catch (_: ActivityNotFoundException) {
                    Toast.makeText(this@MainActivity, R.string.no_app_to_open, Toast.LENGTH_SHORT).show()
                } catch (_: SecurityException) {
                    Toast.makeText(this@MainActivity, R.string.no_app_to_open, Toast.LENGTH_SHORT).show()
                }
            }
        }

        fun exportFile(id: String) {
            val path = Admmobile.completedPath(id)
            if (path.isEmpty()) return
            FileExport.enqueue(this@MainActivity, id, File(path)) { ok ->
                runOnUiThread {
                    Toast.makeText(this@MainActivity, if (ok) R.string.export_complete else R.string.export_failed, Toast.LENGTH_SHORT).show()
                }
            }
        }

        fun chooseDestination(useDefault: Boolean) {
            runOnUiThread {
                if (useDefault) changeDestination(null)
                else try {
                    pickDestination.launch(null)
                } catch (_: ActivityNotFoundException) {
                    Toast.makeText(this@MainActivity, R.string.export_failed, Toast.LENGTH_SHORT).show()
                }
            }
        }

        private var preparingShare = false

        fun shareFile(id: String, current: () -> Boolean) {
            if (preparingShare) return
            preparingShare = true
            FileExport.prepareShare(applicationContext, id) { send ->
                runOnUiThread {
                    preparingShare = false
                    if (isFinishing || isDestroyed || !current()) return@runOnUiThread
                    if (send == null || Admmobile.completedPath(id).isEmpty()) {
                        Toast.makeText(this@MainActivity,
                            "Cannot share this file. Check its type, export status and folder access.", Toast.LENGTH_LONG).show()
                        return@runOnUiThread
                    }
                    try {
                        startActivity(Intent.createChooser(send, null))
                    } catch (_: ActivityNotFoundException) {
                        Toast.makeText(this@MainActivity, "No sharing app available.", Toast.LENGTH_SHORT).show()
                    } catch (_: SecurityException) {
                        Toast.makeText(this@MainActivity, "File access is unavailable.", Toast.LENGTH_SHORT).show()
                    }
                }
            }
        }

        fun showDownloads(id: String?) {
            runOnUiThread {
                if (id != null && id.matches(Regex("[0-9a-f]{16}"))) {
                    try {
                        startActivity(FileExport.folderIntent(this@MainActivity, id))
                        return@runOnUiThread
                    } catch (_: Exception) {
                        // Directory intents are optional on Android file managers.
                    }
                }
                try {
                    startActivity(Intent(DownloadManager.ACTION_VIEW_DOWNLOADS))
                } catch (_: Exception) {
                    Toast.makeText(this@MainActivity, "No Downloads app available.", Toast.LENGTH_SHORT).show()
                }
            }
        }
    }
}
