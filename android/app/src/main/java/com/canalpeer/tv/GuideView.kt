package com.canalpeer.tv

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.pm.PackageManager
import android.graphics.Typeface
import android.os.Handler
import android.os.Looper
import android.text.Editable
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.TextWatcher
import android.text.style.ForegroundColorSpan
import android.text.style.StyleSpan
import android.view.FocusFinder
import android.view.KeyEvent
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.widget.AdapterView
import android.widget.BaseAdapter
import android.widget.Button
import android.widget.EditText
import android.widget.ImageView
import android.widget.ListView
import android.widget.TextView
import android.widget.Toast
import java.util.concurrent.Executors
import kotlin.concurrent.thread
import mobile.Mobile

// Core reads in order, one at a time; shared, so a recreated activity does not leave a thread behind.
private val guideIo = Executors.newSingleThreadExecutor()

/** What the guide asks of the screen hosting it. */
interface GuideHost {
    fun playingId(): String?
    fun choose(ctx: PlayContext)
    fun fullscreen()
    fun openSettings(returnTo: View)
    /** An id typed or pasted in Abrir enlace: no context, as a link from another app. */
    fun watch(id: String)
    fun control(c: Control)
    fun hasAudioChoice(): Boolean
}

/**
 * The guide: tree | channels | mini video. Every core call runs off the main
 * thread (a list refresh holds the store's lock while it writes the copies).
 */
class GuideView(private val activity: Activity, container: ViewGroup, private val host: GuideHost) {
    private val inflater = LayoutInflater.from(activity)
    private val root: View = inflater.inflate(R.layout.guide, container, true)
    private val tree: ListView = root.findViewById(R.id.guide_tree)
    private val channels: ListView = root.findViewById(R.id.guide_channels)
    private val title: TextView = root.findViewById(R.id.guide_title)
    private val search: EditText = root.findViewById(R.id.guide_search)
    private val empty: TextView = root.findViewById(R.id.guide_empty)
    private val info: TextView = root.findViewById(R.id.guide_info)
    private val mini: View = root.findViewById(R.id.guide_mini)
    private val miniLogo: ImageView = root.findViewById(R.id.guide_mini_logo)
    private val miniName: TextView = root.findViewById(R.id.guide_mini_name)
    private val browse: View = root.findViewById(R.id.guide_browse)
    private val full: ViewGroup = root.findViewById(R.id.guide_full)
    private val controlRow: ViewGroup = root.findViewById(R.id.guide_controls)

    private val openLinkPane: View = inflater.inflate(R.layout.open_link, full, false).also { full.addView(it) }
    private val input: EditText = openLinkPane.findViewById(R.id.input)
    private val error: TextView = openLinkPane.findViewById(R.id.error)
    private val manage = ManagePane(activity, full) { reload() }

    private val dir = activity.historyDir()
    private val nav = GuideNav()
    private val io = guideIo
    private val main = Handler(Looper.getMainLooper())
    private val tv = !activity.packageManager.hasSystemFeature(PackageManager.FEATURE_TOUCHSCREEN)

    private var lists = emptyList<ListInfo>()
    private var groups = emptyMap<String, List<GroupRow>>()
    private var treeRows = emptyList<TreeRow>()
    private var shown: Node? = null // whose channels are in the pane
    private var rows = emptyList<ChannelRow>()
    private var recent = emptyMap<String, Long>() // id → when it played, for Recent's details
    private var live: LiveState? = null
    private var peers = emptyMap<String, Int>()
    private var armed = -1 // the Recent row whose ✕ the remote is on
    private var load = 0 // the pane's latest request: older answers are dropped
    private var started = false
    private var onScreen = false
    private var focusOnLoad: Node? = null // a pane chosen before the lists came: the tree cursor goes there once they do
    private var landing = false // opened on a pane still empty (Live before its first poll): land when rows come
    private val onLive: (LiveState, Map<String, Int>) -> Unit = ::liveUpdate

