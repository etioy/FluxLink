package com.fluxlink.downloader

import android.content.ContentUris
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.MediaStore
import androidx.core.content.FileProvider
import java.io.File
import java.io.IOException
import java.security.MessageDigest
import java.util.UUID
import org.json.JSONObject

/** Never accepts a path or URI from the WebView. All targets come from the selected folder. */
internal class Destination(private val ctx: Context, val tree: Uri?, val leaf: String = "", child: String? = null) {
    init { require(leaf.isEmpty() || validLeaf(leaf)) }
    private val resolver = ctx.contentResolver
    val relative = Environment.DIRECTORY_DOWNLOADS + "/FluxLink/" + if (leaf.isEmpty()) "" else "$leaf/"
    val parent = tree?.let {
        val root = DocumentsContract.getTreeDocumentId(it)
        val id = if (leaf.isEmpty()) root else child ?: resolveDirectory(it, root)
        DocumentsContract.buildDocumentUriUsingTree(it, id)
    }
    private val downloads: Uri
        get() = MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY)
    private val media = tree == null && Build.VERSION.SDK_INT >= 29
    @Suppress("DEPRECATION")
    val folder = File(Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS), "FluxLink").let {
        if (leaf.isEmpty()) it else File(it, leaf)
    }
    val key = digest(if (tree == null) relative else if (leaf.isEmpty()) tree.toString() else parent.toString())

    // Only use provider-issued children of the granted tree. Reject ambiguous
    // names, file/directory clashes and providers that silently change names.
    private fun resolveDirectory(root: Uri, id: String): String {
        val children = DocumentsContract.buildChildDocumentsUriUsingTree(root, id)
        var match: String? = null
        checkNotNull(resolver.query(children, arrayOf("document_id","_display_name","mime_type"),null,null,null)).use { rows ->
            check(!rows.extras.getBoolean("loading") && !rows.extras.containsKey("error"))
            while (rows.moveToNext()) {
                if (!leaf.equals(rows.getString(1), true)) continue
                check(match == null && rows.getString(2) == DocumentsContract.Document.MIME_TYPE_DIR)
                match = checkNotNull(rows.getString(0))
            }
        }
        match?.let { return it }
        val created = checkNotNull(DocumentsContract.createDocument(resolver,
            DocumentsContract.buildDocumentUriUsingTree(root,id), DocumentsContract.Document.MIME_TYPE_DIR,leaf))
        check(displayName(created) == leaf)
        return DocumentsContract.getDocumentId(created)
    }

    data class Entry(val name: String, val uri: Uri, val size: Long, val modified: Long, val replaceable: Boolean, val pending: Boolean = false) {
        val fingerprint get() = digest(listOf(uri, name, size, modified).joinToString("\u0000"))
    }

    private fun legacy(file: File) = FileProvider.getUriForFile(ctx, "${ctx.packageName}.legacy-downloads", file)

    fun find(name: String): Entry? {
        require(name.isNotBlank() && name != "." && name != ".." && name.none { it == '/' || it == '\\' || it.isISOControl() })
        if (tree == null && !media) {
            check(folder.canonicalFile == folder.absoluteFile && (folder.isDirectory || folder.mkdirs()))
            val files = folder.listFiles() ?: throw IOException("Cannot list Downloads")
            val file = files.firstOrNull { it.name.equals(name, true) } ?: return null
            check(file.canonicalFile == file.absoluteFile && file.isFile)
            return Entry(file.name, legacy(file), file.length(), file.lastModified(), file.canWrite())
        }
        val query = if (tree != null) {
            val children = DocumentsContract.buildChildDocumentsUriUsingTree(tree, DocumentsContract.getDocumentId(checkNotNull(parent)))
            resolver.query(children, arrayOf("document_id", "_display_name", "_size", "last_modified", "flags", "mime_type"), null, null, null)
        } else {
            resolver.query(downloads,
                arrayOf("_id", "_display_name", "_size", "date_modified", "is_pending", "owner_package_name"),
                "relative_path = ?", arrayOf(relative), null)
        } ?: throw IOException("Destination unavailable")
        var found: Entry? = null
        query.use { rows ->
            check(!rows.extras.getBoolean("loading") && !rows.extras.containsKey("error"))
            while (rows.moveToNext()) {
                val actual = rows.getString(1) ?: continue
                if (!name.equals(actual, true)) continue
                check(found == null)
                val size = if (rows.isNull(2)) -1L else rows.getLong(2)
                val modified = rows.getLong(3)
                val known = size >= 0 && modified > 0
                found = if (tree != null) {
                    check(rows.getString(5) != DocumentsContract.Document.MIME_TYPE_DIR)
                    val flags = DocumentsContract.Document.FLAG_SUPPORTS_RENAME or DocumentsContract.Document.FLAG_SUPPORTS_DELETE
                    Entry(actual, DocumentsContract.buildDocumentUriUsingTree(tree, rows.getString(0)), size, modified,
                        known && (rows.getInt(4) and flags) == flags)
                } else {
                    Entry(actual, ContentUris.withAppendedId(downloads, rows.getLong(0)),
                        size, modified, known && rows.getString(5) == ctx.packageName, rows.getInt(4) != 0)
                }
            }
        }
        return found
    }

    fun inspect(name: String): JSONObject {
        val result = JSONObject().put("folder", key)
        val hit = find(name) ?: return result
        return result.put("match", hit.fingerprint).put("size", hit.size).put("pending", hit.pending)
            .put("replaceable", hit.replaceable && !hit.pending)
    }

    fun open(name: String, fingerprint: String): Intent {
        val hit = checkNotNull(find(name))
        check(!hit.pending && hit.fingerprint == fingerprint)
        val mime = resolver.openFileDescriptor(hit.uri, "r")?.use {
            Notifications.safeOpenMime(File("/proc/self/fd/${it.fd}"), hit.name)
        } ?: throw IOException("Unsafe or unsupported file")
        return Intent(Intent.ACTION_VIEW).setDataAndType(hit.uri, mime)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    }

    fun temporary(name: String): String {
        val suffix = name.substringAfterLast('.', "")
        return "fluxlink-${UUID.randomUUID()}" + if (suffix.length in 1..24) ".$suffix" else ""
    }

    fun displayName(uri: Uri): String {
        val column = android.provider.OpenableColumns.DISPLAY_NAME
        return checkNotNull(resolver.query(uri, arrayOf(column), null, null, null)).use {
            check(it.moveToFirst())
            checkNotNull(it.getString(0))
        }
    }

    fun moveExport(uri: Uri, from: String, to: String): Uri {
        val source = checkNotNull(find(from))
        check(source.uri == uri && !source.pending && source.name == from)
        check(find(to) == null)
        return rename(uri, from, to)
    }

    private fun rename(uri: Uri, from: String, to: String): Uri {
        if (tree != null) return checkNotNull(DocumentsContract.renameDocument(resolver, uri, to))
        if (media) {
            check(resolver.update(uri, ContentValues().apply { put("_display_name", to) }, null, null) == 1)
            return uri
        }
        val source = File(folder, from)
        val target = File(folder, to)
        check(source.canonicalFile == source.absoluteFile && legacy(source) == uri && !target.exists())
        java.nio.file.Files.move(source.toPath(), target.toPath())
        return legacy(target)
    }

    // Called only after a new, independent document has been fully written and closed.
    fun replace(name: String, fingerprint: String, temp: String, fresh: Uri, length: Long, detach: (Uri) -> Unit): Uri {
        val staged = checkNotNull(find(temp))
        check(staged.uri == fresh && staged.size == length && !staged.pending)
        val old = checkNotNull(find(name))
        check(old.replaceable && !old.pending && old.fingerprint == fingerprint && fresh != old.uri)
        val backup = temporary(old.name)
        val saved = rename(old.uri, old.name, backup)
        val moved = try {
            check(find(name) == null)
            rename(fresh, temp, name)
        } catch (e: Exception) {
            if (find(old.name) == null) rename(saved, backup, old.name)
            throw e
        }
        // An old history item must never be able to delete the replacement.
        detach(old.uri)
        val verified = checkNotNull(find(name))
        check(verified.uri == moved && verified.size == length)
        runCatching {
            if (tree != null) DocumentsContract.deleteDocument(resolver, saved)
            else resolver.delete(saved, null, null)
        }
        return moved
    }

    companion object {
        fun validLeaf(name: String) = name.length in 1..64 && name.trim() == name &&
            !name.startsWith('.') && !name.endsWith('.') && name.none { it.isISOControl() || it in "/\\<>:\"|?*" } &&
            !Regex("(?i)^(con|aux|prn|nul|com[1-9]|lpt[1-9])$").matches(name.substringBefore('.'))

        private fun digest(value: String) = MessageDigest.getInstance("SHA-256")
            .digest(value.toByteArray()).joinToString("") { "%02x".format(it) }
    }
}
