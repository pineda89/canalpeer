package com.canalpeer.tv

import android.app.Activity
import android.os.Handler
import android.os.Looper
import kotlin.concurrent.thread
import mobile.Mobile

/**
 * Polls Mobile.live while the guide or the player is resumed: each poll lets the
 * core refresh its stalest peer counts. Nothing polls while the app is paused.
 */
private const val WAITING_EVERY_MS = 5_000L

object LivePoll {
    /** Gets each poll's result on the main thread; the guide sets it while open. */
    var listener: ((LiveState, Map<String, Int>) -> Unit)? = null

    private val main = Handler(Looper.getMainLooper())
    private var resumed = 0
    private var busy = false
    private var dir = ""
    private var cacheDir = ""
    private val tick = object : Runnable {
        override fun run() {
            poll()
            main.postDelayed(this, LIVE_EVERY_MS)
        }
    }

    fun resume(a: Activity) {
        dir = a.historyDir()
        cacheDir = a.cacheDir.absolutePath
        if (resumed++ == 0) tick.run()
    }

    fun pause() {
        if (--resumed == 0) main.removeCallbacks(tick)
    }

    fun poll() {
        if (busy || dir.isEmpty()) return
        busy = true
        thread {
            val json = Mobile.live(dir, cacheDir)
            val l = parseLive(json)
            val p = parsePeers(json)
            main.post {
                busy = false
                listener?.invoke(l, p)
                // The first refresh lands within its 20 s budget: show it then, not at the next tick.
                if (l is LiveState.Waiting && resumed > 0) main.postDelayed(::poll, WAITING_EVERY_MS)
            }
        }
    }
}
