package com.fluxlink.downloader

import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.util.Log
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors

class LegacyDownloadProvider : FileProvider()

/** Publishes completed files, journaling the destination before copying any payload. */
object FileExport {
    private val worker = Executors.newSingleThreadExecutor()
    private fun prefs(ctx: Context) = ctx.getSharedPreferences("download-destinations", Context.MODE_PRIVATE)

    fun destination(ctx: Context): String = prefs(ctx).getString("tree", null)
        ?.let { Uri.parse(it).let(DocumentsContract::getTreeDocumentId).substringAfterLast(':') }
        ?: "Downloads / FluxLink"

    fun select(ctx: Context, uri: Uri?) {
        val settings = prefs(ctx)
        val old = settings.getString("tree", null)?.let(Uri::parse)
        if (uri != null) {
            ctx.contentResolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
        }
        check(settings.edit().putString("tree", uri?.toString()).commit())
        // Older completed exports need their original grants for Open and Delete.
        // Keep grants while an export journal references the tree.
        if (old != null && old != uri && settings.all.values.none { it is String && it.contains(old.toString()) }) {
            runCatching {
                ctx.contentResolver.releasePersistableUriPermission(old, Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
            }
        }
    }

    fun enqueue(ctx: Context, id: String, source: File, callback: (Boolean) -> Unit = {}) {
        worker.execute {
            val success = runCatching { publish(ctx, id, source) }.getOrElse {
                Log.w("FluxLink", "Download export deferred (${it.javaClass.simpleName})")
                false
            }
            callback(success)
        }
    }

    private fun record(ctx: Context, id: String) = prefs(ctx).getString("job:$id", null)?.let(::JSONObject)
    private fun save(ctx: Context, id: String, record: JSONObject?) {
        check(prefs(ctx).edit().putString("job:$id", record?.toString()).commit())
    }

    private fun publish(ctx: Context, id: String, source: File): Boolean {
        val resolver = ctx.contentResolver
        var entry = record(ctx, id)
        if (entry?.optString("phase") == "done") {
            if (source.isFile) source.delete()
            return true
        }
        if (!source.isFile) return false
        val root = Engine.downloadDir().canonicalFile.toPath()
        if (!source.canonicalFile.toPath().startsWith(root)) return false
        if (entry?.optString("phase") == "copying") {
            if (!discard(ctx, entry)) return false
            save(ctx, id, null)
            entry = null
        }
        if (entry == null) {
            val tree = prefs(ctx).getString("tree", null)?.let(Uri::parse)
            val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(source.extension.lowercase()) ?: "application/octet-stream"
            val openMime = Notifications.safeOpenMime(source)
            val target = when {
                tree != null -> {
                    val parent = DocumentsContract.buildDocumentUriUsingTree(tree, DocumentsContract.getTreeDocumentId(tree))
                    DocumentsContract.createDocument(resolver, parent, mime, source.name)
                }
                Build.VERSION.SDK_INT >= 29 -> resolver.insert(
                    MediaStore.Downloads.EXTERNAL_CONTENT_URI,
                    ContentValues().apply {
                        put(MediaStore.MediaColumns.DISPLAY_NAME, source.name)
                        put(MediaStore.MediaColumns.MIME_TYPE, mime)
                        put(MediaStore.MediaColumns.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/FluxLink")
                        put(MediaStore.MediaColumns.IS_PENDING, 1)
                    },
                )
                else -> legacyTarget(ctx, source)
            } ?: return false
            entry = JSONObject().put("uri", target.toString()).put("tree", tree?.toString().orEmpty())
                .put("media", tree == null && Build.VERSION.SDK_INT >= 29)
                .put("openMime", openMime.orEmpty()).put("phase", "copying")
            try {
                save(ctx, id, entry)
            } catch (e: Exception) {
                discard(ctx, entry)
                throw e
            }
        }
        val target = Uri.parse(entry.getString("uri"))
        if (entry.getString("phase") == "copying") {
            try {
                val fd = resolver.openFileDescriptor(target, "w") ?: throw IOException("Destination unavailable")
                android.os.ParcelFileDescriptor.AutoCloseOutputStream(fd).use { out ->
                    val count = source.inputStream().use { it.copyTo(out) }
                    if (count != source.length()) throw IOException("Incomplete export")
                    // Some cloud document providers return a pipe rather than a local file.
                    if (fd.statSize >= 0) out.fd.sync()
                }
                entry.put("phase", "ready")
                save(ctx, id, entry)
            } catch (e: Exception) {
                if (discard(ctx, entry)) save(ctx, id, null)
                throw e
            }
        }
        if (entry.getBoolean("media")) {
            val updated = resolver.update(target, ContentValues().apply {
                put(MediaStore.MediaColumns.IS_PENDING, 0)
            }, null, null)
            if (updated != 1) return false
        }
        entry.put("phase", "done")
        save(ctx, id, entry)
        source.delete()
        return true
    }

    @Suppress("DEPRECATION")
    private fun legacyTarget(ctx: Context, source: File): Uri? {
        val folder = File(Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS), "FluxLink")
        if ((!folder.isDirectory && !folder.mkdirs()) || folder.canonicalFile != folder.absoluteFile) return null
        for (suffix in 0..999) {
            val name = if (suffix == 0) source.name else {
                val ext = source.extension.takeIf { it.isNotEmpty() }?.let { ".$it" }.orEmpty()
                "${source.nameWithoutExtension} ($suffix)$ext"
            }
            val file = File(folder, name)
            if (file.createNewFile()) {
                return FileProvider.getUriForFile(ctx, "${ctx.packageName}.legacy-downloads", file)
            }
        }
        return null
    }

    private fun discard(ctx: Context, entry: JSONObject): Boolean = runCatching {
        val uri = Uri.parse(entry.getString("uri"))
        if (entry.optString("tree").isNotEmpty()) DocumentsContract.deleteDocument(ctx.contentResolver, uri)
        else ctx.contentResolver.delete(uri, null, null) > 0
    }.getOrDefault(false)

    fun delete(ctx: Context, id: String) {
        worker.execute {
            val entry = record(ctx, id) ?: return@execute
            if (discard(ctx, entry)) save(ctx, id, null)
            else Log.w("FluxLink", "Published download could not be deleted")
        }
    }

    fun openIntent(ctx: Context, id: String): Intent? {
        val entry = record(ctx, id)?.takeIf { it.optString("phase") == "done" } ?: return null
        val mime = entry.optString("openMime").takeIf { it.isNotEmpty() } ?: return null
        val uri = Uri.parse(entry.getString("uri"))
        return Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}
