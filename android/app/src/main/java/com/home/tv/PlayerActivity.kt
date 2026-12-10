package com.home.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.GestureDetector
import android.view.Gravity
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.annotation.OptIn
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.PlayerView
import androidx.webkit.WebViewAssetLoader
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors
import kotlin.math.abs

/**
 * Full-screen TV player. Runs in its own process (":player") so it has its own memory.
 * Normal channels play in ExoPlayer; YouTube channels play in YouTube's official player
 * (a small page with nothing else on it). Both are controlled the same way:
 * ▲ / ▼ (or CH+ / CH-) change channel, OK shows ⏮ ⏯ ⏹ ⏭, Back returns to the list.
 * Phone: swipe up / down to change channel, tap for the buttons.
 */
@OptIn(UnstableApi::class)
class PlayerActivity : Activity() {

    data class Channel(val name: String, val url: String, val logo: String, val ua: String, val ref: String)

    companion object {
        const val DEFAULT_UA =
            "Mozilla/5.0 (Linux; Android 10) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36"
        private var webDirSet = false

        /** The channel list can be big, so it is handed over in a file. */
        fun writeList(a: Activity, json: String): String {
            val f = File(a.cacheDir, "player-list.json")
            f.writeText(json)
            return f.absolutePath
        }
    }

    private var channels: List<Channel> = emptyList()
    private val okUrls = ArrayList<String>()
    private val badUrls = ArrayList<String>()
    private var lastPlayed: String? = null

    private var player: ExoPlayer? = null
    private lateinit var playerView: PlayerView
    private lateinit var ytHolder: FrameLayout
    private lateinit var info: TextView
    private lateinit var errorBox: TextView
    private lateinit var controls: LinearLayout
    private lateinit var btnPlay: TextView
    private var index = 0
    private var stopped = false
    private val badThisSession = HashSet<String>()
    private val handler = Handler(Looper.getMainLooper())
    private val io = Executors.newSingleThreadExecutor()

    // YouTube
    private var ytWeb: WebView? = null
    private var ytReady = false
    private var pendingVid: String? = null
    private var currentVid = ""
    private var playToken = 0

    private val hideInfo = Runnable { info.visibility = View.GONE }
    private val hideControls = Runnable {
        if (errorBox.visibility != View.VISIBLE && !stopped) controls.visibility = View.GONE
    }
    private val timeout = Runnable { showError() }

    private fun isYT(c: Channel?) = c != null && (c.url.startsWith("yt:") || c.url.startsWith("ytv:"))
    private fun isVideo(c: Channel?) = c != null && c.url.startsWith("ytv:") // an episode, not a live channel
    private fun current(): Channel? = channels.getOrNull(index)

