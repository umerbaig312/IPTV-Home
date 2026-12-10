package com.home.tv

import org.json.JSONArray
import org.json.JSONObject
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.util.concurrent.Callable
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/**
 * Finds out which channels work (same rules as the PC app):
 * open the playlist, pick a quality, open that, and download the start of the first video piece.
 * Also finds the current live broadcast of official YouTube channels ("yt:" links).
 */
object Probe {
    private val pool = Executors.newFixedThreadPool(24)
    private const val UA =
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

    /** [{u,ua,ref},...] -> [{ok,h},...] as JSON text */
    fun checkAll(json: String): String {
        val arr = JSONArray(json)
        val tasks = (0 until arr.length()).map { i ->
            val o = arr.getJSONObject(i)
            Callable { check(o.optString("u"), o.optString("ua"), o.optString("ref")) }
        }
        val results = tasks.map { pool.submit(it) }.map {
            try {
                it.get(30, TimeUnit.SECONDS)
            } catch (e: Exception) {
                intArrayOf(0, 0)
            }
        }
        // If everything failed, maybe the internet is down: report "unknown" (error) instead.
        if (results.size >= 5 && results.none { it[0] == 1 } && !online()) throw Exception("offline")
        val out = JSONArray()
        for (r in results) out.put(JSONObject().put("ok", r[0] == 1).put("h", r[1]))
        return out.toString()
    }

    /** returns [ok(1/0), height] */
    private fun check(u: String, ua: String, ref: String): IntArray {
        if (u.startsWith("yt:")) return intArrayOf(if (resolveYT(u).isNotEmpty()) 1 else 0, 0)
        val deadline = System.currentTimeMillis() + 12000
        try {
            var r = get(u, ua, ref, 2 shl 20, null, deadline) ?: return intArrayOf(0, 0)
            if (!r.isPlaylist) return intArrayOf(1, 0)
            var text = r.text
            var height = 0
            if (text.contains("#EXT-X-STREAM-INF")) {
                val lines = text.replace("\r\n", "\n").split("\n")
                var first = ""
                for (i in lines.indices) {
                    val l = lines[i].trim()
                    if (!l.startsWith("#EXT-X-STREAM-INF")) continue
                    Regex("RESOLUTION=\\d+x(\\d+)").find(l)?.let { m ->
                        val h = m.groupValues[1].toIntOrNull() ?: 0
                        if (h > height) height = h
                    }
                    for (j in i + 1 until lines.size) {
                        val n = lines[j].trim()
                        if (n.isNotEmpty() && !n.startsWith("#")) {
                            if (first.isEmpty()) first = n
                            break
                        }
                    }
                }
                if (first.isEmpty()) return intArrayOf(0, 0)
                r = get(URL(r.finalUrl, first).toString(), ua, ref, 2 shl 20, null, deadline) ?: return intArrayOf(0, 0)
                if (!r.isPlaylist) return intArrayOf(0, 0)
                text = r.text
            }
            if (text.contains("SAMPLE-AES") || text.contains("skd://") || text.contains("urn:uuid:")) return intArrayOf(0, 0)
            val seg = text.split("\n").map { it.trim() }.firstOrNull { it.isNotEmpty() && !it.startsWith("#") }
                ?: return intArrayOf(0, 0)
            get(URL(r.finalUrl, seg).toString(), ua, ref, 4096, "bytes=0-4095", deadline) ?: return intArrayOf(0, 0)
            return intArrayOf(1, height)
        } catch (e: Exception) {
            return intArrayOf(0, 0)
        }
    }

    private class Res(val text: String, val finalUrl: URL, val isPlaylist: Boolean)

    private fun get(start: String, ua: String, ref: String, limit: Int, range: String?, deadline: Long): Res? {
        var address = start
        for (hop in 0 until 6) {
            val left = (deadline - System.currentTimeMillis()).toInt()
            if (left <= 0) return null
            val c = URL(address).openConnection() as HttpURLConnection
            c.instanceFollowRedirects = false
            c.connectTimeout = minOf(left, 8000)
            c.readTimeout = minOf(left, 8000)
            c.setRequestProperty("User-Agent", ua.ifBlank { UA })
            if (ref.isNotBlank()) {
                c.setRequestProperty("Referer", ref)
                try {
                    val ru = URL(ref); c.setRequestProperty("Origin", ru.protocol + "://" + ru.host)
                } catch (_: Exception) {
                }
            }
            if (range != null) c.setRequestProperty("Range", range)
            try {
                val code = c.responseCode
                if (code in 300..399) {
                    val loc = c.getHeaderField("Location") ?: return null
                    address = URL(URL(address), loc).toString()
                    continue
                }
                if (code >= 400) return null
                c.inputStream.use { input ->
                    // read a small first piece: live audio/video never ends, playlists are small text
                    val first = readSome(input, minOf(limit, 16 * 1024))
                    if (first.isEmpty()) return null
                    val ct = (c.contentType ?: "").lowercase()
                    val path = c.url.path.lowercase()
                    val head = String(first, 0, minOf(first.size, 64), Charsets.UTF_8).trimStart('\uFEFF')
                    val isPl = ct.contains("mpegurl") || path.endsWith(".m3u8") || path.endsWith(".m3u") ||
                        (!ct.startsWith("video/") && !ct.startsWith("audio/") && head.startsWith("#EXTM3U"))
                    if (!isPl) return Res("", c.url, false)
                    if (!head.contains("#EXTM3U")) return null
                    val rest = if (first.size >= minOf(limit, 16 * 1024)) readSome(input, limit - first.size) else ByteArray(0)
                    return Res(String(first + rest, Charsets.UTF_8), c.url, true)
                }
            } finally {
                c.disconnect()
            }
        }
        return null
    }

