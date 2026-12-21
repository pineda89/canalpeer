package com.canalpeer.tv

import android.app.Activity
import android.os.Handler
import android.os.Looper
import kotlin.concurrent.thread
import mobile.Mobile
import org.json.JSONObject

private const val WAITING_EVERY_MS = 5_000L

/**
 * Polls Mobile.live while the guide or the player is resumed: each poll lets the
 * core refresh its stalest peer counts. Nothing polls while the app is paused.
 */
object LivePoll {
    /** Gets each poll's result on the main thread; the guide sets it while open. */
    var listener: ((LiveState, Map<String, Int>) -> Unit)? = null

    private val main = Handler(Looper.getMainLooper())
    private var resumed = 0
    private var busy = false
    private var rerun = false // asked while busy: the answer in flight may have had no listener to parse for
    private var dir = ""
    private var cacheDir = ""
    private val tick = object : Runnable {
        override fun run() {
            poll()
            main.postDelayed(this, LIVE_EVERY_MS)
        }
    }
    private val again = Runnable { poll() }

    fun resume(a: Activity) {
        dir = a.historyDir()
        cacheDir = a.cacheDir.absolutePath
        if (resumed++ == 0) tick.run()
    }

    fun pause() {
        if (--resumed == 0) {
            main.removeCallbacks(tick)
            main.removeCallbacks(again)
        }
    }

    fun poll() {
        if (busy) rerun = true
        if (busy || resumed == 0 || dir.isEmpty()) return
        busy = true
        thread {
            val json = Mobile.live(dir, cacheDir)
            // In the player nobody reads the result: the call only drives the core's refresh.
            val o = if (listener == null) null else try { JSONObject(json) } catch (e: Exception) { JSONObject() }
            val l = o?.let { parseLive(it) }
            val p = o?.let { parsePeers(it) }
            main.post {
                busy = false
                val delivered = l != null && p != null && listener != null
                if (l != null && p != null) listener?.invoke(l, p)
                if (rerun) {
                    rerun = false
                    if (!delivered) return@post poll() // parsed for nobody: the new listener still waits
                }
                // The first refresh lands within its 20 s budget: show it then, not at the next tick.
                if (l is LiveState.Waiting && resumed > 0) main.postDelayed(again, WAITING_EVERY_MS)
            }
        }
    }
}