    private val listener = object : Player.Listener {
        override fun onPlaybackStateChanged(state: Int) {
            if (state == Player.STATE_READY) markPlaying()
        }

        override fun onIsPlayingChanged(isPlaying: Boolean) {
            if (!isYT(current())) btnPlay.text = if (isPlaying) "⏸" else "▶"
        }

        override fun onPlayerError(error: PlaybackException) {
            val p = player
            if (error.errorCode == PlaybackException.ERROR_CODE_BEHIND_LIVE_WINDOW && p != null) {
                p.seekToDefaultPosition()
                p.prepare()
                return
            }
            showError()
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // This process has its own WebView data folder (required for a second process).
        if (Build.VERSION.SDK_INT >= 28 && !webDirSet) {
            try {
                WebView.setDataDirectorySuffix("player")
            } catch (_: Exception) {
            }
            webDirSet = true
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON or WindowManager.LayoutParams.FLAG_FULLSCREEN)
        hideSystemBars()
        channels = readList(intent.getStringExtra("file"))

        val root = FrameLayout(this)
        root.setBackgroundColor(Color.BLACK)

        playerView = PlayerView(this)
        playerView.useController = false
        playerView.keepScreenOn = true
        playerView.isFocusable = false
        root.addView(playerView, FrameLayout.LayoutParams(-1, -1))

        ytHolder = FrameLayout(this)
        ytHolder.visibility = View.GONE
        ytHolder.isFocusable = false
        ytHolder.descendantFocusability = ViewGroup.FOCUS_BLOCK_DESCENDANTS
        root.addView(ytHolder, FrameLayout.LayoutParams(-1, -1))

        info = TextView(this)
        info.setTextColor(Color.WHITE)
        info.setTextSize(TypedValue.COMPLEX_UNIT_SP, 26f)
        info.background = rounded("#CC0B1020", 14)
        info.setPadding(dp(20), dp(12), dp(20), dp(12))
        val infoLp = FrameLayout.LayoutParams(-2, -2, Gravity.TOP or Gravity.START)
        infoLp.setMargins(dp(24), dp(24), dp(24), 0)
        root.addView(info, infoLp)

        errorBox = TextView(this)
        errorBox.setTextColor(Color.WHITE)
        errorBox.setTextSize(TypedValue.COMPLEX_UNIT_SP, 24f)
        errorBox.gravity = Gravity.CENTER
        errorBox.background = rounded("#E60B1020", 20)
        errorBox.setPadding(dp(28), dp(22), dp(28), dp(22))
        errorBox.visibility = View.GONE
        val errLp = FrameLayout.LayoutParams(-2, -2, Gravity.CENTER)
        errLp.bottomMargin = dp(90)
        root.addView(errorBox, errLp)

        controls = LinearLayout(this)
        controls.orientation = LinearLayout.HORIZONTAL
        controls.gravity = Gravity.CENTER_VERTICAL
        controls.background = rounded("#C70B1020", 44)
        controls.setPadding(dp(10), dp(8), dp(10), dp(8))
        val bPrev = makeButton("⏮", 64) { move(-1) }
        btnPlay = makeButton("⏸", 76) { togglePlay() }
        val bStop = makeButton("⏹", 64) { stopPlayback() }
        val bNext = makeButton("⏭", 64) { move(1) }
        controls.addView(bPrev); controls.addView(btnPlay); controls.addView(bStop); controls.addView(bNext)
        val ctlLp = FrameLayout.LayoutParams(-2, -2, Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL)
        ctlLp.bottomMargin = dp(36)
        root.addView(controls, ctlLp)
        controls.visibility = View.GONE

        setContentView(root)

        val gestures = GestureDetector(this, object : GestureDetector.SimpleOnGestureListener() {
            override fun onFling(e1: MotionEvent?, e2: MotionEvent, vx: Float, vy: Float): Boolean {
                if (e1 == null) return false
                val dy = e2.y - e1.y
                if (abs(dy) > dp(80) && abs(dy) > abs(e2.x - e1.x)) {
                    move(if (dy < 0) 1 else -1)
                    return true
                }
                return false
            }

            override fun onSingleTapConfirmed(e: MotionEvent): Boolean {
                if (controls.visibility == View.VISIBLE) controls.visibility = View.GONE else showControls(false)
                return true
            }
        })
        root.setOnTouchListener { _, ev -> gestures.onTouchEvent(ev); true }

        index = intent.getIntExtra("index", 0)
    }

    private fun readList(path: String?): List<Channel> {
        if (path == null) return emptyList()
        return try {
            val arr = JSONArray(File(path).readText())
            (0 until arr.length()).map {
                val o = arr.getJSONObject(it)
                Channel(o.optString("name"), o.optString("url"), o.optString("logo"), o.optString("ua"), o.optString("ref"))
            }
        } catch (e: Exception) {
            emptyList()
        }
    }

    override fun onStart() {
        super.onStart()
        if (channels.isEmpty()) {
            finish()
            return
        }
        if (!stopped) play(index)
    }

    override fun onStop() {
        super.onStop()
        handler.removeCallbacks(timeout)
        player?.release()
        player = null
        playerView.player = null
        ytWeb?.let { if (ytReady) it.evaluateJavascript("stopVideo()", null) }
    }

    override fun onDestroy() {
        io.shutdownNow()
        ytWeb?.let {
            ytHolder.removeView(it)
            it.destroy()
        }
        ytWeb = null
        super.onDestroy()
    }

    /** Tell the channel screen what was played and what didn't work. */
    override fun finish() {
        val report = JSONObject().put("ok", JSONArray(okUrls)).put("bad", JSONArray(badUrls)).toString()
        setResult(RESULT_OK, Intent().putExtra("last", lastPlayed ?: "").putExtra("report", report))
        super.finish()
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) hideSystemBars()
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (event.action != KeyEvent.ACTION_DOWN) return super.dispatchKeyEvent(event)
        val controlsShown = controls.visibility == View.VISIBLE
        when (event.keyCode) {
            KeyEvent.KEYCODE_DPAD_UP, KeyEvent.KEYCODE_PAGE_UP, KeyEvent.KEYCODE_CHANNEL_DOWN -> {
                move(-1); return true
            }
            KeyEvent.KEYCODE_DPAD_DOWN, KeyEvent.KEYCODE_PAGE_DOWN, KeyEvent.KEYCODE_CHANNEL_UP -> {
                move(1); return true
            }
            KeyEvent.KEYCODE_MEDIA_NEXT -> { move(1); return true }
            KeyEvent.KEYCODE_MEDIA_PREVIOUS -> { move(-1); return true }
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_MEDIA_PLAY, KeyEvent.KEYCODE_MEDIA_PAUSE -> {
                togglePlay(); showControls(false); return true
            }
            KeyEvent.KEYCODE_MEDIA_STOP -> { stopPlayback(); return true }
            KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> {
                if (!controlsShown) {
                    showControls(true); return true
                }
                handler.removeCallbacks(hideControls)
                handler.postDelayed(hideControls, 5000)
            }
            KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_DPAD_RIGHT -> {
                // episodes: ◀ ▶ jump back / forward 15 seconds
                if (!controlsShown && isVideo(current()) && errorBox.visibility != View.VISIBLE) {
                    val back = event.keyCode == KeyEvent.KEYCODE_DPAD_LEFT
                    ytWeb?.evaluateJavascript("seekBy(" + (if (back) -15 else 15) + ")", null)
                    info.text = if (back) "⏪ 15 seconds back" else "⏩ 15 seconds forward"
                    info.visibility = View.VISIBLE
                    handler.removeCallbacks(hideInfo)
                    handler.postDelayed(hideInfo, 1500)
                    return true
                }
                if (!controlsShown) {
                    showControls(true); return true
                }
                handler.removeCallbacks(hideControls)
                handler.postDelayed(hideControls, 5000)
            }
        }
        return super.dispatchKeyEvent(event)
    }

