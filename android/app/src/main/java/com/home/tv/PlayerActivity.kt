package com.home.tv

import android.app.Activity
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.GestureDetector
import android.view.Gravity
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.View
import android.view.WindowManager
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
import org.json.JSONArray
import org.json.JSONObject
import kotlin.math.abs

/**
 * Full-screen TV player.
 * TV remote: ▲ / ▼ (or CH+ / CH-) change channel. OK shows the buttons ⏮ ⏯ ⏹ ⏭.
 * Back returns to the list. Phone: swipe up / down to change channel, tap for the buttons.
 */
@OptIn(UnstableApi::class)
class PlayerActivity : Activity() {

    data class Channel(val name: String, val url: String, val logo: String, val ua: String, val ref: String)

    companion object {
        const val DEFAULT_UA =
            "Mozilla/5.0 (Linux; Android 10) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36"
        var channels: List<Channel> = emptyList()
        var lastPlayed: String? = null
        var handoff = -1 // index of a YouTube channel the screen should open instead
        private val okUrls = ArrayList<String>()
        private val badUrls = ArrayList<String>()

        /** {"ok":[...], "bad":[...]} of channels tried in the player, then cleared */
        fun takeReport(): String? {
            if (okUrls.isEmpty() && badUrls.isEmpty()) return null
            val o = JSONObject().put("ok", JSONArray(okUrls)).put("bad", JSONArray(badUrls))
            okUrls.clear(); badUrls.clear()
            return o.toString()
        }
    }

    private var player: ExoPlayer? = null
    private lateinit var playerView: PlayerView
    private lateinit var info: TextView
    private lateinit var errorBox: TextView
    private lateinit var controls: LinearLayout
    private lateinit var btnPlay: TextView
    private var index = 0
    private var stopped = false
    private val badThisSession = HashSet<String>()
    private val handler = Handler(Looper.getMainLooper())
    private val hideInfo = Runnable { info.visibility = View.GONE }
    private val hideControls = Runnable {
        if (errorBox.visibility != View.VISIBLE && !stopped) controls.visibility = View.GONE
    }
    private val timeout = Runnable { showError() }

    private val listener = object : Player.Listener {
        override fun onPlaybackStateChanged(state: Int) {
            if (state == Player.STATE_READY) {
                handler.removeCallbacks(timeout)
                errorBox.visibility = View.GONE
                channels.getOrNull(index)?.let {
                    lastPlayed = toJson(it)
                    if (!okUrls.contains(it.url)) okUrls.add(it.url)
                }
            }
        }

        override fun onIsPlayingChanged(isPlaying: Boolean) {
            btnPlay.text = if (isPlaying) "⏸" else "▶"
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
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON or WindowManager.LayoutParams.FLAG_FULLSCREEN)
        hideSystemBars()

        val root = FrameLayout(this)
        root.setBackgroundColor(Color.BLACK)

        playerView = PlayerView(this)
        playerView.useController = false
        playerView.keepScreenOn = true
        playerView.isFocusable = false
        root.addView(playerView, FrameLayout.LayoutParams(-1, -1))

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
        errorBox.text = "😕 This channel is not working right now.\n\nPress ⏭ or ▼ for the next channel"
        errorBox.visibility = View.GONE
        val errLp = FrameLayout.LayoutParams(-2, -2, Gravity.CENTER)
        errLp.bottomMargin = dp(90)
        root.addView(errorBox, errLp)

        // ⏮ ⏯ ⏹ ⏭ buttons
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
                // let the focused button handle OK
            }
            KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_DPAD_RIGHT -> {
                if (!controlsShown) {
                    showControls(true); return true
                }
                handler.removeCallbacks(hideControls)
                handler.postDelayed(hideControls, 5000)
            }
        }
        return super.dispatchKeyEvent(event)
    }

    private fun move(step: Int) {
        play(index + step, step)
    }

    private fun play(i: Int, step: Int = 0) {
        val n = channels.size
        if (n == 0) return
        var target = ((i % n) + n) % n
        if (step != 0) {
            // skip channels that already failed in this session
            var k = 0
            while (k < n && badThisSession.contains(channels[target].url)) {
                target = (((target + step) % n) + n) % n; k++
            }
        }
        index = target
        val ch = channels[index]

        if (ch.url.startsWith("yt:")) {
            // YouTube channels are shown by the app's screen, not this player
            handoff = index
            finish()
            return
        }

        stopped = false
        errorBox.visibility = View.GONE
        showInfo()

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
        btnPlay.text = "⏸"

        handler.removeCallbacks(timeout)
        handler.postDelayed(timeout, 25000)
    }

    private fun togglePlay() {
        if (stopped) {
            play(index); return
        }
        val p = player ?: return
        if (p.isPlaying) p.pause() else p.play()
    }

    private fun stopPlayback() {
        handler.removeCallbacks(timeout)
        player?.stop()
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
        val ch = channels.getOrNull(index) ?: return
        info.text = if (channels.size > 1) "${index + 1}/${channels.size}   ${ch.name}" else ch.name
        info.visibility = View.VISIBLE
        handler.removeCallbacks(hideInfo)
        handler.postDelayed(hideInfo, 4000)
    }

    private fun showError() {
        handler.removeCallbacks(timeout)
        player?.stop()
        channels.getOrNull(index)?.let {
            badThisSession.add(it.url)
            if (!badUrls.contains(it.url)) badUrls.add(it.url)
        }
        errorBox.text = "😕 This channel is not working right now.\n\nPress ⏭ or ▼ for the next channel"
        errorBox.visibility = View.VISIBLE
        btnPlay.text = "▶"
        info.visibility = View.VISIBLE
        handler.removeCallbacks(hideInfo)
        controls.visibility = View.VISIBLE
        controls.getChildAt(3).requestFocus() // focus "next"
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
