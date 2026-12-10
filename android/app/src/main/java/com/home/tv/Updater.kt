package com.home.tv

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL

/**
 * Updates Home TV from the owner's GitHub releases.
 * The build puts HomeTV.apk and version.json in the "latest" release.
 */
object Updater {
    private const val BASE = "https://github.com/umerbaig312/iptv-home/releases/latest/download/"

    fun currentVersion(a: Activity): Int = try {
        @Suppress("DEPRECATION")
        a.packageManager.getPackageInfo(a.packageName, 0).versionCode
    } catch (e: Exception) {
        0
    }

    /** {"versionCode":N,"versionName":"1.N"} from GitHub */
    fun latest(): JSONObject {
        val text = String(download(BASE + "version.json", null, null), Charsets.UTF_8)
        return JSONObject(text)
    }

    /** true if Android lets this app install updates (or doesn't need to ask) */
    fun canInstall(a: Activity): Boolean =
        Build.VERSION.SDK_INT < 26 || a.packageManager.canRequestPackageInstalls()

    /** Opens the "allow install unknown apps" setting for Home TV. */
    fun openInstallPermission(a: Activity) {
        if (Build.VERSION.SDK_INT < 26) return
        try {
            a.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + a.packageName)))
        } catch (e: ActivityNotFoundException) {
            try {
                a.startActivity(Intent(Settings.ACTION_SECURITY_SETTINGS))
            } catch (_: Exception) {
                a.startActivity(Intent(Settings.ACTION_SETTINGS))
            }
        }
    }

    /** Downloads the new APK (reporting 0..100) and returns the file. */
    fun downloadApk(a: Activity, progress: (Int) -> Unit): File {
        val dir = a.getExternalFilesDir(null) ?: a.cacheDir
        val file = File(dir, "HomeTV-update.apk")
        if (file.exists()) file.delete()
        download(BASE + "HomeTV.apk", file, progress)
        return file
    }

    /** Opens Android's installer for the downloaded APK. */
    fun install(a: Activity, file: File) {
        val intent = Intent(Intent.ACTION_VIEW)
        val uri = if (Build.VERSION.SDK_INT >= 24) {
            FileProvider.getUriForFile(a, a.packageName + ".files", file)
        } else {
            file.setReadable(true, false)
            Uri.fromFile(file)
        }
        intent.setDataAndType(uri, "application/vnd.android.package-archive")
        intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        a.startActivity(intent)
    }

    /** Downloads a URL (following GitHub's redirects) into memory, or into [into] if given. */
    private fun download(start: String, into: File?, progress: ((Int) -> Unit)?): ByteArray {
        var address = start
        for (hop in 0 until 8) {
            val c = URL(address).openConnection() as HttpURLConnection
            c.instanceFollowRedirects = false
            c.connectTimeout = 15000
            c.readTimeout = 30000
            c.setRequestProperty("User-Agent", "HomeTV-updater")
            c.setRequestProperty("Cache-Control", "no-cache")
            try {
                val code = c.responseCode
                if (code in 300..399) {
                    address = URL(URL(address), c.getHeaderField("Location") ?: throw Exception("Bad redirect")).toString()
                    continue
                }
                if (code >= 400) throw Exception("HTTP $code")
                val total = c.contentLength
                c.inputStream.use { input ->
                    val out = if (into != null) FileOutputStream(into) else java.io.ByteArrayOutputStream()
                    out.use {
                        val buf = ByteArray(64 * 1024)
                        var done = 0L
                        var lastPct = -1
                        while (true) {
                            val n = input.read(buf)
                            if (n < 0) break
                            it.write(buf, 0, n)
                            done += n
                            if (progress != null && total > 0) {
                                val pct = (done * 100 / total).toInt()
                                if (pct != lastPct) {
                                    lastPct = pct; progress(pct)
                                }
                            }
                        }
                    }
                    return if (out is java.io.ByteArrayOutputStream) out.toByteArray() else ByteArray(0)
                }
            } finally {
                c.disconnect()
            }
        }
        throw Exception("Too many redirects")
    }
}
