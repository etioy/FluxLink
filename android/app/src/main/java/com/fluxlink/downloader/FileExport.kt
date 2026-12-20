package com.fluxlink.downloader

import admmobile.Admmobile
import android.content.ClipData
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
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
        if (old != null && old != uri && settings.all.values.none { it is String &&
                (it.contains(old.toString()) || it.contains(old.toString().replace("/", "\\/"))) }) {
            runCatching {
                ctx.contentResolver.releasePersistableUriPermission(old, Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
            }
        }
    }

    private fun selected(ctx: Context) = Destination(ctx, prefs(ctx).getString("tree", null)?.let(Uri::parse))
    private val inspector = Executors.newSingleThreadExecutor()

    fun inspect(ctx: Context, name: String, open: String?, leaf: String, reply: (JSONObject, Intent?) -> Unit) {
        inspector.execute {
            try {
                val base = selected(ctx)
                val folder = if (leaf.isEmpty()) base else Destination(ctx,base.tree,leaf)
                if (open == null) {
                    val result = folder.inspect(name).put("base",base.key)
                    if (leaf.isNotEmpty()) {
                        // Resolve the existing opaque proof even after settings changes or restart.
                        val route = describe(folder).toString()
                        val key = "folder:${folder.key}"
                        if (prefs(ctx).getString(key,null) != route)
                            check(prefs(ctx).edit().putString(key,route).commit())
                    }
                    reply(result, null)
                }
                else reply(JSONObject(), folder.open(name, open))
            } catch (_: Exception) {
                reply(JSONObject().put("error", if (open == null)
                    "Cannot inspect the download folder. Check access or select it again in Settings."
                else "Cannot safely open this file. Check its type and folder access."), null)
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
        if (entry?.has("rename") == true) entry = recoverRename(ctx, id, entry)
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
        val proof = Admmobile.destinationProof(id).orEmpty()
        val replace = proof.substringAfter(':', "")
        if (entry == null) {
            val route = prefs(ctx).getString("folder:${proof.substringBefore(':')}",null)
            val destination = if (route == null) selected(ctx) else originalFolder(ctx,JSONObject(route))
            if (proof.isNotEmpty()) {
                check(destination.key == proof.substringBefore(':'))
                val hit = destination.find(source.name)
                if (replace.isEmpty()) check(hit == null)
                else check(hit != null && hit.fingerprint == replace && hit.replaceable && !hit.pending)
            }
            val tree = destination.tree
            val outputName = if (replace.isEmpty()) source.name else destination.temporary(source.name)
            val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(source.extension.lowercase()) ?: "application/octet-stream"
            val openMime = Notifications.safeOpenMime(source)
            val target = when {
                tree != null -> {
                    val parent = checkNotNull(destination.parent)
                    DocumentsContract.createDocument(resolver, parent, mime, outputName)
                }
                Build.VERSION.SDK_INT >= 29 -> resolver.insert(
                    MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY),
                    ContentValues().apply {
                        put(MediaStore.MediaColumns.DISPLAY_NAME, outputName)
                        put(MediaStore.MediaColumns.MIME_TYPE, mime)
                        put(MediaStore.MediaColumns.RELATIVE_PATH, destination.relative)
                        put(MediaStore.MediaColumns.IS_PENDING, 1)
                    },
                )
                else -> legacyTarget(ctx, File(outputName), destination.folder)
            } ?: return false
            if (replace.isNotEmpty()) {
                val original = checkNotNull(destination.find(source.name))
                check(original.fingerprint == replace && original.uri != target)
            }
            entry = describe(destination).put("uri", target.toString())
                .put("media", tree == null && Build.VERSION.SDK_INT >= 29)
                .put("openMime", openMime.orEmpty()).put("phase", "copying").put("outputName", outputName)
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
                if (!entry.has("rename") && discard(ctx, entry)) save(ctx, id, null)
                throw e
            }
        }
        if (entry.getBoolean("media")) {
            val updated = resolver.update(target, ContentValues().apply {
                put(MediaStore.MediaColumns.IS_PENDING, 0)
            }, null, null)
            if (updated != 1) return false
        }
        if (replace.isNotEmpty()) {
            val destination = originalFolder(ctx,entry)
            check(destination.key == proof.substringBefore(':'))
            val result = destination.replace(source.name, replace, entry.getString("outputName"), target, source.length()) { old ->
                val edit = prefs(ctx).edit()
                for ((key, value) in prefs(ctx).all) {
                    if (!key.startsWith("job:") || value !is String) continue
                    val previous = Uri.parse(JSONObject(value).optString("uri"))
                    if (previous == old || (old.authority == "media" && previous.authority == "media" &&
                            previous.lastPathSegment == old.lastPathSegment)) {
                        edit.remove(key)
                    }
                }
                check(edit.commit())
            }
            entry.put("uri", result.toString())
        }
        entry.put("phase", "done")
        save(ctx, id, entry)
        source.delete()
        return true
    }

    private fun legacyTarget(ctx: Context, source: File, folder: File): Uri? {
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

    private fun describe(folder: Destination) = JSONObject().put("tree",folder.tree?.toString().orEmpty())
        .put("leaf",folder.leaf).put("child",folder.parent?.let(DocumentsContract::getDocumentId))

    private fun originalFolder(ctx: Context, entry: JSONObject) =
        Destination(ctx, entry.optString("tree").takeIf { it.isNotEmpty() }?.let(Uri::parse),
            entry.optString("leaf",""), entry.optString("child","").takeIf { it.isNotEmpty() })

    // The export worker serializes moves with replacement, export retries and deletion.
    // Persist both sides of the move until the encrypted history has committed.
    fun renameCompleted(ctx: Context, id: String, previous: String, name: String, reply: (String?) -> Unit) {
        worker.execute {
            val failure = try {
                renameExport(ctx, id, previous, name)
            } catch (_: Exception) {
                "Rename failed. Check the file and folder permissions."
            }
            reply(failure)
        }
    }

    private fun renameExport(ctx: Context, id: String, previous: String, name: String): String? {
        if (name.isBlank() || name.startsWith('.') || name.endsWith('.') || name.trim() != name ||
            name.toByteArray().size > 240 || name.any { it.isISOControl() || it in "/\\<>:\"|?*" })
            return "Invalid filename."
        if (File(Admmobile.completedPath(id)).name != previous || previous.isEmpty())
            return "Download changed. Reopen Rename."
        var entry = record(ctx, id) ?: return "Export the completed file before renaming."
        if (entry.has("rename")) entry = recoverRename(ctx, id, entry)
        if (entry.optString("phase") != "done") return "Finish exporting the file before renaming."
        val folder = originalFolder(ctx, entry)
        val uri = Uri.parse(entry.getString("uri"))
        val from = folder.displayName(uri)
        val original = checkNotNull(folder.find(from))
        check(original.uri == uri && !original.pending)
        if (folder.find(name) != null) return "A file with this name already exists in the download folder."
        val mime = checkNotNull(ctx.contentResolver.openFileDescriptor(uri, "r")).use {
            if (File(from).extension.equals(File(name).extension, true)) entry.optString("openMime")
            else Notifications.safeOpenMime(File("/proc/self/fd/${it.fd}"), name).orEmpty()
        }
        val pending = JSONObject().put("before", JSONObject(entry.toString())).put("from", from)
            .put("name", name).put("previous", previous)
        entry.put("rename", pending).put("phase", "renaming")
        try {
            save(ctx, id, entry)
            val moved = folder.moveExport(uri, from, name)
            entry.put("uri", moved.toString()).put("outputName", name).put("openMime", mime)
            save(ctx, id, entry)
            val verified = checkNotNull(folder.find(name))
            check(verified.uri == moved && verified.name == name && !verified.pending)
            check(original.size < 0 || verified.size == original.size)
            checkNotNull(ctx.contentResolver.openFileDescriptor(moved, "r")).close()
            Admmobile.renameCompleted(id, previous, name)
        } catch (_: Exception) {
            return try {
                recoverRename(ctx, id, entry)
                "Rename failed. The original file was kept."
            } catch (_: Exception) {
                "Cannot verify the file. Restore folder access and reopen FluxLink to retry recovery."
            }
        }
        // An interrupted cleanup is replayed on the next normal export retry.
        entry.remove("rename")
        entry.put("phase", "done")
        runCatching { save(ctx, id, entry) }
        return null
    }

    private fun recoverRename(ctx: Context, id: String, entry: JSONObject): JSONObject {
        val pending = entry.getJSONObject("rename")
        val old = pending.getJSONObject("before")
        val from = pending.getString("from")
        val target = pending.getString("name")
        val folder = originalFolder(ctx, old)
        val uri = Uri.parse(entry.getString("uri"))
        val restored = if (File(Admmobile.completedPath(id)).name == target) {
            check(folder.find(target)?.uri == uri)
            JSONObject(entry.toString()).apply { remove("rename"); put("phase", "done") }
        } else {
            val source = folder.find(from)
            if (source != null) {
                check(source.uri.toString() == old.getString("uri"))
            } else {
                // Never guess by filename alone or replace a newly created file.
                val actual = folder.displayName(uri)
                val restoredUri = folder.moveExport(uri, actual, from)
                check(folder.find(from)?.uri == restoredUri)
                old.put("uri", restoredUri.toString())
            }
            old
        }
        save(ctx, id, restored)
        return restored
    }

    private fun discard(ctx: Context, entry: JSONObject): Boolean = runCatching {
        val uri = Uri.parse(entry.getString("uri"))
        if (entry.optString("tree").isNotEmpty()) DocumentsContract.deleteDocument(ctx.contentResolver, uri)
        else ctx.contentResolver.delete(uri, null, null) > 0
    }.getOrDefault(false)

    fun delete(ctx: Context, id: String) {
        worker.execute {
            val entry = record(ctx, id) ?: return@execute
            if (!entry.has("rename") && discard(ctx, entry)) save(ctx, id, null)
            else android.os.Handler(android.os.Looper.getMainLooper()).post {
                android.widget.Toast.makeText(ctx, "Download removed, but its exported file could not be deleted.", android.widget.Toast.LENGTH_LONG).show()
            }
        }
    }

    // Only a published file may leave through Share. Never fall back to the
    // private staging provider or take a URI, MIME type or path from JavaScript.
    fun prepareShare(ctx: Context, id: String, reply: (Intent?) -> Unit) {
        inspector.execute {
            val send = runCatching {
                check(Admmobile.completedPath(id).isNotEmpty())
                val entry = checkNotNull(record(ctx, id))
                check(entry.optString("phase") == "done")
                val uri = Uri.parse(entry.getString("uri"))
                check(uri.scheme == "content" && uri.authority != "${ctx.packageName}.files")
                val tree = entry.optString("tree")
                when {
                    tree.isNotEmpty() -> {
                        val parent = Uri.parse(tree)
                        check(uri.authority == parent.authority && DocumentsContract.isDocumentUri(ctx, uri))
                        check(DocumentsContract.getTreeDocumentId(uri) == DocumentsContract.getTreeDocumentId(parent))
                        check(DocumentsContract.getDocumentId(uri) != DocumentsContract.getTreeDocumentId(parent))
                    }
                    entry.optBoolean("media") -> check(uri.authority == MediaStore.AUTHORITY && uri.lastPathSegment?.toLongOrNull() != null)
                    else -> check(uri.authority == "${ctx.packageName}.legacy-downloads")
                }
                // Reuse the MIME recorded by the existing package/installer guard.
                val mime = entry.getString("openMime")
                check(mime.isNotBlank() && mime != DocumentsContract.Document.MIME_TYPE_DIR &&
                    !mime.equals("application/vnd.android.package-archive", ignoreCase = true))
                checkNotNull(ctx.contentResolver.openFileDescriptor(uri, "r")).close()
                Intent(Intent.ACTION_SEND).apply {
                    type = mime
                    putExtra(Intent.EXTRA_STREAM, uri)
                    clipData = ClipData.newRawUri("Download", uri)
                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
            }.getOrNull()
            reply(send)
        }
    }

    // Show the original export directory even if Settings has since changed.
    // Navigation grants no directory access. A capable file manager already
    // has its own access to the destination.
    fun folderIntent(ctx: Context, id: String): Intent {
        val entry = record(ctx, id)
        val destination = if (entry != null) originalFolder(ctx,entry) else selected(ctx)
        val tree = destination.tree
        val folder = if (tree != null) {
            DocumentsContract.buildDocumentUri(checkNotNull(tree.authority), DocumentsContract.getDocumentId(checkNotNull(destination.parent)))
        } else {
            DocumentsContract.buildDocumentUri("com.android.externalstorage.documents",
                "primary:${destination.relative.trimEnd('/')}")
        }
        return Intent(Intent.ACTION_VIEW).setDataAndType(folder, DocumentsContract.Document.MIME_TYPE_DIR)
    }

    fun openIntent(ctx: Context, id: String): Intent? {
        val entry = record(ctx, id)?.takeIf { it.optString("phase") == "done" } ?: return null
        val mime = entry.optString("openMime").takeIf { it.isNotEmpty() } ?: return null
        val uri = Uri.parse(entry.getString("uri"))
        return Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}