    /** reads up to [limit] bytes without closing the stream */
    private fun readSome(input: InputStream, limit: Int): ByteArray {
        if (limit <= 0) return ByteArray(0)
        val buf = ByteArray(minOf(limit, 64 * 1024))
        val out = java.io.ByteArrayOutputStream()
        while (out.size() < limit) {
            val n = input.read(buf, 0, minOf(buf.size, limit - out.size()))
            if (n < 0) break
            out.write(buf, 0, n)
        }
        return out.toByteArray()
    }

    private fun readUpTo(input: InputStream, limit: Int): ByteArray = input.use {
        val buf = ByteArray(minOf(limit, 64 * 1024))
        val out = java.io.ByteArrayOutputStream()
        while (out.size() < limit) {
            val n = it.read(buf, 0, minOf(buf.size, limit - out.size()))
            if (n < 0) break
            out.write(buf, 0, n)
        }
        out.toByteArray()
    }

    fun online(): Boolean {
        for (u in listOf("https://www.gstatic.com/generate_204", "http://www.msftconnecttest.com/connecttest.txt", "https://iptv-org.github.io/")) {
            try {
                val c = URL(u).openConnection() as HttpURLConnection
                c.connectTimeout = 6000; c.readTimeout = 6000
                val code = c.responseCode
                c.disconnect()
                if (code < 500) return true
            } catch (_: Exception) {
            }
        }
        return false
    }

    // ---------------- YouTube live ----------------

    private val ytCache = ConcurrentHashMap<String, Pair<String, Long>>()
    private val canonicalRe = Regex("<link rel=\"canonical\" href=\"https://www\\.youtube\\.com/watch\\?v=([\\w-]{11})\"")
    private val videoRe = Regex("\"videoRenderer\":\\{\"videoId\":\"([\\w-]{11})\"")
    private val ownerRe = Regex("\"ownerText\":\\{\"runs\":\\[\\{\"text\":\"((?:[^\"\\\\]|\\\\.)*)\"")
    private val liveHints = listOf("\"isLiveNow\":true", "\"isLive\":true", "\"style\":\"LIVE\"", "BADGE_STYLE_TYPE_LIVE_NOW")

    /** "yt:@handle1,@handle2|search words|Official Name" -> live video id or "" */
    fun resolveYT(u: String): String {
        if (u.startsWith("ytv:")) return u.removePrefix("ytv:") // one video: nothing to look up
        ytCache[u]?.let { if (System.currentTimeMillis() - it.second < 20 * 60 * 1000) return it.first }
        val parts = u.removePrefix("yt:").split("|")
        val handles = parts[0].split(",").map { it.trim() }.filter { it.isNotEmpty() }
        val query = parts.getOrElse(1) { "" }.trim()
        val owner = parts.getOrElse(2) { "" }.trim()
        var id = ""
        for (h in handles) {
            id = liveFromHandle(h)
            if (id.isNotEmpty()) break
        }
        if (id.isEmpty() && query.isNotEmpty()) id = liveFromSearch(query, owner)
        ytCache[u] = Pair(id, System.currentTimeMillis())
        return id
    }

    private fun ytGet(page: String): String {
        return try {
            val c = URL(page).openConnection() as HttpURLConnection
            c.connectTimeout = 10000; c.readTimeout = 15000
            c.setRequestProperty("User-Agent", UA)
            c.setRequestProperty("Accept-Language", "en-US,en;q=0.8")
            c.setRequestProperty("Cookie", "CONSENT=YES+1; SOCS=CAI")
            if (c.responseCode != 200) return ""
            String(readUpTo(c.inputStream, 6 shl 20), Charsets.UTF_8)
        } catch (e: Exception) {
            ""
        }
    }

    private fun liveFromHandle(handle: String): String {
        val h = URLEncoder.encode(handle.removePrefix("@"), "UTF-8")
        val page = ytGet("https://www.youtube.com/@$h/live")
        if (page.isEmpty()) return ""
        val m = canonicalRe.find(page) ?: return ""
        return if (liveHints.any { page.contains(it) }) m.groupValues[1] else ""
    }

    private fun liveFromSearch(query: String, owner: String): String {
        val page = ytGet("https://www.youtube.com/results?search_query=" + URLEncoder.encode(query, "UTF-8") + "&sp=EgJAAQ%253D%253D")
        if (page.isEmpty()) return ""
        val want = norm(owner)
        val hits = videoRe.findAll(page).take(25).toList()
        for ((i, hit) in hits.withIndex()) {
            val id = hit.groupValues[1]
            if (want.isEmpty()) return id
            val end = if (i + 1 < hits.size) hits[i + 1].range.first else page.length
            val block = page.substring(hit.range.first, end)
            val om = ownerRe.find(block) ?: continue
            val name = try {
                JSONArray("[\"" + om.groupValues[1] + "\"]").getString(0)
            } catch (e: Exception) {
                om.groupValues[1]
            }
            val n = norm(name)
            if (n == want || n.startsWith(want)) return id
        }
        return ""
    }

    private fun norm(s: String): String {
        val folded = java.text.Normalizer.normalize(s.lowercase(), java.text.Normalizer.Form.NFD)
        return folded.filter { it in 'a'..'z' || it in '0'..'9' }
    }
}
