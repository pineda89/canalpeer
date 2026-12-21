package com.canalpeer.tv

const val HIDE_AFTER_MS = 4_000L

/** When the controls show: for a while after the last touch or key, and always while paused. */
class Controls(private val now: () -> Long) {
    private var touchedAt: Long? = null
    private var hidden = false // on purpose: wins over a pause, until the next touch

    fun touched() {
        touchedAt = now()
        hidden = false
    }

    fun hide() {
        hidden = true
    }

    fun visible(paused: Boolean): Boolean {
        if (hidden) return false
        val at = touchedAt ?: return paused
        return paused || now() - at <= HIDE_AFTER_MS
    }
}

enum class Back { HIDE_CONTROLS, CALLER, LAUNCHER, GUIDE, FULLSCREEN }

/**
 * Back closes the controls first. With the guide over the video it goes back to full
 * screen, and a channel picked in the guide goes back to the guide (the loop is by
 * design: Stop is the way out). Otherwise it returns to whatever opened the link:
 * only a waiting update sends the viewer to the launcher, where it is offered.
 */
fun backAction(controlsShown: Boolean, updateWaiting: Boolean, guideShown: Boolean = false, fromGuide: Boolean = false) = when {
    controlsShown -> Back.HIDE_CONTROLS
    guideShown -> Back.FULLSCREEN
    fromGuide -> Back.GUIDE
    updateWaiting -> Back.LAUNCHER
    else -> Back.CALLER
}

enum class UpDown { SEEK, ZAP, NONE }

/** Full screen on a TV: a movie seeks, a live channel picked from a list zaps through it. */
fun upDownAction(vod: Boolean, inContext: Boolean) = when {
    vod -> UpDown.SEEK
    inContext -> UpDown.ZAP
    else -> UpDown.NONE
}

enum class Ok { CONTROLS, GUIDE }

/** A movie keeps its seek controls on OK; a live channel opens the guide. */
fun okAction(vod: Boolean) = if (vod) Ok.CONTROLS else Ok.GUIDE

enum class Control { PLAY_PAUSE, AUDIO, INFO, STOP, SETTINGS }

/** The over-video controls and the row under the guide's mini video press the same handlers. */
fun controlFor(viewId: Int): Control? = when (viewId) {
    R.id.playPause, R.id.guide_play_pause -> Control.PLAY_PAUSE
    R.id.audioButton, R.id.guide_audio -> Control.AUDIO
    R.id.infoButton, R.id.guide_info_button -> Control.INFO
    R.id.stop, R.id.guide_stop -> Control.STOP
    R.id.settingsButton, R.id.guide_settings -> Control.SETTINGS
    else -> null
}
