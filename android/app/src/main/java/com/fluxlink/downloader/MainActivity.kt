package com.fluxlink.downloader

import admmobile.Admmobile
import android.Manifest
import android.annotation.SuppressLint
import android.app.DownloadManager
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.Gravity
import android.view.ViewGroup.LayoutParams.MATCH_PARENT
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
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
    @Volatile private var trustedDocument = false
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
            if (::web.isInitialized) web.evaluateJavascript("window.dispatchEvent(new Event('destinationchange'))", null)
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

        web = WebView(this)
        val root = FrameLayout(this).apply { addView(web, FrameLayout.LayoutParams(MATCH_PARENT, MATCH_PARENT)) }
        setContentView(root)
        configureWebView()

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
        web.loadUrl(url)
        handleShare(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleShare(intent)
    }

    override fun onDestroy() {
        trustedDocument = false
        if (::web.isInitialized) web.destroy()
        super.onDestroy()
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun configureWebView() {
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
        web.addJavascriptInterface(Bridge(), "FluxLinkAndroid")

        web.webViewClient = object : WebViewClient() {
            override fun onPageStarted(view: WebView, url: String, favicon: android.graphics.Bitmap?) {
                val uri = Uri.parse(url)
                trustedDocument = "${uri.scheme}://${uri.host}:${uri.port}" == apiOrigin
            }

            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                if (!request.isForMainFrame) return true
                val origin = "${request.url.scheme}://${request.url.host}:${request.url.port}"
                if (origin == apiOrigin) return false
                // Anything else (e.g. a link in the UI) opens in the browser.
                try {
                    startActivity(Intent(Intent.ACTION_VIEW, request.url))
                } catch (_: ActivityNotFoundException) {
                }
                return true
            }

            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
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
                fileCallback?.onReceiveValue(null)
                fileCallback = callback
                return try {
                    pickFile.launch("*/*")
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

    /** Native helpers the UI calls through window.FluxLinkAndroid. */
    inner class Bridge {
        // The loopback document sets frame-src/frame-ancestors to none.
        // WebView only invokes onPageStarted for the main document.
        private fun trustedMainFrame(): Boolean = trustedDocument

        @JavascriptInterface
        fun openFile(id: String) {
            if (!trustedMainFrame()) return
            val path = Admmobile.completedPath(id)
            if (path.isEmpty()) return
            runOnUiThread {
                if (!trustedMainFrame()) return@runOnUiThread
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

        @JavascriptInterface
        fun exportFile(id: String) {
            if (!trustedMainFrame()) return
            val path = Admmobile.completedPath(id)
            if (path.isEmpty()) return
            FileExport.enqueue(this@MainActivity, id, File(path)) { ok ->
                runOnUiThread {
                    Toast.makeText(this@MainActivity, if (ok) R.string.export_complete else R.string.export_failed, Toast.LENGTH_SHORT).show()
                }
            }
        }

        @JavascriptInterface
        fun destination(): String =
            if (trustedMainFrame()) FileExport.destination(this@MainActivity) else ""

        @JavascriptInterface
        fun chooseDestination(useDefault: Boolean) {
            if (!trustedMainFrame()) return
            runOnUiThread {
                if (!trustedMainFrame()) return@runOnUiThread
                if (useDefault) changeDestination(null)
                else try {
                    pickDestination.launch(null)
                } catch (_: ActivityNotFoundException) {
                    Toast.makeText(this@MainActivity, R.string.export_failed, Toast.LENGTH_SHORT).show()
                }
            }
        }

        @JavascriptInterface
        fun showDownloads() {
            if (!trustedMainFrame()) return
            runOnUiThread {
                try {
                    startActivity(Intent(DownloadManager.ACTION_VIEW_DOWNLOADS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                } catch (_: ActivityNotFoundException) {
                }
            }
        }
    }
}