    private val treeAdapter = object : BaseAdapter() {
        override fun getCount() = treeRows.size
        override fun getItem(pos: Int) = treeRows[pos]
        override fun getItemId(pos: Int) = pos.toLong()
        override fun getView(pos: Int, convert: View?, parent: ViewGroup): View {
            val v = (convert ?: inflater.inflate(R.layout.tree_row, parent, false)) as TextView
            val r = treeRows[pos]
            val s = { id: Int -> activity.getString(id) }
            v.text = when (val n = r.node) {
                Node.OpenLink -> "▶  " + s(R.string.guide_open_link)
                Node.Live -> "●  " + s(R.string.guide_live)
                Node.Recent -> "↺  " + s(R.string.recent)
                is Node.Search -> "⌕  " + s(R.string.guide_search)
                is Node.ListNode -> (if (r.expanded) "▾  " else "▸  ") + r.label
                is Node.Group -> groupName(n.name)
                Node.Manage -> "☰  " + s(R.string.guide_manage)
                Node.Settings -> "⚙  " + s(R.string.settings)
                Node.Lists -> ""
            }
            val pad = (10 + 18 * r.depth) * activity.resources.displayMetrics.density
            v.setPaddingRelative(pad.toInt(), v.paddingTop, v.paddingEnd, v.paddingBottom)
            v.setTextColor(activity.getColor(if (r.node == Node.Settings || r.depth > 0) R.color.muted else R.color.text))
            return v
        }
    }

    private val channelAdapter = object : BaseAdapter() {
        override fun getCount() = rows.size
        override fun getItem(pos: Int) = rows[pos]
        override fun getItemId(pos: Int) = pos.toLong()
        override fun getView(pos: Int, convert: View?, parent: ViewGroup): View {
            val v = convert ?: inflater.inflate(R.layout.channel_row, parent, false)
            val r = rows[pos]
            val name = nameOf(r)
            v.findViewById<TextView>(R.id.ch_name).text = name
            Logos.into(v.findViewById(R.id.ch_logo), r.logo, name)
            v.findViewById<TextView>(R.id.ch_peers).text = peers[r.id]?.toString() ?: "—"
            v.findViewById<TextView>(R.id.ch_remove).apply {
                visibility = if (shown == Node.Recent) View.VISIBLE else View.GONE
                isActivated = pos == armed
                setOnClickListener { forget(r.id) }
            }
            return v
        }
    }