    private fun move(step: Int) = play(index + step, step)

    private fun play(i: Int, step: Int = 0) {
        val n = channels.size
        if (n == 0) return
        var target = ((i % n) + n) % n
        if (step != 0) {
            var k = 0
            while (k < n && badThisSession.contains(channels[target].url)) {
                target = (((target + step) % n) + n) % n; k++
            }
        }
        index = target
        val ch = channels[index]
        playToken++
        stopped = false
        errorBox.visibility = View.GONE
        btnPlay.text = "⏸"
        showInfo()
        handler.removeCallbacks(timeout)
        handler.postDelayed(timeout, if (isYT(ch)) 35000L else 25000L)

        if (isYT(ch)) {
            playYouTube(ch, playToken)
            return
        }
        hideYouTube()
        playerView.visibility = View.VISIBLE

        val http = DefaultHttpDataSource.Factory()
            .setUserAgent(ch.ua.ifBlank { DEFAULT_UA })
            .setAllowCrossProtocolRedirects(true)
            .setConnectTimeoutMs(15000)
            .setReadTimeoutMs(20000)
        if (ch.ref.isNotBlank()) {
            val headers = HashMap<String, String>()
            headers["Referer"] = ch.ref
            val ref = Uri.parse(ch.ref)
            if (ref.scheme != null && ref.host != null) headers["Origin"] = ref.scheme + "://" + ref.host
            http.setDefaultRequestProperties(headers)
        }
        val p = player ?: ExoPlayer.Builder(this).build().also {
            player = it
            playerView.player = it
            it.addListener(listener)
        }
        val item = MediaItem.Builder().setUri(ch.url)
        val path = (Uri.parse(ch.url).path ?: "").lowercase()
        when {
            path.endsWith(".mpd") -> item.setMimeType(MimeTypes.APPLICATION_MPD)
            path.endsWith(".mp4") || path.endsWith(".mkv") || path.endsWith(".mp3") ||
                path.endsWith(".aac") || path.endsWith(".ts") -> Unit
            else -> item.setMimeType(MimeTypes.APPLICATION_M3U8)
        }
        p.stop()
        p.setMediaSource(DefaultMediaSourceFactory(http).createMediaSource(item.build()))
        p.prepare()
        p.playWhenReady = true
    }

