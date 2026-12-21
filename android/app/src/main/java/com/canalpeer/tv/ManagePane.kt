package com.canalpeer.tv

import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.content.DialogInterface
import android.os.Handler
import android.os.Looper
import android.text.format.DateUtils
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.EditText
import android.widget.ImageView
import android.widget.TextView
import kotlin.concurrent.thread
import mobile.Mobile

/** A core error code as a string resource, with the HTTP status when there is one. */
data class ErrText(val res: Int, val arg: String? = null)

fun errText(code: String): ErrText = when {
    code.startsWith("http_") -> ErrText(R.string.lists_err_http, code.removePrefix("http_"))
    else -> ErrText(when (code) {
        "unreachable" -> R.string.lists_err_unreachable
        "too_big" -> R.string.lists_err_too_big
        "not_text" -> R.string.lists_err_not_text
        "not_a_list" -> R.string.lists_err_not_a_list
        "bad_url" -> R.string.lists_err_bad_url
        "too_many" -> R.string.lists_too_many
        "exists" -> R.string.lists_exists
        else -> R.string.lists_err_other
    })
}

fun Context.errLine(code: String): String = errText(code).let { if (it.arg == null) getString(it.res) else getString(it.res, it.arg) }

/**
 * Gestionar listas: a card per list (Refresh · Edit · Delete), then Add and Refresh all.
 * Every core call runs on its own thread: a download takes up to 20 s. onChanged reloads the guide.
 */
class ManagePane(private val activity: Activity, root: ViewGroup, private val onChanged: () -> Unit) {
    private val inflater = LayoutInflater.from(activity)
    private val main = Handler(Looper.getMainLooper())
    private val dir = activity.historyDir()
    private val tv = !touchDevice(activity.packageManager)

    val view: View = inflater.inflate(R.layout.manage_pane, root, false).also { root.addView(it) }
    private val header: TextView = view.findViewById(R.id.lists_header)
    private val cards: ViewGroup = view.findViewById(R.id.lists_cards)
    private val add: View = view.findViewById<View>(R.id.lists_add).apply { setOnClickListener { openDialog(null) } }
    private val refreshAll: View = view.findViewById<View>(R.id.lists_refresh_all).apply { setOnClickListener { refreshAll() } }

    private var lists = emptyList<ListInfo>()
    private val busy = mutableSetOf<String>() // ids downloading now
    private var dialog: AlertDialog? = null
    private var urlField: EditText? = null
    private var saveButton: Button? = null
    private var returnTo: Pair<String, Int>? = null // list id, button: where the remote goes after an action
    private var saving = false // not a disabled button: the remote would lose its place on it


    fun render(l: List<ListInfo>) {
        // A rebuild keeps the remote on the same button of the same list (an edited link gives it a new id).
        val f = cards.findFocus()
        val back = returnTo ?: f?.let { (((it.parent?.parent as? View)?.tag as? String).orEmpty()) to it.id }
        returnTo = null
        lists = l
        header.text = activity.getString(R.string.lists_count, l.size)
        refreshAll.visibility = if (l.isEmpty()) View.GONE else View.VISIBLE
        cards.removeAllViews()
        for (info in l) cards.addView(card(info))
        if (back != null) {
            val again = cards.findViewWithTag<View>(back.first)?.findViewById<View>(back.second)
            (again ?: cards.getChildAt(0)?.findViewById(R.id.list_refresh) ?: add).requestFocus()
        }
    }

    /** The remote comes into the pane: the first list's first button, or Add. */
    fun focus(): Boolean = (cards.getChildAt(0)?.findViewById(R.id.list_refresh) ?: add).requestFocus()

    private fun card(l: ListInfo): View {
        val v = inflater.inflate(R.layout.list_card, cards, false)
        v.tag = l.id
        v.findViewById<TextView>(R.id.list_name).text = l.label
        v.findViewById<TextView>(R.id.list_counts).text = activity.getString(R.string.lists_channels, l.channels, l.groups)
        val status = v.findViewById<TextView>(R.id.list_status)
        val s = listStatus(l)
        status.text = if (l.id in busy) "…" else when (s) {
            is ListStatus.Fine -> activity.getString(R.string.lists_ok, activity.agoText(ago(System.currentTimeMillis() / 1000, s.fetchedAt)))
            is ListStatus.Down -> activity.getString(R.string.lists_down, DateUtils.formatDateTime(activity, s.since * 1000,
                DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_ABBREV_MONTH)) + " · " + activity.errLine(s.err)
            is ListStatus.Never -> activity.getString(R.string.lists_never, activity.errLine(s.err))
        }
        status.setTextColor(activity.getColor(if (s is ListStatus.Fine || l.id in busy) R.color.accent else R.color.err))
        v.findViewById<TextView>(R.id.list_details).text = buildList {
            if (l.label != l.shown) add(l.shown) // a list without a name is already labelled by it
            if (l.unsupported > 0) add(activity.getString(R.string.lists_unsupported, l.unsupported))
            for ((shown, err) in l.broken) add(activity.getString(R.string.lists_nested_failed, shown, activity.errLine(err)))
        }.joinToString("\n")
        v.findViewById<View>(R.id.list_refresh).setOnClickListener { refresh(l.id) }
        v.findViewById<View>(R.id.list_edit).setOnClickListener { openDialog(l) }
        v.findViewById<View>(R.id.list_delete).setOnClickListener { confirmDelete(l) }
        return v
    }

