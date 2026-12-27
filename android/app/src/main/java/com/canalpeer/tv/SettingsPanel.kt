package com.canalpeer.tv

import android.app.Activity
import android.graphics.Rect
import android.view.Gravity
import android.view.KeyEvent
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.LinearLayout
import android.widget.SeekBar
import android.widget.TextView
import androidx.core.content.ContextCompat
import java.text.NumberFormat
import java.util.Locale
import mobile.Mobile

/**
 * One setting: a title, its options, a help line for the chosen one. All indexes point into [options].
 * A row with a [label] is a stepped slider instead: one step per option, the label its only text.
 */
data class SettingRow(
    val title: Int,
    val options: List<Int>,
    val help: (Int) -> Int,
    val get: () -> Int,
    val set: (Int) -> Unit,
    val label: ((Int) -> String)? = null,
)

val vpnModes = listOf("auto", "on", "off")

fun vpnModeIndex(mode: String): Int = vpnModes.indexOf(mode).coerceAtLeast(0)

val uploadLevels = listOf("off", "0.5", "1", "3", "5", "unlimited")

/** An unknown level (an older or newer app wrote it) is the unlimited end, as the core reads it. */
fun uploadLevelIndex(level: String): Int = uploadLevels.indexOf(level).let { if (it < 0) uploadLevels.lastIndex else it }

/** A level as the slider shows it, the number written the [locale]'s way ("0,5" in Spanish). */
fun uploadLabel(level: String, none: String, unlimited: String, mbps: String, locale: Locale): String = when (level) {
    "off" -> none
    "unlimited" -> unlimited
    else -> String.format(locale, mbps, NumberFormat.getInstance(locale).format(level.toDouble()))
}

/** Applies option [i] only if it differs from the current one, so an edge press doesn't re-fire the side effects. */
fun SettingRow.choose(i: Int): Boolean = (i != get()).also { if (it) set(i) }

/** The option a Left/Right press lands on: the neighbour, stopping at the ends. */
fun nextIndex(current: Int, size: Int, delta: Int): Int = (current + delta).coerceIn(0, size - 1)

fun Activity.settingRows(onVpn: (String) -> Unit, onDecoding: (Boolean) -> Unit): List<SettingRow> = listOf(
    SettingRow(
        R.string.vpn, listOf(R.string.vpn_auto, R.string.vpn_on, R.string.vpn_off),
        { listOf(R.string.vpn_auto_help, R.string.vpn_on_help, R.string.vpn_off_help)[it] },
        { vpnModeIndex(vpnMode) },
        { vpnMode = vpnModes[it]; onVpn(vpnMode) },
    ),
    SettingRow(
        R.string.upload, uploadLevels.map { 0 }, { 0 }, // a slider: no option names, no help line
        { uploadLevelIndex(uploadLevel) },
        { uploadLevel = uploadLevels[it]; Mobile.setUpload(uploadLevel) },
        label = { uploadLabel(uploadLevels[it], getString(R.string.upload_none), getString(R.string.upload_unlimited),
            getString(R.string.upload_mbps), resources.configuration.locales[0]) },
    ),
    SettingRow(
        R.string.decoding, listOf(R.string.decoding_auto, R.string.decoding_software),
        { if (it == 1) R.string.video_software_hint else R.string.video_auto_hint },
        { if (softwareVideo) 1 else 0 },
        { softwareVideo = it == 1; onDecoding(softwareVideo) },
    ),
    SettingRow(
        R.string.engine, listOf(R.string.engine_off, R.string.engine_on),
        { if (it == 1) R.string.engine_on_help else R.string.engine_off_help },
        { engineIndex(engineOn) },
        { engineOn = engineOnAt(it); if (engineOn) EngineService.start(this, ask = true) else EngineService.stop(this) },
    ),
)

/**
 * The settings side panel, slid in over the right of [root] (a FrameLayout) so the picture stays
 * visible. The activity sends its key events to [onKey] while [isOpen]. [extra] is a line under the
 * first row (the VPN one), or null for none.
 */
