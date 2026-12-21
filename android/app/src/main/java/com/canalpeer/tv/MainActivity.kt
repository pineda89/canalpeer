package com.canalpeer.tv

import android.app.Activity
import android.content.ClipboardManager
import android.content.Intent
import android.graphics.BitmapFactory
import android.graphics.Typeface
import android.net.Uri
import android.os.Bundle
import android.text.Editable
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.TextWatcher
import android.text.style.ForegroundColorSpan
import android.text.style.StyleSpan
import android.view.KeyEvent
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.Button
import android.widget.EditText
import android.widget.ImageView
import android.widget.TextView
import android.widget.Toast
import mobile.Mobile

/** Launcher screen: the guide, with Abrir enlace (type or paste an id, as the iPhone's) as its first entry. */
class MainActivity : Activity(), GuideHost {
    private lateinit var guide: GuideView
    private lateinit var input: EditText
    private lateinit var error: TextView
    private lateinit var settings: SettingsPanel
    private val onEngine = { settings.refresh() } // the setting went back to Off behind the panel

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        Mobile.setVpn(vpnMode, historyDir()) // before anything goes out, the update check included
        Mobile.setUpload(uploadLevel)
        Mobile.reportOpen(if (touchDevice(packageManager)) "android" else "android-tv", BuildConfig.VERSION_NAME, vpnMode, historyDir())
        guide = GuideView(this, findViewById(R.id.guide_container), this)
        val pane = guide.openLinkPane
        input = pane.findViewById(R.id.input)
        error = pane.findViewById(R.id.error)
        pane.findViewById<TextView>(R.id.wordmark).text = SpannableStringBuilder("canalpeer").apply {
            setSpan(ForegroundColorSpan(getColor(R.color.accent)), 5, 9, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            setSpan(StyleSpan(Typeface.BOLD), 5, 9, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        pane.findViewById<TextView>(R.id.version).text = getString(R.string.version, BuildConfig.VERSION_NAME)
        settings = SettingsPanel(this, findViewById(android.R.id.content),
            { settingRows(onVpn = { Mobile.setVpn(it, historyDir()) }, onDecoding = {}) },
            { if (Mobile.vpnInUse()) getString(R.string.vpn_in_use) else null })
        pane.findViewById<Button>(R.id.watch).setOnClickListener { watch() }
        pane.findViewById<Button>(R.id.paste).setOnClickListener { paste() }
        input.setOnEditorActionListener { _, action, _ ->
            (action == EditorInfo.IME_ACTION_GO).also { if (it) watch() }
        }
        input.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) = showError(false)
        })
        // The form is at most 420dp wide, as on the iPhone; full width below that.
        val form = pane.findViewById<View>(R.id.form)
        val max = (420 * resources.displayMetrics.density).toInt()
        form.post { if (form.width > max) form.layoutParams = form.layoutParams.apply { width = max } }
        Updater.check(this) { release ->
            val banner = findViewById<View>(R.id.guide_container).findViewById<TextView>(R.id.banner)
            val offerText = getString(R.string.update_banner, release.name)
            var busy = false
            banner.text = offerText
            banner.visibility = View.VISIBLE
            // The APK is ~80 MB, minutes on a TV: the banner shows the download.
            banner.setOnClickListener {
                if (busy) return@setOnClickListener
                Updater.offer(this, release,
                    onProgress = { pct ->
                        busy = true
                        banner.text = if (pct < 0) getString(R.string.update_downloading)
                            else getString(R.string.update_downloading_pct, pct)
                    },
                    onDone = { opened ->
                        busy = false
                        banner.text = if (opened) getString(R.string.update_installer) else offerText
                    })
            }
        }
        Mobile.sync(cacheDir.absolutePath)
        offerNotes()
    }

    // The panel takes the remote's keys (and Back) while it is open; then the guide's own keys.
    override fun dispatchKeyEvent(event: KeyEvent): Boolean =
        (settings.isOpen && event.action == KeyEvent.ACTION_DOWN && settings.onKey(event.keyCode)) ||
            (!settings.isOpen && guide.onKey(event)) || super.dispatchKeyEvent(event)

    // Nothing plays behind this screen: a channel chosen in the guide opens the player.
    override fun playingId(): String? = null

    override fun choose(ctx: PlayContext) {
        Playing.ctx = ctx
        play(ctx.rows[ctx.index].id)
    }

    override fun fullscreen() {}

    override fun openSettings(returnTo: View) = settings.open(returnTo)

    // A TV remote cannot paste into the field. The link goes in and the focus moves
    // to Watch, so the next OK plays it.
    private fun paste() {
        val clip = getSystemService(ClipboardManager::class.java).primaryClip
        val text = clip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(this)?.toString()?.trim()
        if (text.isNullOrEmpty()) {
            Toast.makeText(this, R.string.paste_empty, Toast.LENGTH_LONG).show()
            return
        }
        input.setText(text)
        input.setSelection(text.length)
        guide.openLinkPane.findViewById<View>(R.id.watch).requestFocus()
    }

    private fun watch() {
        val id = try {
            Mobile.normalize(input.text.toString().trim())
        } catch (e: Exception) {
            showError(true)
            return
        }
        play(id)
    }

    private fun play(id: String) =
        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("acestream://$id"), this, PlayerActivity::class.java))

    override fun onStart() {
        super.onStart()
        TvReceiver.start(this)
        renderPhone()
        guide.open() // the player may have just added a recent channel
        // Back after a reboot or after the system ended it: the service does not restart itself.
        if (engineOn) EngineService.start(this)
        EngineService.observe(onEngine)
    }

    // Typing a link with a remote is a chore and many TVs open none from a
    // browser: the phone pastes it into the receiver's own page instead.
    private fun renderPhone() {
        val url = Mobile.receiverURL()
        val qr = if (url.isEmpty()) null else try {
            Mobile.qr(url).let { BitmapFactory.decodeByteArray(it, 0, it.size) }
        } catch (e: Exception) {
            null
        }
        guide.openLinkPane.findViewById<View>(R.id.phone).visibility = if (qr == null) View.GONE else View.VISIBLE
        if (qr == null) return
        guide.openLinkPane.findViewById<ImageView>(R.id.phone_qr).setImageBitmap(qr)
        guide.openLinkPane.findViewById<TextView>(R.id.phone_hint).text = getString(R.string.phone_hint, url)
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
        guide.close()
        EngineService.unobserve(onEngine)
    }

    private fun showError(on: Boolean) {
        error.visibility = if (on) View.VISIBLE else View.GONE
        input.setBackgroundResource(if (on) R.drawable.field_bg_error else R.drawable.field_bg)
        input.setPadding((14 * resources.displayMetrics.density).toInt(), 0, (14 * resources.displayMetrics.density).toInt(), 0)
    }
}
