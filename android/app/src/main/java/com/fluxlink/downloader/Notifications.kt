package com.fluxlink.downloader

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.drawable.Icon
import android.os.Build
import android.text.format.Formatter
import android.webkit.MimeTypeMap
import android.widget.RemoteViews
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import java.io.File
import java.io.IOException
import java.util.Locale
import java.util.concurrent.atomic.AtomicInteger
import java.util.zip.ZipException
import java.util.zip.ZipFile

object Notifications {
    const val ID_PROGRESS = 1
    private const val ID_TIMEOUT = 2
    private const val CH_ACTIVE = "active"
    private const val CH_DONE = "done"
    private val nextId = AtomicInteger(100)

    fun createChannels(ctx: Context) {
        val nm = ctx.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            NotificationChannel(CH_ACTIVE, ctx.getString(R.string.channel_active), NotificationManager.IMPORTANCE_LOW)
                .apply { description = ctx.getString(R.string.channel_active_desc) },
        )
        nm.createNotificationChannel(
            NotificationChannel(CH_DONE, ctx.getString(R.string.channel_done), NotificationManager.IMPORTANCE_DEFAULT)
                .apply { description = ctx.getString(R.string.channel_done_desc) },
        )
    }

    fun notify(ctx: Context, id: Int, n: Notification) {
        if (Build.VERSION.SDK_INT >= 33 &&
            ContextCompat.checkSelfPermission(ctx, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) return
        ctx.getSystemService(NotificationManager::class.java).notify(id, n)
    }

    private fun openApp(ctx: Context): PendingIntent = PendingIntent.getActivity(
        ctx, 0,
        Intent(ctx, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
        PendingIntent.FLAG_IMMUTABLE,
    )

    private fun builder(ctx: Context, channel: String): Notification.Builder =
        Notification.Builder(ctx, channel)
            .setSmallIcon(R.drawable.ic_notification)
            .setColor(ctx.getColor(R.color.notification_accent))

    fun progress(ctx: Context, active: Long, bytesPerSec: Long, downloaded: Long, total: Long, elapsedSeconds: Long): Notification {
        val open = openApp(ctx)
        val b = builder(ctx, CH_ACTIVE)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setCategory(Notification.CATEGORY_PROGRESS)
            .setContentIntent(open)
        if (active > 0 && elapsedSeconds >= 0) b.setSubText(ctx.getString(
            if (active == 1L) R.string.notif_elapsed else R.string.notif_longest_elapsed,
            android.text.format.DateUtils.formatElapsedTime(elapsedSeconds)))
        if (active <= 0) {
            b.setContentTitle(ctx.getString(R.string.notif_preparing)).setProgress(0, 0, true)
        } else {
            val count = active.coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
            val title = ctx.resources.getQuantityString(R.plurals.notif_active_downloads, count, active)
            val rate = if (bytesPerSec > 0) {
                ctx.getString(R.string.notif_rate, Formatter.formatShortFileSize(ctx, bytesPerSec))
            } else ctx.getString(R.string.notif_waiting)
            val knownSize = total > 0
            val percent = if (knownSize) (downloaded.toDouble() / total * 100).toInt().coerceIn(0, 100) else 0
            val transferred = Formatter.formatShortFileSize(ctx, downloaded)
            val summary = if (knownSize) ctx.getString(R.string.notif_progress_summary, percent, rate) else rate
            val detail = if (knownSize) {
                ctx.getString(R.string.notif_progress_bytes, transferred, Formatter.formatShortFileSize(ctx, total))
            } else ctx.getString(R.string.notif_transferred, transferred)
            val expanded = RemoteViews(ctx.packageName, R.layout.notification_transfer).apply {
                setTextViewText(R.id.transfer_count, title)
                setTextViewText(R.id.transfer_rate, rate)
                setProgressBar(R.id.transfer_bar, 100, percent, !knownSize)
                setTextViewText(R.id.transfer_detail, if (knownSize)
                    ctx.getString(R.string.notif_progress_summary, percent, detail) else detail)
            }
            b.setContentTitle(title)
                .setContentText(summary)
                .setStyle(Notification.DecoratedCustomViewStyle())
                .setCustomBigContentView(expanded)
        }
        val pause = PendingIntent.getService(
            ctx, 1,
            Intent(ctx, DownloadService::class.java).setAction(DownloadService.ACTION_PAUSE_ALL),
            PendingIntent.FLAG_IMMUTABLE,
        )
        b.addAction(Notification.Action.Builder(
            Icon.createWithResource(ctx, R.drawable.ic_notification_pause), ctx.getString(R.string.notif_pause_all), pause,
        ).build())
        return b.build()
    }

    fun showComplete(ctx: Context, filename: String, file: File, id: String, published: Boolean, elapsedSeconds: Long) {
        val notificationId = nextId.getAndIncrement()
        val open = (FileExport.openIntent(ctx, id) ?: openFileIntent(ctx, file))?.let {
            PendingIntent.getActivity(ctx, notificationId, it, PendingIntent.FLAG_IMMUTABLE)
        }
        val n = builder(ctx, CH_DONE)
            .setContentTitle(ctx.getString(R.string.notif_done_title))
            .setContentText(if (published) filename else ctx.getString(R.string.notif_done_pending, filename))
            .setStyle(Notification.BigTextStyle().bigText(
                if (published) filename else "$filename\n${ctx.getString(R.string.notif_export_pending)}",
            ))
            .setAutoCancel(true)
            .setContentIntent(open ?: openApp(ctx))
        if (elapsedSeconds >= 0) n.setSubText(ctx.getString(R.string.notif_total_time,
            android.text.format.DateUtils.formatElapsedTime(elapsedSeconds)))
        if (open != null) n.addAction(Notification.Action.Builder(
            Icon.createWithResource(ctx, R.drawable.ic_notification), ctx.getString(R.string.notif_open_file), open,
        ).build())
        notify(ctx, notificationId, n.build())
    }

    fun showTimeout(ctx: Context) {
        val n = builder(ctx, CH_DONE)
            .setContentTitle(ctx.getString(R.string.notif_timeout_title))
            .setContentText(ctx.getString(R.string.notif_timeout_text))
            .setAutoCancel(true)
            .setContentIntent(openApp(ctx))
            .build()
        notify(ctx, ID_TIMEOUT, n)
    }

    /** Shared gate for notification taps and the WebView's completed-file Open action. */
    fun openFileIntent(ctx: Context, file: File): Intent? {
        val mime = safeOpenMime(file) ?: return null
        return try {
            val uri = FileProvider.getUriForFile(ctx, "${ctx.packageName}.files", file)
            Intent(Intent.ACTION_VIEW)
                .setDataAndType(uri, mime)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        } catch (_: IllegalArgumentException) {
            null
        }
    }

    fun safeOpenMime(file: File, displayName: String = file.name): String? {
        if (!file.isFile) return null
        val extension = File(displayName).extension.lowercase(Locale.ROOT)
        if (extension in setOf("apk", "apks", "apkm", "xapk", "aab")) return null
        // Unknown types must not fall back to a wildcard chooser that offers installers.
        val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(extension) ?: return null
        if (mime.equals("application/vnd.android.package-archive", ignoreCase = true)) return null
        // A renamed APK is still a ZIP with a root AndroidManifest.xml; never extract it.
        if (hasAndroidPackageManifest(file)) return null
        return mime
    }

    private fun hasAndroidPackageManifest(file: File): Boolean = try {
        ZipFile(file).use { archive -> archive.getEntry("AndroidManifest.xml") != null }
    } catch (_: ZipException) {
        false // an ordinary non-ZIP file; its known MIME type may be opened
    } catch (_: IOException) {
        true // unreadable archive: fail closed before granting access
    } catch (_: SecurityException) {
        true
    }
}
