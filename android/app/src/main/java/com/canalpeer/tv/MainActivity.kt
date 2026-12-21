package com.canalpeer.tv

import android.app.Activity
import android.content.Intent
import android.content.res.Configuration
import android.net.Uri
import android.os.Bundle
import android.view.KeyEvent
import android.view.View
import android.widget.TextView
import mobile.Mobile

/** Launcher screen: the guide, with Abrir enlace (type or paste an id, as the iPhone's) as its first entry. */
class MainActivity : Activity(), GuideHost {
    private lateinit var guide: GuideView
    private lateinit var settings: SettingsPanel
    private val onEngine = { settings.refresh() } // the setting went back to Off behind the panel
    private val onFill: (String) -> Unit = { guide.fill(it) }
    private var update: Release? = null // offered in the banner; a relayout shows it again

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        Mobile.setVpn(vpnMode, historyDir()) // before anything goes out, the update check included
        Mobile.setUpload(uploadLevel)
        Mobile.reportOpen(if (touchDevice(packageManager)) "android" else "android-tv", BuildConfig.VERSION_NAME, vpnMode, historyDir())
        guide = GuideView(this, findViewById(R.id.guide_container), this)
        settings = SettingsPanel(this, findViewById(android.R.id.content),
            { settingRows(onVpn = { Mobile.setVpn(it, historyDir()) }, onDecoding = {}) },
            { if (Mobile.vpnInUse()) getString(R.string.vpn_in_use) else null })
        Updater.check(this) { release ->
            update = release
            showUpdate(release)
        }
        Mobile.sync(cacheDir.absolutePath)
        offerNotes()
    }

    // Activity state, not the banner's: a relayout inflates a new banner while the download goes on.
    private var updateBusy = false
    private var updateText: String? = null

    private fun banner() = findViewById<View>(R.id.guide_container).findViewById<TextView>(R.id.banner)

    private fun showUpdate(release: Release) {
        val offerText = getString(R.string.update_banner, release.name)
        val banner = banner()
        banner.text = updateText ?: offerText
        banner.visibility = View.VISIBLE
        // The APK is ~80 MB, minutes on a TV: the banner shows the download. One download at a time.
        banner.setOnClickListener {
            if (updateBusy) return@setOnClickListener
            updateBusy = true
            Updater.offer(this, release,
                onProgress = { pct ->
                    updateBusy = true
                    updateText = if (pct < 0) getString(R.string.update_downloading)
                        else getString(R.string.update_downloading_pct, pct)
                    banner().text = updateText
                },
                onDone = { opened ->
                    updateBusy = false
                    updateText = if (opened) getString(R.string.update_installer) else null
                    banner().text = updateText ?: offerText
                })
        }
    }

    // A phone turned: the guide in the layout for it (configChanges keeps this activity).
    override fun onConfigurationChanged(c: Configuration) {
        super.onConfigurationChanged(c)
        if (guide.relayout()) update?.let(::showUpdate)
    }

    // The phone's guide climbs its levels first.
    @Deprecated("Back")
    override fun onBackPressed() {
        @Suppress("DEPRECATION") if (!guide.back()) super.onBackPressed()
    }

    // The panel takes the remote's keys (and Back) while it is open; then the guide's own keys.
    override fun dispatchKeyEvent(event: KeyEvent): Boolean =
        (settings.isOpen && event.action == KeyEvent.ACTION_DOWN && settings.onKey(event.keyCode)) ||
            (!settings.isOpen && guide.onKey(event)) || super.dispatchKeyEvent(event)

    // Nothing plays behind this screen: a channel chosen in the guide opens the player.
    override fun playingId(): String? = null

    // The player opens with the guide over it, the channel in the mini: no transition, one screen.
    override fun choose(ctx: PlayContext) {
        Playing.ctx = ctx
        startActivity(playIntent(ctx.rows[ctx.index].id).putExtra(EXTRA_GUIDE, true))
        @Suppress("DEPRECATION") overridePendingTransition(0, 0)
    }

    override fun watch(id: String) {
        Playing.ctx = null
        startActivity(playIntent(id))
    }

    override fun fullscreen() {}

    override fun control(c: Control) {}

    override fun hasAudioChoice() = false
    override fun hasSubtitles() = false

    override fun openSettings(returnTo: View) = settings.open(returnTo)

    private fun playIntent(id: String) = Intent(Intent.ACTION_VIEW, Uri.parse("acestream://$id"), this, PlayerActivity::class.java)

    override fun onStart() {
        super.onStart()
        TvReceiver.start(this)
        TvReceiver.onFill = onFill
        guide.open() // the player may have just added a recent channel
        // Back after a reboot or after the system ended it: the service does not restart itself.
        if (engineOn) EngineService.start(this)
        EngineService.observe(onEngine)
    }

    override fun onResume() {
        super.onResume()
        LivePoll.resume(this)
    }

    override fun onPause() {
        super.onPause()
        LivePoll.pause()
    }

    override fun onStop() {
        super.onStop()
        TvReceiver.stop()
        // The next screen may have set its own already (it starts before this one stops).
        if (TvReceiver.onFill === onFill) TvReceiver.onFill = null
        Mobile.receiverFill(false)
        guide.close()
        EngineService.unobserve(onEngine)
    }
}
