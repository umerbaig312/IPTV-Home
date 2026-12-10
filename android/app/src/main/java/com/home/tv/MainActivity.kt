package com.home.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.content.ActivityNotFoundException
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

    override fun onResume() {
        super.onResume()
        val lastJson = PlayerActivity.lastPlayed
        val report = PlayerActivity.takeReport()
        if (lastJson != null || report != null) {
            PlayerActivity.lastPlayed = null
            web.evaluateJavascript(
                "window.HomeTV && HomeTV.onPlayerClosed(" + JSONObject.quote(lastJson ?: "") + "," +
                    JSONObject.quote(report ?: "") + ")", null
            )
        }
        // The native player can't show YouTube: it hands those channels back to the screen.
        val handoff = PlayerActivity.handoff
        if (handoff >= 0) {
            PlayerActivity.handoff = -1
            web.evaluateJavascript("window.HomeTV && HomeTV.playAt($handoff)", null)
        }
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

        /** Finds the live broadcast and opens it in the TV's (or phone's) YouTube app. */
        @JavascriptInterface
        fun openYouTube(url: String, id: String) {
            io.execute {
                val vid = try {
                    Probe.resolveYT(url)
                } catch (e: Exception) {
                    ""
                }
                main.post {
                    if (vid.isEmpty()) {
                        web.evaluateJavascript("HomeTV._cb(" + JSONObject.quote(id) + ",false,'not live')", null)
                        return@post
                    }
                    val result = if (launchYouTube(vid)) "opened" else "noapp"
                    web.evaluateJavascript("HomeTV._cb(" + JSONObject.quote(id) + ",true," + JSONObject.quote(result) + ")", null)
                }
            }
        }

        @JavascriptInterface
        fun play(json: String, index: Int) {
            val arr = JSONArray(json)
            val list = ArrayList<PlayerActivity.Channel>()
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                list.add(
                    PlayerActivity.Channel(
                        o.optString("name"), o.optString("url"), o.optString("logo"),
                        o.optString("ua"), o.optString("ref")
                    )
                )
            }
            main.post {
                PlayerActivity.channels = list
                startActivity(Intent(this@MainActivity, PlayerActivity::class.java).putExtra("index", index))
            }
        }
    }

    private fun launchYouTube(videoId: String): Boolean {
        val uri = Uri.parse("https://www.youtube.com/watch?v=$videoId")
        // YouTube for Android TV, then YouTube for phones, then anything that opens YouTube links
        for (pkg in listOf("com.google.android.youtube.tv", "com.google.android.youtube", null)) {
            try {
                val i = Intent(Intent.ACTION_VIEW, uri)
                if (pkg != null) i.setPackage(pkg)
                startActivity(i)
                return true
            } catch (_: ActivityNotFoundException) {
            } catch (_: Exception) {
            }
        }
        return false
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