    private fun markPlaying() {
        handler.removeCallbacks(timeout)
        errorBox.visibility = View.GONE
        current()?.let {
            lastPlayed = toJson(it)
            if (!okUrls.contains(it.url)) okUrls.add(it.url)
            badUrls.remove(it.url)
        }
    }

    // ---------------- YouTube ----------------

    private fun playYouTube(ch: Channel, token: Int) {
        player?.stop()
        playerView.visibility = View.INVISIBLE
        val w = ensureYtWeb()
        ytHolder.visibility = View.VISIBLE
        if (ytReady) w.evaluateJavascript("stopVideo()", null)
        currentVid = ""
        io.execute {
            val vid = try {
                Probe.resolveYT(ch.url)
            } catch (e: Exception) {
                ""
            }
            handler.post {
                if (token != playToken || isFinishing) return@post
                if (vid.isEmpty()) {
                    showError(); return@post
                }
                currentVid = vid
                val web = ensureYtWeb()
                if (ytReady) web.evaluateJavascript("loadVid(" + JSONObject.quote(vid) + ")", null) else pendingVid = vid
            }
        }
    }

    private fun hideYouTube() {
        ytWeb?.let { if (ytReady) it.evaluateJavascript("stopVideo()", null) }
        ytHolder.visibility = View.GONE
        currentVid = ""
    }