    private fun refresh(id: String) {
        if (!busy.add(id)) return
        render(lists)
        thread {
            Mobile.listsRefresh(dir, id, true)
            main.post {
                busy.remove(id)
                onChanged()
            }
        }
    }

    // One after the other: each card updates as its list comes.
    private fun refreshAll() {
        val ids = lists.map { it.id }.filter { it !in busy }
        busy.addAll(ids)
        render(lists)
        thread {
            for (id in ids) {
                Mobile.listsRefresh(dir, id, true)
                main.post {
                    busy.remove(id)
                    onChanged()
                }
            }
        }
    }

    private fun confirmDelete(l: ListInfo) {
        val b = AlertDialog.Builder(activity)
            .setTitle(activity.getString(R.string.lists_delete_title, l.label))
            .setPositiveButton(R.string.lists_delete) { _, _ ->
                thread {
                    returnTo = l.id to R.id.list_delete // gone: the first list instead
                    try {
                        Mobile.listsRemove(dir, l.id)
                    } catch (e: Exception) { // already gone
                    }
                    main.post { onChanged() }
                }
            }
            .setNegativeButton(R.string.lists_cancel, null)
        if (l.channels > 0) b.setMessage(activity.getString(R.string.lists_delete_body, l.channels))
        b.create().apply {
            setOnShowListener { getButton(DialogInterface.BUTTON_NEGATIVE).requestFocus() }
            show()
        }
    }

    /** Add (original null) or edit. Saving is the core's: it decides rename vs re-download. */
    fun openDialog(original: ListInfo?, prefill: String = "") {
        dialog?.dismiss()
        val v = inflater.inflate(R.layout.list_dialog, null)
        val name = v.findViewById<EditText>(R.id.list_name_input)
        val url = v.findViewById<EditText>(R.id.list_url_input)
        val error = v.findViewById<TextView>(R.id.list_error)
        original?.let {
            name.setText(it.name)
            url.setText(it.url)
        }
        if (prefill.isNotEmpty()) url.setText(prefill)
        val d = AlertDialog.Builder(activity)
            .setTitle(if (original == null) R.string.lists_add else R.string.lists_edit_title)
            .setView(v)
            .setPositiveButton(R.string.lists_save, null) // set on show: a failed save keeps the dialog
            .setNegativeButton(R.string.lists_cancel, null)
            .create()
        d.setOnShowListener {
            val save = d.getButton(DialogInterface.BUTTON_POSITIVE)
            saveButton = save
            save.setOnClickListener { save(d, original, name, url, error) }
            if (prefill.isNotEmpty()) save.requestFocus() else if (original == null) url.requestFocus()
        }
        d.setOnDismissListener {
            if (dialog !== d) return@setOnDismissListener // a newer one replaced it
            dialog = null
            urlField = null
            saveButton = null
            if (tv) Mobile.receiverFill(false)
        }
        dialog = d
        urlField = url
        if (tv) {
            Mobile.receiverFill(true)
            thread {
                val qr = TvReceiver.phoneQr()
                main.post {
                    if (qr == null || dialog !== d) return@post
                    v.findViewById<ImageView>(R.id.list_phone_qr).setImageBitmap(qr.first)
                    v.findViewById<View>(R.id.list_phone).visibility = View.VISIBLE
                }
            }
        }
        d.show()
    }

    /** A link from the phone into the open dialog's field; false when no dialog is open. */
    fun fill(text: String): Boolean {
        val url = urlField ?: return false
        url.setText(text)
        saveButton?.requestFocus()
        return true
    }

    fun dismiss() {
        dialog?.dismiss()
    }

    private fun save(d: AlertDialog, original: ListInfo?, name: EditText, url: EditText, error: TextView) {
        if (saving) return
        saving = true
        val u = url.text.toString().trim()
        val n = name.text.toString().trim()
        error.visibility = View.GONE
        thread {
            var saved: ListInfo? = null
            val err = try {
                saved = parseInfo(if (original == null) Mobile.listsAdd(dir, u, n) else Mobile.listsEdit(dir, original.id, u, n))
                null
            } catch (e: Exception) {
                e.message.orEmpty()
            }
            main.post {
                saving = false
                if (err == null) {
                    returnTo = if (original == null) null else saved?.let { it.id to R.id.list_edit }
                    d.dismiss()
                    onChanged()
                } else {
                    error.text = activity.errLine(err)
                    error.visibility = View.VISIBLE
                }
            }
        }
    }
}