    init {
        tree.adapter = treeAdapter
        channels.adapter = channelAdapter
        tree.setOnItemClickListener { _, _, pos, _ -> treeRows.getOrNull(pos)?.let { pick(it.node) } }
        channels.onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
            override fun onItemSelected(p: AdapterView<*>?, v: View?, pos: Int, id: Long) = details(pos)
            override fun onNothingSelected(p: AdapterView<*>?) {}
        }
        channels.setOnItemClickListener { _, _, pos, _ ->
            val row = rows.getOrNull(pos) ?: return@setOnItemClickListener
            details(pos)
            if (row.id == host.playingId()) host.fullscreen() else host.choose(PlayContext(shown ?: return@setOnItemClickListener, rows, pos))
        }
        channels.setOnItemLongClickListener { _, _, pos, _ ->
            (shown == Node.Recent).also { if (it) rows.getOrNull(pos)?.let { r -> copyLink(r.id) } }
        }
        search.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) {
                if (shown !is Node.Search) return
                main.removeCallbacks(searchNow)
                main.postDelayed(searchNow, 300)
            }
        })
        mini.addOnLayoutChangeListener { v, l, _, r, _, _, _, _, _ ->
            val h = (r - l) * 9 / 16
            if (v.layoutParams.height != h) v.post { v.layoutParams = v.layoutParams.apply { height = h } }
        }
        for (i in 0 until controlRow.childCount) controlRow.getChildAt(i).setOnClickListener {
            host.control(controlFor(it.id)!!)
            renderControls()
        }
        setUpOpenLink()
    }

    private fun setUpOpenLink() {
        openLinkPane.findViewById<TextView>(R.id.wordmark).text = SpannableStringBuilder("canalpeer").apply {
            setSpan(ForegroundColorSpan(activity.getColor(R.color.accent)), 5, 9, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            setSpan(StyleSpan(Typeface.BOLD), 5, 9, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        openLinkPane.findViewById<TextView>(R.id.version).text = activity.getString(R.string.version, BuildConfig.VERSION_NAME)
        openLinkPane.findViewById<Button>(R.id.watch).setOnClickListener { watch() }
        openLinkPane.findViewById<Button>(R.id.paste).setOnClickListener { paste() }
        input.setOnEditorActionListener { _, action, _ ->
            (action == EditorInfo.IME_ACTION_GO).also { if (it) watch() }
        }
        input.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) = showError(false)
        })
        // The form is at most 420dp wide, as on the iPhone; full width below that.
        val form = openLinkPane.findViewById<View>(R.id.form)
        val max = (420 * activity.resources.displayMetrics.density).toInt()
        form.post { if (form.width > max) form.layoutParams = form.layoutParams.apply { width = max } }
    }

    // A TV remote cannot paste into the field. The link goes in and the focus moves
    // to Watch, so the next OK plays it.
    private fun paste() {
        val clip = activity.getSystemService(ClipboardManager::class.java).primaryClip
        val text = clip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(activity)?.toString()?.trim()
        if (text.isNullOrEmpty()) {
            Toast.makeText(activity, R.string.paste_empty, Toast.LENGTH_LONG).show()
            return
        }
        input.setText(text)
        input.setSelection(text.length)
        openLinkPane.findViewById<View>(R.id.watch).requestFocus()
    }

    private fun watch() {
        val id = try {
            Mobile.normalize(input.text.toString().trim())
        } catch (e: Exception) {
            showError(true)
            return
        }
        host.watch(id)
    }

    private fun showError(on: Boolean) {
        error.visibility = if (on) View.VISIBLE else View.GONE
        input.setBackgroundResource(if (on) R.drawable.field_bg_error else R.drawable.field_bg)
        val pad = (14 * activity.resources.displayMetrics.density).toInt()
        input.setPadding(pad, 0, pad, 0)
    }

    // Typing a link with a remote is a chore and many TVs open none from a
    // browser: the phone pastes it into the receiver's own page instead.
    private fun renderPhone() = io.execute {
        val qr = TvReceiver.phoneQr()
        main.post {
            openLinkPane.findViewById<View>(R.id.phone).visibility = if (qr == null) View.GONE else View.VISIBLE
            if (qr != null) {
                openLinkPane.findViewById<ImageView>(R.id.phone_qr).setImageBitmap(qr.first)
                openLinkPane.findViewById<TextView>(R.id.phone_hint).text = activity.getString(R.string.phone_hint, qr.second)
            }
        }
    }

    /** A list link from the phone: into the open add/edit dialog, else a new add dialog. */
    fun fill(text: String) {
        if (!manage.fill(text)) showManage(text)
    }

    /** Gestionar listas with the add dialog open, its link field pre-filled. */
    fun showManage(prefill: String) {
        if (!started) focusOnLoad = Node.Manage
        started = true // a reload still on its way must not move the guide back to the playing channel
        renderTree(focus = Node.Manage)
        show(Node.Manage, focus = true)
        manage.openDialog(null, prefill)
    }

    /** The player's controls under the mini video: only while something plays. */
    fun renderControls() {
        controlRow.visibility = if (host.playingId() == null) View.GONE else View.VISIBLE
        controlRow.findViewById<View>(R.id.guide_audio).visibility = if (host.hasAudioChoice()) View.VISIBLE else View.GONE
    }

    private val searchNow = Runnable { show(Node.Search(search.text.toString().trim()), focus = false) }

    /**
     * On screen: shows the stored lists at once, refreshes the stale ones behind, and starts Live.
     * atPlaying: land on the playing channel again, as when the guide first opened.
     */
    fun open(atPlaying: Boolean = false) {
        onScreen = true
        if (atPlaying) started = false
        renderPhone()
        renderControls()
        reload()
        thread {
            Mobile.listsRefreshStale(dir)
            main.post { if (onScreen) reload() }
        }
        LivePoll.listener = onLive // onResume polls next
    }

    fun close() {
        onScreen = false
        manage.dismiss()
        // The other activity's guide may have taken it already (launcher -> player).
        if (LivePoll.listener === onLive) LivePoll.listener = null
    }

    /** Reads the lists and the pane's channels again from the stored copies. */
    fun reload() {
        io.execute {
            val l = parseLists(Mobile.lists(dir))
            val g = l.associate { it.id to parseGroups(Mobile.listGroups(dir, it.id)) }
            main.post {
                lists = l
                groups = g
                nav.expanded.retainAll(g.keys)
                if (!started) {
                    started = true
                    val ctx = Playing.ctx
                    // A link from outside has no context: Recientes holds it.
                    if (ctx != null && host.playingId() != null) nav.showPlaying(ctx)
                    else nav.selected = if (host.playingId() != null) Node.Recent else startNode(l.isNotEmpty())
                    renderTree(focus = nav.selected)
                    landing = true
                    show(nav.selected, focus = true)
                } else {
                    renderTree(focus = focusOnLoad)
                    focusOnLoad = null
                    show(nav.selected, focus = false)
                }
            }
        }
    }

    /** Left/Right between tree and pane, and Recent's ✕. True when the key was used. */
    fun onKey(event: KeyEvent): Boolean {
        if (event.action != KeyEvent.ACTION_DOWN) return false
        val key = event.keyCode
        if (armed >= 0) {
            val r = armed
            disarm()
            when (key) {
                KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER -> rows.getOrNull(r)?.let { forget(it.id) }
                KeyEvent.KEYCODE_DPAD_LEFT, KeyEvent.KEYCODE_BACK -> {}
                else -> return false
            }
            return true
        }
        return when {
            key == KeyEvent.KEYCODE_DPAD_LEFT && intoTree() -> tree.requestFocus()
            key == KeyEvent.KEYCODE_DPAD_RIGHT && tree.hasFocus() -> focusPane()
            key == KeyEvent.KEYCODE_DPAD_RIGHT && channels.hasFocus() && shown == Node.Recent &&
                channels.selectedItemPosition >= 0 -> {
                armed = channels.selectedItemPosition
                channelAdapter.notifyDataSetChanged()
                true
            }
            key == KeyEvent.KEYCODE_DPAD_DOWN && search.hasFocus() && rows.isNotEmpty() -> channels.requestFocus()
            else -> false
        }
    }

    // Left lands on the tree: entered by geometry the tree would pick the row beside
    // the focus instead of the one the viewer left it on. A field keeps Left for its cursor.
    private fun intoTree(): Boolean {
        val from = activity.currentFocus ?: return false
        if (tree.hasFocus() || (from is EditText && from.selectionStart > 0)) return false
        return FocusFinder.getInstance().findNextFocus(root as ViewGroup, from, View.FOCUS_LEFT) == tree
    }

    private fun disarm() {
        armed = -1
        channelAdapter.notifyDataSetChanged()
    }

    // OK on a tree row.
    private fun pick(n: Node) = when (n) {
        is Node.ListNode -> {
            nav.toggle(n.id)
            renderTree(focus = n)
        }
        Node.Settings -> {
            renderTree() // the click checked Ajustes: the pane still shows the node before it
            host.openSettings(tree)
        }
        is Node.Search -> show(Node.Search(search.text.toString().trim()), focus = true) // the query stays
        else -> show(n, focus = true)
    }

    private fun focusPane(): Boolean = when {
        shown == Node.Manage -> manage.focus()
        full.visibility == View.VISIBLE -> openLinkPane.takeIf { it.visibility == View.VISIBLE }
            ?.findViewById<View>(R.id.input)?.requestFocus() ?: true
        search.visibility == View.VISIBLE && (rows.isEmpty() || search.text.isEmpty()) -> search.requestFocus()
        rows.isNotEmpty() -> channels.requestFocus()
        else -> true
    }

    private fun renderTree(focus: Node? = null) {
        treeRows = nav.rows(lists, ::groupsOf)
        treeAdapter.notifyDataSetChanged()
        val sel = treeRows.indexOfFirst { same(it.node, nav.selected) }
        tree.clearChoices()
        if (sel >= 0) tree.setItemChecked(sel, true)
        if (focus != null) treeRows.indexOfFirst { same(it.node, focus) }.takeIf { it >= 0 }?.let { tree.setSelection(it) }
    }

    private fun groupsOf(id: String) = groups[id].orEmpty()

    // The tree has one Search row, whatever was typed.
    private fun same(a: Node, b: Node) = a == b || (a is Node.Search && b is Node.Search)

    /** Fills the pane with n; focus moves the remote into it once it has something to land on. */
    private fun show(n: Node, focus: Boolean) {
        nav.selected = n
        val sel = treeRows.indexOfFirst { same(it.node, n) }
        if (sel >= 0) tree.setItemChecked(sel, true)
        val whole = n == Node.OpenLink || n == Node.Manage
        full.visibility = if (whole) View.VISIBLE else View.GONE
        browse.visibility = if (whole) View.GONE else View.VISIBLE
        openLinkPane.visibility = if (n == Node.OpenLink) View.VISIBLE else View.GONE
        manage.view.visibility = if (n == Node.Manage) View.VISIBLE else View.GONE
        if (whole) {
            shown = n
            if (n == Node.Manage) manage.render(lists)
            if (focus && n == Node.OpenLink && tv) openLinkPane.findViewById<View>(R.id.input).requestFocus()
            else if (focus && !tree.hasFocus()) tree.requestFocus()
            return
        }
        search.visibility = if (n is Node.Search) View.VISIBLE else View.GONE
        if (n is Node.Search && search.text.toString().trim() != n.q) search.setText(n.q)
        title.text = when (n) {
            Node.Live -> activity.getString(R.string.guide_live)
            Node.Recent -> activity.getString(R.string.recent)
            is Node.Search -> activity.getString(R.string.guide_search)
            is Node.Group -> "${groupName(n.name)} · ${lists.find { it.id == n.list }?.label.orEmpty()}"
            else -> ""
        }
        if (n == Node.Live) {
            setRows(n, (live as? LiveState.Rows)?.rows.orEmpty(), focusAsked = focus)
            return
        }
        val ticket = ++load
        io.execute {
            var when_ = emptyMap<String, Long>()
            val r = when (n) {
                Node.Recent -> parseRecent(Mobile.history(dir)).also { e -> when_ = e.associate { it.id to it.at } }
                    .map { ChannelRow(it.id, it.name, "", 0) }
                is Node.Search -> if (n.q.isEmpty()) emptyList() else parseChannels(Mobile.listSearch(dir, n.q))
                is Node.Group -> parseChannels(Mobile.listChannels(dir, n.list, n.name))
                else -> emptyList()
            }
            main.post {
                if (ticket != load || nav.selected != n) return@post
                recent = when_
                setRows(n, r, focusAsked = focus)
            }
        }
    }

    /** poll: the same pane with new data; the cursor stays on its channel, wherever it moved. */
    private fun setRows(n: Node, r: List<ChannelRow>, focusAsked: Boolean, pollAsked: Boolean = false) {
        // Not once the viewer moved on: only while the tree cursor still sits on this pane's row.
        val land = landing && r.isNotEmpty() && (focusAsked ||
            (tree.hasFocus() && treeRows.getOrNull(tree.selectedItemPosition)?.node?.let { same(it, n) } == true))
        if (r.isNotEmpty()) landing = false
        val focus = focusAsked || land
        val poll = pollAsked && !land
        val keep = if (shown == n) channels.selectedItemPosition.coerceAtLeast(0) else 0
        val selected = rows.getOrNull(keep)?.id.orEmpty()
        val top = channels.selectedView?.top ?: 0 // a poll keeps the row where it is on screen
        shown = n
        rows = r
        armed = -1
        channelAdapter.notifyDataSetChanged()
        val playing = Playing.ctx?.takeIf { it.node == n }?.let { it.rows.getOrNull(it.index)?.id } ?: host.playingId().orEmpty()
        val at = focusIndex(r, if (poll) selected else playing, keep)
        if (r.isNotEmpty()) if (poll) channels.setSelectionFromTop(at, top) else channels.setSelection(at)
        empty.text = when {
            r.isNotEmpty() -> ""
            n == Node.Live -> liveText()
            n is Node.Search && n.q.isNotEmpty() -> activity.getString(R.string.search_none)
            else -> ""
        }
        empty.visibility = if (empty.text.isEmpty()) View.GONE else View.VISIBLE
        if (n == Node.Live) (live as? LiveState.Rows)?.let { title.text = activity.getString(R.string.live_count, it.rows.size) }
        details(if (r.isEmpty()) -1 else at)
        if (focus && r.isNotEmpty() && !search.hasFocus()) channels.requestFocus()
        else if (focus && n is Node.Search && r.isEmpty()) search.requestFocus()
    }

    private fun liveText(): String = when (val l = live) {
        null -> "…"
        is LiveState.Waiting -> activity.getString(R.string.live_waiting, l.n)
        LiveState.NoData -> activity.getString(R.string.live_no_data)
        LiveState.Nobody, is LiveState.Rows -> activity.getString(R.string.live_none)
    }

    private fun liveUpdate(l: LiveState, p: Map<String, Int>) {
        live = l
        peers = p
        if (shown == Node.Live) setRows(Node.Live, (l as? LiveState.Rows)?.rows.orEmpty(), focusAsked = false, pollAsked = true)
        else {
            channelAdapter.notifyDataSetChanged()
            details(channels.selectedItemPosition)
        }
    }

    private fun groupName(name: String) = name.ifEmpty { activity.getString(R.string.group_none) }

    private fun nameOf(r: ChannelRow) = r.name.ifEmpty { activity.getString(R.string.recent_unnamed, shortId(r.id)) }

    // The focused channel, in the mini (logo and name until the video comes) and under it.
    private fun details(pos: Int) {
        val r = rows.getOrNull(pos)
        if (r == null) {
            info.text = ""
            miniName.text = ""
            miniLogo.setImageDrawable(null)
            return
        }
        val name = nameOf(r)
        Logos.into(miniLogo, r.logo, name)
        miniName.text = name
        val parts = mutableListOf<String>()
        peers[r.id]?.let { parts.add("● " + activity.getString(R.string.guide_peers, it)) }
        when (val n = shown) {
            is Node.Group -> {
                parts.add(groupName(n.name))
                lists.find { it.id == n.list }?.let { parts.add(it.label) }
            }
            Node.Recent -> recent[r.id]?.let { parts.add(activity.agoText(ago(System.currentTimeMillis() / 1000, it))) }
            else -> {}
        }
        info.text = SpannableStringBuilder(name).apply {
            setSpan(StyleSpan(Typeface.BOLD), 0, length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            if (parts.isNotEmpty()) append("\n").append(parts.joinToString(" · "))
        }
    }

    private fun forget(id: String) {
        io.execute {
            Mobile.forget(dir, id)
            main.post { if (shown == Node.Recent) show(Node.Recent, focus = false) }
        }
    }

    // The whole link, to paste elsewhere (another device, a chat).
    private fun copyLink(id: String) {
        activity.getSystemService(ClipboardManager::class.java)
            .setPrimaryClip(ClipData.newPlainText("CanalPeer", "acestream://$id"))
        Toast.makeText(activity, R.string.recent_copied, Toast.LENGTH_SHORT).show()
    }
}
