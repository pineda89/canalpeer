package com.canalpeer.tv

enum class Overlay { NONE, RESOLVING, SEARCHING, LOADING, PAUSED, STALLED, RECONNECTING, FAILED, HUNG }

/** What the player screen tells the viewer, from the core phase and the player state. */
fun overlayFor(phase: String, paused: Boolean, buffering: Boolean, everReady: Boolean, bufferingMs: Long, unansweredMs: Long = 0): Overlay = when {
    phase == "failed" -> Overlay.FAILED
    unansweredMs >= HUNG_MS -> Overlay.HUNG
    phase == "resolving" -> Overlay.RESOLVING
    phase == "searching" -> Overlay.SEARCHING
    paused -> Overlay.PAUSED
    buffering && !everReady -> Overlay.LOADING
    buffering && phase == "stalled" -> Overlay.STALLED
    // Only while the picture is actually stopped, and not for sub-second hiccups:
    // the message would alarm more than the blip.
    buffering && (phase == "reconnecting" || bufferingMs > 2_000) -> Overlay.RECONNECTING
    else -> Overlay.NONE
}

const val STUCK_MS = 8_000L

/**
 * How long the player may leave a message unanswered before the viewer is told
 * to restart the device. Measured on a Fire TV up for 18 days: the system never
 * returned from creating the video decoder, in any app, until it was restarted.
 */
const val HUNG_MS = 20_000L

/**
 * How long the player's own thread has been silent: it hands every message back
 * at once unless a system call it made never returned.
 */
class Ping(private val now: () -> Long) {
    // When the message the player has not answered yet was sent; 0 with none out.
    @Volatile private var sentAt = 0L

    /** A new player: the last one's unanswered message says nothing of this one. */
    fun reset() { sentAt = 0 }

    /** send posts a message to the player's thread, which runs answered when it gets to it. */
    fun unansweredMs(send: (answered: () -> Unit) -> Unit): Long {
        // Read once: the answer comes on the player's thread, even before send
        // returns, and a second read would then count from 0, hours of silence.
        val sent = sentAt
        if (sent != 0L) return now() - sent
        sentAt = now()
        send { sentAt = 0 }
        return 0
    }
}

/**
 * Measured on a Fire TV: the player can sit in BUFFERING for a minute while data
 * waits in the core. Reopen only when there is data to read, at most every STUCK_MS.
 */
fun shouldReopen(phase: String, queuedMs: Long, stuckMs: Long, sinceLastReopenMs: Long): Boolean =
    phase == "playing" && queuedMs > 0 && stuckMs >= STUCK_MS && sinceLastReopenMs >= STUCK_MS