class SettingsPanel(
    private val activity: Activity,
    private val root: ViewGroup,
    private val rows: () -> List<SettingRow>,
    private val extra: () -> String?,
) {
    private val panel: View = LayoutInflater.from(activity).inflate(R.layout.settings_panel, root, false)
    private val column: LinearLayout = panel.findViewById(R.id.settings_rows)
    private var shown = emptyList<SettingRow>()
    private var options = emptyList<List<View>>() // per row: its buttons, or its one slider
    private var returnFocus: View? = null

    val isOpen get() = panel.visibility == View.VISIBLE

    init {
        panel.isClickable = true // swallow taps on its empty areas
        root.addView(panel)
    }

    /** [returnTo] gets the focus back on close: a tapped ⚙ never had it, so the caller names it. */
    fun open(returnTo: View? = activity.currentFocus) {
        if (isOpen) return
        val density = activity.resources.displayMetrics.density
        panel.layoutParams = (panel.layoutParams as android.widget.FrameLayout.LayoutParams).apply {
            width = maxOf((root.width * 0.48f).toInt(), (320 * density).toInt())
            gravity = Gravity.END
        }
        returnFocus = returnTo
        panel.visibility = View.VISIBLE // refresh() ignores a closed panel
        build()
        panel.translationX = panel.layoutParams.width.toFloat()
        panel.animate().translationX(0f).setDuration(150).start()
        if (shown.isNotEmpty()) target(0).requestFocus()
    }

    fun close() {
        if (!isOpen) return
        panel.animate().translationX(panel.width.toFloat()).setDuration(150).withEndAction { panel.visibility = View.GONE }.start()
        returnFocus?.requestFocus()
    }

    /** Re-reads the values (and the extra line) after something changed behind the panel. */
    fun refresh() {
        if (!isOpen) return
        shown.forEachIndexed { r, row ->
            val sel = row.get()
            val label = row.label
            panel.findViewWithTag<View>("row$r").apply {
                if (label == null) {
                    options[r].forEachIndexed { i, b -> (b as Button).setTextColor(ContextCompat.getColor(activity, if (i == sel) R.color.accent else R.color.text)) }
                    findViewById<TextView>(R.id.setting_help).setText(row.help(sel))
                } else {
                    (options[r][0] as SeekBar).progress = sel
                    findViewById<TextView>(R.id.setting_help).text = label(sel)
                }
                findViewById<TextView>(R.id.setting_extra).apply {
                    val line = if (r == 0) extra() else null
                    text = line
                    visibility = if (line.isNullOrEmpty()) View.GONE else View.VISIBLE
                }
            }
        }
    }

    /** Up/Down between rows, Left/Right change the value now, Back closes. True when the key was used. */
    fun onKey(keyCode: Int): Boolean {
        if (!isOpen) return false
        val r = options.indexOfFirst { row -> row.any { it.isFocused } }.coerceAtLeast(0)
        when (keyCode) {
            KeyEvent.KEYCODE_BACK -> close()
            KeyEvent.KEYCODE_DPAD_UP, KeyEvent.KEYCODE_DPAD_DOWN -> {
                val to = nextIndex(r, shown.size, if (keyCode == KeyEvent.KEYCODE_DPAD_UP) -1 else 1)
                target(to).requestFocus()
                reveal(to)
            }
            KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_DPAD_RIGHT -> {
                val row = shown[r]
                choose(r, nextIndex(row.get(), row.options.size, if (keyCode == KeyEvent.KEYCODE_DPAD_LEFT) -1 else 1))
            }
            else -> return false
        }
        return true
    }

    private fun choose(r: Int, i: Int) {
        shown[r].choose(i)
        refresh()
        target(r, i).requestFocus()
        reveal(r)
    }

    // The focus alone scrolls to the button: the help under it (and the panel's title over the
    // first row) would stay out of sight. Posted: a new help line is measured first.
    private fun reveal(r: Int) {
        val row = panel.findViewWithTag<View>("row$r")
        row.post { row.requestRectangleOnScreen(Rect(0, if (r == 0) -row.top else 0, row.width, row.height + if (r == shown.lastIndex) column.paddingBottom else 0)) }
    }

    /** The view that takes the focus for option [i] of row [r]: its button, or the row's slider. */
    private fun target(r: Int, i: Int = shown[r].get()): View = options[r].getOrElse(i) { options[r][0] }

    private fun build() {
        while (column.childCount > 1) column.removeViewAt(1) // keep the title
        shown = rows()
        val inflater = LayoutInflater.from(activity)
        options = shown.mapIndexed { r, row ->
            val view = inflater.inflate(R.layout.settings_row, column, false)
            view.tag = "row$r"
            view.findViewById<TextView>(R.id.setting_title).setText(row.title)
            column.addView(view)
            val bar = view.findViewById<LinearLayout>(R.id.setting_options)
            row.label?.let { label -> return@mapIndexed listOf(slider(r, row, label, view, bar)) }
            row.options.mapIndexed { i, label ->
                Button(activity).apply {
                    setText(label)
                    isAllCaps = false
                    textSize = 15f
                    typeface = androidx.core.content.res.ResourcesCompat.getFont(activity, R.font.outfit)
                    stateListAnimator = null
                    background = ContextCompat.getDrawable(activity, R.drawable.recent_row_bg)
                    minimumWidth = 0
                    setPadding(0, 0, 0, 0)
                    setOnClickListener { choose(r, i) }
                    bar.addView(this, LinearLayout.LayoutParams(0, (48 * activity.resources.displayMetrics.density).toInt(), 1f).apply { if (i > 0) marginStart = (8 * activity.resources.displayMetrics.density).toInt() })
                }
            }
        }
        refresh()
    }

    /** A stepped slider: the remote's Left/Right reach it through [onKey]; a drag shows the value, the release sets it. */
    private fun slider(r: Int, row: SettingRow, label: (Int) -> String, view: View, bar: LinearLayout): SeekBar =
        SeekBar(activity).apply {
            max = row.options.size - 1
            isFocusable = true
            background = ContextCompat.getDrawable(activity, R.drawable.bar_focus)
            progressBackgroundTintList = ContextCompat.getColorStateList(activity, R.color.ink)
            progressTintList = ContextCompat.getColorStateList(activity, R.color.accent)
            thumbTintList = ContextCompat.getColorStateList(activity, R.color.ink)
            contentDescription = activity.getString(row.title)
            setOnSeekBarChangeListener(object : SeekBar.OnSeekBarChangeListener {
                override fun onProgressChanged(bar: SeekBar, value: Int, fromUser: Boolean) {
                    if (!fromUser) return
                    view.findViewById<TextView>(R.id.setting_help).text = label(value)
                    if (!bar.isPressed) choose(r, value) // keys, D-pad, TalkBack: no touch release will follow
                }
                override fun onStartTrackingTouch(bar: SeekBar) {}
                override fun onStopTrackingTouch(bar: SeekBar) = choose(r, bar.progress)
            })
            bar.addView(this, LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, (48 * activity.resources.displayMetrics.density).toInt()))
        }
}
