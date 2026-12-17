package com.home.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.webkit.RenderProcessGoneDetail
import android.graphics.Color
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.webkit.WebViewAssetLoader
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.Executors

/**
 * Shows the Home TV screen (the same one used on PC and iPhone, from /web)
 * and opens channels in the native player (PlayerActivity).
 */
class MainActivity : Activity() {

    companion object {
        private const val PLAYER_REQUEST = 1
    }

    private lateinit var web: WebView
    private val io = Executors.newFixedThreadPool(6)
    private val main = Handler(Looper.getMainLooper())

    @SuppressLint("SetJavaScriptEnabled", "JavascriptInterface")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        val loader = WebViewAssetLoader.Builder()
            .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()

        web = WebView(this)
        web.setBackgroundColor(Color.parseColor("#0b1020"))
        web.settings.javaScriptEnabled = true
        web.settings.domStorageEnabled = true
        web.settings.mediaPlaybackRequiresUserGesture = false
        web.settings.mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
        web.settings.allowFileAccess = false
        web.webChromeClient = WebChromeClient()
        web.webViewClient = object : WebViewClient() {
            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? =
                loader.shouldInterceptRequest(request.url)

            // Small TVs can run out of memory. Then rebuild the screen instead of letting the app close.
            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                try {
                    (view.parent as? android.view.ViewGroup)?.removeView(view)
                    view.destroy()
                } catch (_: Exception) {
                }
                main.post { recreate() }
                return true
            }
        }
        web.addJavascriptInterface(Bridge(), "AndroidBridge")
        web.isFocusable = true
        web.isFocusableInTouchMode = true
        setContentView(web)
        web.loadUrl("https://appassets.androidplatform.net/assets/index.html")
        web.requestFocus()
    }

    // The player (its own process) reports what was played and what didn't work.
    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != PLAYER_REQUEST || data == null) return
        val lastJson = data.getStringExtra("last") ?: ""
        val report = data.getStringExtra("report") ?: ""
        web.evaluateJavascript(
            "window.HomeTV && HomeTV.onPlayerClosed(" + JSONObject.quote(lastJson) + "," + JSONObject.quote(report) + ")", null
        )
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        // Let the screen go back one step (e.g. channels -> home). If already home, close the app.
        web.evaluateJavascript("window.HomeTV ? HomeTV.back() : false") { result ->
            if (result != "true") finish()
        }
    }

    override fun onDestroy() {
        io.shutdownNow()
        web.destroy()
        super.onDestroy()
    }

    inner class Bridge {
        @JavascriptInterface
        fun fetchText(url: String, id: String) {
            io.execute {
                var ok = true
                val text: String = try {
                    download(url)
                } catch (e: Exception) {
                    ok = false
                    e.toString()
                }
                val js = "HomeTV._cb(" + JSONObject.quote(id) + "," + ok + "," + JSONObject.quote(text) + ")"
                main.post { web.evaluateJavascript(js, null) }
            }
        }

        @JavascriptInterface
        fun checkStreams(json: String, id: String) {
            io.execute {
                var ok = true
                val text = try {
                    Probe.checkAll(json)
                } catch (e: Exception) {
                    ok = false; e.toString()
                }
                val js = "HomeTV._cb(" + JSONObject.quote(id) + "," + ok + "," + JSONObject.quote(text) + ")"
                main.post { web.evaluateJavascript(js, null) }
            }
        }

        @JavascriptInterface
        fun resolveYT(url: String, id: String) {
            io.execute {
                val vid = try {
                    Probe.resolveYT(url)
                } catch (e: Exception) {
                    ""
                }
                val js = "HomeTV._cb(" + JSONObject.quote(id) + "," + vid.isNotEmpty() + "," + JSONObject.quote(vid) + ")"
                main.post { web.evaluateJavascript(js, null) }
            }
        }

        // ---------- app updates ----------
        @JavascriptInterface
        fun appVersion(): Int = Updater.currentVersion(this@MainActivity)

        @JavascriptInterface
        fun checkUpdate(id: String) {
            io.execute {
                var ok = true
                val text = try {
                    Updater.latest().toString()
                } catch (e: Exception) {
                    ok = false; e.toString()
                }
                val js = "HomeTV._cb(" + JSONObject.quote(id) + "," + ok + "," + JSONObject.quote(text) + ")"
                main.post { web.evaluateJavascript(js, null) }
            }
        }

        @JavascriptInterface
        fun installUpdate() {
            val act = this@MainActivity
            if (!Updater.canInstall(act)) {
                updateEvent("permission", "")
                main.post { Updater.openInstallPermission(act) }
                return
            }
            io.execute {
                try {
                    val file = Updater.downloadApk(act) { pct -> updateEvent("progress", pct.toString()) }
                    updateEvent("installing", "")
                    main.post {
                        try {
                            Updater.install(act, file)
                        } catch (e: Exception) {
                            updateEvent("error", e.toString())
                        }
                    }
                } catch (e: Exception) {
                    updateEvent("error", e.toString())
                }
            }
        }

        @JavascriptInterface
        fun play(json: String, index: Int) = play2(json, index, "")

        /** Opens the player (mini screen first). title = which list it came from, shown next to the video. */
        @JavascriptInterface
        fun play2(json: String, index: Int, title: String) = play3(json, index, title, false)

        // autoNext: when a video (drama episode) ends, the next one starts by itself
        @JavascriptInterface
        fun play3(json: String, index: Int, title: String, autoNext: Boolean) {
            main.post {
                val file = PlayerActivity.writeList(this@MainActivity, json)
                @Suppress("DEPRECATION")
                startActivityForResult(
                    Intent(this@MainActivity, PlayerActivity::class.java)
                        .putExtra("file", file).putExtra("index", index).putExtra("title", title)
                        .putExtra("autonext", autoNext),
                    PLAYER_REQUEST
                )
            }
        }

        // Opens another app on the TV/phone (YouTube, Tamasha, Tapmad). packages: "a,b" (first installed wins).
        // Not installed -> its page in the Play Store.
        @JavascriptInterface
        fun openApp(packages: String, store: String) {
            main.post {
                for (p in packages.split(",")) {
                    val pkg = p.trim()
                    if (pkg.isEmpty()) continue
                    val i = packageManager.getLeanbackLaunchIntentForPackage(pkg) ?: packageManager.getLaunchIntentForPackage(pkg)
                    if (i != null) {
                        try { startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)); return@post } catch (_: Exception) {}
                    }
                }
                try {
                    startActivity(Intent(Intent.ACTION_VIEW, android.net.Uri.parse("market://details?id=$store")).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                } catch (_: Exception) {
                    try {
                        startActivity(Intent(Intent.ACTION_VIEW, android.net.Uri.parse("https://play.google.com/store/apps/details?id=$store")).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                    } catch (_: Exception) {
                        updateEvent("toast", "This app is not installed on this TV")
                    }
                }
            }
        }
    }

    private fun updateEvent(kind: String, value: String) {
        val js = "window.HomeTV && HomeTV.onUpdate(" + JSONObject.quote(kind) + "," + JSONObject.quote(value) + ")"
        main.post { web.evaluateJavascript(js, null) }
    }

    private fun download(start: String): String {
        var address = start
        for (hop in 0 until 6) {
            val c = URL(address).openConnection() as HttpURLConnection
            c.instanceFollowRedirects = false
            c.connectTimeout = 15000
            c.readTimeout = 30000
            c.setRequestProperty("User-Agent", PlayerActivity.DEFAULT_UA)
            val code = c.responseCode
            if (code in 300..399) {
                val loc = c.getHeaderField("Location") ?: throw Exception("Bad redirect")
                address = URL(URL(address), loc).toString()
                c.disconnect()
                continue
            }
            if (code >= 400) throw Exception("HTTP $code")
            c.inputStream.use { input ->
                val out = ByteArrayOutputStream()
                val buf = ByteArray(64 * 1024)
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    out.write(buf, 0, n)
                }
                return String(out.toByteArray(), Charsets.UTF_8)
            }
        }
        throw Exception("Too many redirects")
    }
}