    @SuppressLint("SetJavaScriptEnabled", "JavascriptInterface")
    private fun ensureYtWeb(): WebView {
        ytWeb?.let { return it }
        val loader = WebViewAssetLoader.Builder()
            .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()
        val w = WebView(this)
        w.setBackgroundColor(Color.BLACK)
        w.isFocusable = false
        w.isFocusableInTouchMode = false
        w.settings.javaScriptEnabled = true
        w.settings.domStorageEnabled = true
        w.settings.mediaPlaybackRequiresUserGesture = false
        w.webViewClient = object : WebViewClient() {
            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? =
                loader.shouldInterceptRequest(request.url)

            // Out of memory: stop only the video, keep the app running
            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                try {
                    ytHolder.removeView(view)
                    view.destroy()
                } catch (_: Exception) {
                }
                ytWeb = null
                ytReady = false
                handler.post { if (isYT(current())) showError() }
                return true
            }
        }
        w.addJavascriptInterface(YtBridge(), "YtBridge")
        ytHolder.addView(w, FrameLayout.LayoutParams(-1, -1))
        ytReady = false
        w.loadUrl("https://appassets.androidplatform.net/assets/yt.html")
        ytWeb = w
        return w
    }

    inner class YtBridge {
        @JavascriptInterface
        fun ready() {
            handler.post {
                ytReady = true
                val v = pendingVid
                pendingVid = null
                if (v != null && isYT(current()) && v == currentVid) ytWeb?.evaluateJavascript("loadVid(" + JSONObject.quote(v) + ")", null)
            }
        }

        @JavascriptInterface
        fun state(s: Int) {
            handler.post {
                if (!isYT(current())) return@post
                when (s) {
                    1 -> { markPlaying(); btnPlay.text = "⏸" } // playing
                    2 -> btnPlay.text = "▶" // paused
                    0 -> if (stopped) Unit else if (isVideo(current())) showFinished() else showError() // ended
                }
            }
        }

        @JavascriptInterface
        fun error(code: Int) {
            handler.post { if (isYT(current()) && !stopped) showError() }
        }
    }

    // ---------------- buttons ----------------

    private fun togglePlay() {
        if (stopped) {
            play(index); return
        }
        if (isYT(current())) {
            ytWeb?.evaluateJavascript("togglePlay()", null); return
        }
        val p = player ?: return
        if (p.isPlaying) p.pause() else p.play()
    }

    private fun stopPlayback() {
        handler.removeCallbacks(timeout)
        playToken++
        player?.stop()
        ytWeb?.let { if (ytReady) it.evaluateJavascript("stopVideo()", null) }
        stopped = true
        btnPlay.text = "▶"
        errorBox.text = "⏹ Stopped\n\nPress ▶ to play again"
        errorBox.visibility = View.VISIBLE
        showControls(true)
        btnPlay.requestFocus()
    }

    private fun showControls(focus: Boolean) {
        controls.visibility = View.VISIBLE
        if (focus) btnPlay.requestFocus()
        showInfo()
        handler.removeCallbacks(hideControls)
        handler.postDelayed(hideControls, 5000)
    }

    private fun showInfo() {
        val ch = current() ?: return
        info.text = if (channels.size > 1) "${index + 1}/${channels.size}   ${ch.name}" else ch.name
        info.visibility = View.VISIBLE
        handler.removeCallbacks(hideInfo)
        handler.postDelayed(hideInfo, 4000)
    }

    private fun showError() {
        handler.removeCallbacks(timeout)
        player?.stop()
        val ch = current()
        if (isYT(ch)) ytWeb?.let { if (ytReady) it.evaluateJavascript("stopVideo()", null) }
        ch?.let {
            badThisSession.add(it.url)
            if (!badUrls.contains(it.url) && !okUrls.contains(it.url)) badUrls.add(it.url)
        }
        errorBox.text = if (isYT(ch) && currentVid.isNotEmpty())
            "😕 This channel didn't start.\n\nPress ⏭ or ▼ for the next channel"
        else if (isYT(ch))
            "😕 This channel is not live right now.\n\nPress ⏭ or ▼ for the next channel"
        else
            "😕 This channel is not working right now.\n\nPress ⏭ or ▼ for the next channel"
        errorBox.visibility = View.VISIBLE
        btnPlay.text = "▶"
        info.visibility = View.VISIBLE
        handler.removeCallbacks(hideInfo)
    }

    private fun showFinished() {
        handler.removeCallbacks(timeout)
        errorBox.text = "✅ Finished\n\nPress ⏭ or ▼ for the next one"
        errorBox.visibility = View.VISIBLE
        btnPlay.text = "▶"
    }

    private fun makeButton(label: String, sizeDp: Int, onClick: () -> Unit): TextView {
        val b = TextView(this)
        b.text = label
        b.setTextColor(Color.WHITE)
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, if (sizeDp > 70) 30f else 26f)
        b.gravity = Gravity.CENTER
        b.isFocusable = true
        b.isClickable = true
        val normal = if (sizeDp > 70) "#2F6BFF" else "#1F2A4D"
        b.background = circle(normal, false)
        b.setOnFocusChangeListener { v, has -> v.background = circle(normal, has) }
        b.setOnClickListener { onClick(); handler.removeCallbacks(hideControls); handler.postDelayed(hideControls, 5000) }
        val lp = LinearLayout.LayoutParams(dp(sizeDp), dp(sizeDp))
        lp.setMargins(dp(6), 0, dp(6), 0)
        b.layoutParams = lp
        return b
    }

    private fun circle(color: String, focused: Boolean): GradientDrawable {
        val d = GradientDrawable()
        d.shape = GradientDrawable.OVAL
        d.setColor(Color.parseColor(color))
        if (focused) d.setStroke(dp(4), Color.parseColor("#FFCC00"))
        return d
    }

    private fun rounded(color: String, radiusDp: Int): GradientDrawable {
        val d = GradientDrawable()
        d.cornerRadius = dp(radiusDp).toFloat()
        d.setColor(Color.parseColor(color))
        return d
    }

    @Suppress("DEPRECATION")
    private fun hideSystemBars() {
        window.decorView.systemUiVisibility = (View.SYSTEM_UI_FLAG_FULLSCREEN
            or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
            or View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
            or View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
            or View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
            or View.SYSTEM_UI_FLAG_LAYOUT_STABLE)
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    private fun toJson(c: Channel): String = JSONObject()
        .put("name", c.name).put("url", c.url).put("logo", c.logo).put("ua", c.ua).put("ref", c.ref)
        .toString()
}
