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

enum class Back { HIDE_CONTROLS, CALLER, LAUNCHER, GUIDE, STOP }

/**
 * Back closes the controls first. A playing channel goes full screen → guide with it in
 * the mini → stopped, back on the entry guide (whose Back leaves the app). Nothing playing
 * (a bad link): back to whatever opened it, or to the launcher when an update waits there.
 */
fun backAction(controlsShown: Boolean, updateWaiting: Boolean, guideShown: Boolean = false, playing: Boolean = false) = when {
    controlsShown -> Back.HIDE_CONTROLS
    playing && guideShown -> Back.STOP
    playing -> Back.GUIDE
    updateWaiting || guideShown -> Back.LAUNCHER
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

enum class Control { PLAY_PAUSE, AUDIO, SUBTITLES, PICTURE, INFO, STOP, SETTINGS }

/** The over-video controls and the row under the guide's mini video press the same handlers. */
fun controlFor(viewId: Int): Control? = when (viewId) {
    R.id.playPause, R.id.guide_play_pause -> Control.PLAY_PAUSE
    R.id.audioButton, R.id.guide_audio -> Control.AUDIO
    R.id.subtitlesButton, R.id.guide_subtitles -> Control.SUBTITLES
    R.id.pictureButton, R.id.guide_picture -> Control.PICTURE
    R.id.infoButton, R.id.guide_info_button -> Control.INFO
    R.id.stop, R.id.guide_stop -> Control.STOP
    R.id.settingsButton, R.id.guide_settings -> Control.SETTINGS
    else -> null
}
