package com.canalpeer.tv

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.res.Configuration
import android.graphics.Rect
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
    /** The channel playing gave up: choosing it again retries it. */
    fun failed(): Boolean = false
    fun openSettings(returnTo: View)
    /** An id typed or pasted in Abrir enlace: no context, as a link from another app. */
    fun watch(id: String)
    fun control(c: Control)
    fun hasAudioChoice(): Boolean
    fun hasSubtitles(): Boolean
}

/**
 * The guide: tree | channels | mini video (TV, landscape, tablets), or on a phone held
 * upright video | tabs | one list by levels. Every core call runs off the main
 * thread (a list refresh holds the store's lock while it writes the copies).
 */
class GuideView(private val activity: Activity, private val container: ViewGroup, private val host: GuideHost) {
    private val inflater = LayoutInflater.from(activity)
    private val tv = !touchDevice(activity.packageManager)
    private var layout = currentLayout()
    private val phone get() = layout == Layout.PHONE
    // The views of the layout on screen: relayout() inflates the other one.
    private lateinit var root: View
    private var tree: ListView? = null // TV layout only
    private lateinit var channels: ListView
    private lateinit var title: TextView
    private lateinit var search: EditText
    private lateinit var empty: TextView
    private var info: TextView? = null // TV layout only
    private lateinit var mini: View
    private lateinit var miniLogo: ImageView
    private lateinit var miniName: TextView
    private lateinit var browse: View
    private lateinit var full: ViewGroup
    private var controlRow: ViewGroup? = null // TV layout only
    private var gear: View? = null // phone layout only
    private lateinit var openLinkPane: View
    private lateinit var input: EditText
    private lateinit var error: TextView
    private lateinit var manage: ManagePane

    private val dir = activity.historyDir()
    private val nav = GuideNav()
    private val io = guideIo
    private val main = Handler(Looper.getMainLooper())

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
    private var levels = emptyList<TreeRow>() // the phone's lists or groups, while one of those levels is on screen
    private var marked: String? = null // the phone's playing row, marked in the list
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
        override fun getCount() = if (atLevel()) levels.size else rows.size
        override fun getItem(pos: Int): Any = if (atLevel()) levels[pos] else rows[pos]
        override fun getItemId(pos: Int) = pos.toLong()
        override fun getView(pos: Int, convert: View?, parent: ViewGroup): View {
            val v = convert ?: inflater.inflate(R.layout.channel_row, parent, false)
                .also { if (phone) it.setBackgroundResource(R.drawable.guide_row_bg) } // lit on the playing row
            val logo = v.findViewById<ImageView>(R.id.ch_logo)
            val count = v.findViewById<TextView>(R.id.ch_peers)
            if (atLevel()) return levelRow(v, levels[pos], logo, count)
            val r = rows[pos]
            val name = nameOf(r)
            val playing = phone && r.id == marked
            if (phone) v.isActivated = playing
            v.findViewById<TextView>(R.id.ch_name).text = if (playing) "▶ $name" else name
            logo.visibility = View.VISIBLE
            Logos.into(logo, r.logo, name)
            count.text = peers[r.id]?.toString() ?: "—"
            count.setTextColor(activity.getColor(R.color.accent))
            v.findViewById<TextView>(R.id.ch_remove).apply {
                visibility = if (shown == Node.Recent) View.VISIBLE else View.GONE
                isActivated = pos == armed
                setOnClickListener { forget(r.id) }
            }
            return v
        }
    }

    // A list or a group on the phone: its name, how many it holds, and where it leads.
    private fun levelRow(v: View, r: TreeRow, logo: ImageView, count: TextView): View {
        v.isActivated = false
        logo.visibility = View.GONE
        v.findViewById<View>(R.id.ch_remove).visibility = View.GONE
        val n = r.node
        v.findViewById<TextView>(R.id.ch_name).text = when (n) {
            is Node.Group -> groupName(n.name)
            Node.Manage -> "☰  " + activity.getString(R.string.guide_manage)
            else -> r.label
        }
        val c = when (n) {
            is Node.ListNode -> lists.find { it.id == n.id }?.channels
            is Node.Group -> groups[n.list]?.find { it.name == n.name }?.count
            else -> null
        }
        count.text = if (n == Node.Manage) "" else "${c ?: ""} ›"
        count.setTextColor(activity.getColor(R.color.muted))
        return v
    }

    private fun atLevel() = shown == Node.Lists || shown is Node.ListNode

    private fun currentLayout() = guideLayout(!tv, activity.resources.configuration.orientation == Configuration.ORIENTATION_PORTRAIT)

    init {
        bind()
    }

    /** The layout for the screen as it is now (a phone turned): the same place, the other layout. True when it changed. */
    fun relayout(): Boolean {
        val l = currentLayout()
        if (l == layout) return false
        layout = l
        manage.dismiss()
        bind()
        (nav.selected as? Node.Group)?.let { nav.expanded.add(it.list) } // the TV tree shows where the phone was
        renderPhone()
        renderControls()
        renderTree(focus = nav.selected)
        show(nav.selected, focus = false)
        return true
    }

    private fun bind() {
        val q = if (::search.isInitialized) search.text.toString() else ""
        val link = if (::input.isInitialized) input.text.toString() else "" // kept across a turn, as the query
        container.removeAllViews()
        root = inflater.inflate(if (phone) R.layout.guide_phone else R.layout.guide, container, true)
        tree = root.findViewById(R.id.guide_tree)
        channels = root.findViewById(R.id.guide_channels)
        title = root.findViewById(R.id.guide_title)
        search = root.findViewById(R.id.guide_search)
        empty = root.findViewById(R.id.guide_empty)
        info = root.findViewById(R.id.guide_info)
        mini = root.findViewById(R.id.guide_mini)
        miniLogo = root.findViewById(R.id.guide_mini_logo)
        miniName = root.findViewById(R.id.guide_mini_name)
        browse = root.findViewById(R.id.guide_browse)
        full = root.findViewById(R.id.guide_full)
        controlRow = root.findViewById(R.id.guide_controls)
        gear = root.findViewById(R.id.settings_button)
        // The phone has no Abrir enlace entry: its form is the slot above, where the video goes.
        val slot: ViewGroup? = root.findViewById(R.id.guide_slot)
        openLinkPane = inflater.inflate(R.layout.open_link, slot ?: full, false).also { (slot ?: full).addView(it, 0) }
        input = openLinkPane.findViewById(R.id.input)
        input.setText(link)
        error = openLinkPane.findViewById(R.id.error)
        // A touch screen: the slot holds the focus, so the link field shows no cursor until tapped (also after a dialog).
        slot?.apply {
            isFocusableInTouchMode = true
            requestFocus()
        }
        manage = ManagePane(activity, full) { reload() }
        search.setText(q)
        shown = null
        marked = null
        tree?.adapter = treeAdapter
        channels.adapter = channelAdapter
        tree?.setOnItemClickListener { _, _, pos, _ -> treeRows.getOrNull(pos)?.let { pick(it.node) } }
        channels.onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
            override fun onItemSelected(p: AdapterView<*>?, v: View?, pos: Int, id: Long) = details(pos)
            override fun onNothingSelected(p: AdapterView<*>?) {}
        }
        channels.setOnItemClickListener { _, _, pos, _ ->
            if (atLevel()) return@setOnItemClickListener levels.getOrNull(pos)?.let { show(it.node, focus = false) } ?: Unit
            val row = rows.getOrNull(pos) ?: return@setOnItemClickListener
            details(pos)
            if (row.id == host.playingId() && !host.failed()) host.fullscreen() else host.choose(PlayContext(shown ?: return@setOnItemClickListener, rows, pos))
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
        (slot ?: mini).addOnLayoutChangeListener { v, l, _, r, _, _, _, _, _ ->
            val h = (r - l) * 9 / 16
            if (v.layoutParams.height != h) v.post { v.layoutParams = v.layoutParams.apply { height = h } }
        }
        controlRow?.let { row ->
            for (i in 0 until row.childCount) row.getChildAt(i).setOnClickListener {
                host.control(controlFor(it.id)!!)
                renderControls()
            }
        }
        root.findViewById<View>(R.id.guide_fullscreen)?.setOnClickListener { host.fullscreen() }
        gear?.setOnClickListener { host.openSettings(it) }
        if (phone) title.setOnClickListener { back() }
        val s = { id: Int -> activity.getString(id) }
        for ((id, n) in listOf(R.id.tab_live to Node.Live, R.id.tab_recent to Node.Recent, R.id.tab_lists to Node.Lists, R.id.tab_search to Node.Search("")))
            root.findViewById<TextView>(id)?.apply {
                when (n) {
                    Node.Live -> text = "● " + s(R.string.guide_live)
                    Node.Recent -> text = "↺ " + s(R.string.recent)
                    else -> {}
                }
                setOnClickListener {
                    nav.tab(n)
                    show(if (n is Node.Search) Node.Search(search.text.toString().trim()) else n, focus = false)
                }
            }
        setUpOpenLink()
    }

    /** Phone: Back climbs one level. False at a tab root, and on the TV layout. */
    fun back(): Boolean {
        if (!phone) return false
        val from = nav.selected
        if (!nav.up()) return false
        show(nav.selected, focus = false)
        levels.indexOfFirst { it.node == from }.takeIf { it >= 0 }?.let { channels.setSelection(it) }
        return true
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
        // In the phone's 16:9 slot: the wordmark and the form only.
        if (phone) {
            for (id in listOf(R.id.mark, R.id.tagline, R.id.version)) openLinkPane.findViewById<View>(id).visibility = View.GONE
            val pad = (16 * activity.resources.displayMetrics.density).toInt()
            (openLinkPane as ViewGroup).getChildAt(0).setPadding(pad, pad, pad, pad)
        }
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
        val text = input.text.toString().trim()
        val id = try {
            Mobile.normalize(text)
        } catch (e: Exception) {
            // Any other web link can only be a list.
            if (Regex("(?i)https?://.+").matches(text)) showManage(text) else showError(true)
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
        val playing = host.playingId()
        root.findViewById<View>(R.id.guide_fullscreen)?.visibility = if (tv && playing != null) View.VISIBLE else View.GONE
        controlRow?.let {
            it.visibility = if (playing == null) View.GONE else View.VISIBLE
            it.findViewById<View>(R.id.guide_audio).visibility = if (host.hasAudioChoice()) View.VISIBLE else View.GONE
            // Not on a phone sideways: its column is narrower, and the button is over the video.
            it.findViewById<View>(R.id.guide_picture).visibility = if (tv) View.VISIBLE else View.GONE
            it.findViewById<View>(R.id.guide_subtitles).visibility = if (host.hasSubtitles()) View.VISIBLE else View.GONE
        }
        if (!phone) return
        // The phone's slot: the video while one plays, else Abrir enlace and the gear.
        mini.visibility = if (playing == null) View.GONE else View.VISIBLE
        openLinkPane.visibility = if (playing == null) View.VISIBLE else View.GONE
        gear?.visibility = openLinkPane.visibility
        if (playing != marked) {
            marked = playing
            channelAdapter.notifyDataSetChanged()
        }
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
                    else nav.selected = (if (host.playingId() != null) Node.Recent else startNode(l.isNotEmpty())).forLayout(layout, l.isNotEmpty())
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
            key == KeyEvent.KEYCODE_DPAD_LEFT && rows.isNotEmpty() && leavesSide() -> channels.requestFocus()
            key == KeyEvent.KEYCODE_DPAD_LEFT && intoTree() -> tree!!.requestFocus()
            key == KeyEvent.KEYCODE_DPAD_RIGHT && tree?.hasFocus() == true -> enter()
            key == KeyEvent.KEYCODE_DPAD_RIGHT && channels.hasFocus() && shown == Node.Recent &&
                channels.selectedItemPosition >= 0 -> {
                armed = channels.selectedItemPosition
                channelAdapter.notifyDataSetChanged()
                true
            }
            key == KeyEvent.KEYCODE_DPAD_DOWN && search.hasFocus() -> rows.isEmpty() || channels.requestFocus()
            else -> false
        }
    }

    // Left from under the mini lands on the channels: by geometry it would jump to the tree, or onto a Recent row's ✕.
    private fun leavesSide(): Boolean {
        val side = root.findViewById<ViewGroup>(R.id.guide_side) ?: return false
        return side.hasFocus() && FocusFinder.getInstance().findNextFocus(side, activity.currentFocus, View.FOCUS_LEFT) == null
    }

    // Left lands on the tree: entered by geometry the tree would pick the row beside
    // the focus instead of the one the viewer left it on. A field keeps Left for its cursor.
    private fun intoTree(): Boolean {
        val tree = tree ?: return false
        val from = activity.currentFocus ?: return false
        if (tree.hasFocus() || (from is EditText && from.selectionStart > 0)) return false
        val next = FocusFinder.getInstance().findNextFocus(root as ViewGroup, from, View.FOCUS_LEFT) ?: return false
        // Nothing beside it either: geometry would take something above or below.
        val a = Rect().also(from::getGlobalVisibleRect)
        val b = Rect().also(next::getGlobalVisibleRect)
        return next == tree || a.bottom <= b.top || b.bottom <= a.top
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
            host.openSettings(tree!!)
        }
        is Node.Search -> show(Node.Search(search.text.toString().trim()), focus = true) // the query stays
        else -> show(n, focus = true)
    }

    // Right on a tree row goes into that row, not into the pane another one left on screen.
    private fun enter(): Boolean {
        val at = tree!!.selectedItemPosition
        val r = treeRows.getOrNull(at)
        when {
            r == null || shown?.let { same(it, r.node) } == true -> return focusPane()
            r.expanded -> tree!!.setSelection(at + 1)
            else -> {
                pick(r.node)
                if (r.node == Node.Manage) manage.focus()
            }
        }
        return true
    }

    private fun focusPane(): Boolean = when {
        shown == Node.Manage -> manage.focus()
        full.visibility == View.VISIBLE -> openLinkPane.takeIf { it.visibility == View.VISIBLE }
            ?.findViewById<View>(R.id.input)?.requestFocus() ?: true
        search.visibility == View.VISIBLE && (rows.isEmpty() || search.text.isEmpty()) -> search.requestFocus()
        rows.isNotEmpty() -> channels.requestFocus()
        else -> { // no channels in between; the button takes no focus while nothing plays
            root.findViewById<View>(R.id.guide_fullscreen)?.requestFocus()
            true
        }
    }

    private fun renderTree(focus: Node? = null) {
        val tree = tree ?: return renderTabs()
        val cursor = treeRows.getOrNull(tree.selectedItemPosition)?.node
        treeRows = nav.rows(lists, ::groupsOf)
        treeAdapter.notifyDataSetChanged()
        val sel = treeRows.indexOfFirst { same(it.node, nav.selected) }
        tree.clearChoices()
        if (sel >= 0) tree.setItemChecked(sel, true)
        fun row(n: Node?) = treeRows.indexOfFirst { n != null && same(it.node, n) }
        // Rows come and go with the lists: the cursor stays on its row, or goes to the pane's once that is gone.
        val at = if (focus != null) row(focus) else row(cursor).takeIf { it >= 0 } ?: sel
        if (at >= 0 && (focus != null || at != tree.selectedItemPosition)) tree.setSelection(at)
    }

    private fun groupsOf(id: String) = groups[id].orEmpty()

    // The tree has one Search row, whatever was typed.
    private fun same(a: Node, b: Node) = a == b || (a is Node.Search && b is Node.Search)

    // The phone's tabs: Lists stays lit through its levels and Gestionar listas.
    private fun renderTabs() {
        val n = nav.selected
        root.findViewById<View>(R.id.tab_live)?.isActivated = n == Node.Live
        root.findViewById<View>(R.id.tab_recent)?.isActivated = n == Node.Recent
        root.findViewById<View>(R.id.tab_lists)?.isActivated = n == Node.Lists || n is Node.ListNode || n is Node.Group || n == Node.Manage
        root.findViewById<View>(R.id.tab_search)?.isActivated = n is Node.Search
    }

    /** Fills the pane with n; focus moves the remote into it once it has something to land on. */
    private fun show(node: Node, focus: Boolean) {
        val n = node.forLayout(layout, lists.isNotEmpty())
        nav.selected = n
        renderTabs()
        val sel = treeRows.indexOfFirst { same(it.node, n) }
        if (sel >= 0) tree?.setItemChecked(sel, true)
        val whole = n == Node.OpenLink || n == Node.Manage
        full.visibility = if (whole) View.VISIBLE else View.GONE
        browse.visibility = if (whole) View.GONE else View.VISIBLE
        if (!phone) openLinkPane.visibility = if (n == Node.OpenLink) View.VISIBLE else View.GONE
        manage.view.visibility = if (n == Node.Manage) View.VISIBLE else View.GONE
        if (whole) {
            shown = n
            channelAdapter.notifyDataSetChanged() // its count follows shown (a phone level or channels)
            if (n == Node.Manage) manage.render(lists)
            if (focus && n == Node.OpenLink && tv) openLinkPane.findViewById<View>(R.id.input).requestFocus()
            else if (focus && tree?.hasFocus() == false) tree?.requestFocus()
            return
        }
        search.visibility = if (n is Node.Search) View.VISIBLE else View.GONE
        if (n is Node.Search && search.text.toString().trim() != n.q) search.setText(n.q)
        title.text = when (n) {
            Node.Live -> activity.getString(R.string.guide_live)
            Node.Recent -> if (phone) "" else activity.getString(R.string.recent) // the tab says it
            is Node.Search -> if (phone) "" else activity.getString(R.string.guide_search)
            is Node.Group -> if (phone) crumb(n) else "${groupName(n.name)} · ${listLabel(n.list)}"
            Node.Lists, is Node.ListNode -> crumb(n)
            else -> ""
        }
        if (phone) title.visibility = if (title.text.isEmpty()) View.GONE else View.VISIBLE
        if (n == Node.Lists || n is Node.ListNode) { // the phone's levels: nothing to load
            shown = n
            rows = emptyList()
            levels = levelRows(n, lists, ::groupsOf)
            channelAdapter.notifyDataSetChanged()
            channels.setSelection(0)
            empty.visibility = View.GONE
            details(-1)
            return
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
            (tree?.hasFocus() == true && treeRows.getOrNull(tree?.selectedItemPosition ?: -1)?.node?.let { same(it, n) } == true))
        if (r.isNotEmpty()) landing = false
        val focus = focusAsked || land
        val poll = pollAsked && !land
        val keep = if (shown == n) channels.selectedItemPosition.coerceAtLeast(0) else 0
        val selected = rows.getOrNull(keep)?.id.orEmpty()
        val top = channels.selectedView?.top ?: 0 // a poll keeps the row where it is on screen
        shown = n
        rows = r
        levels = emptyList()
        armed = -1
        channelAdapter.notifyDataSetChanged()
        val playing = Playing.ctx?.takeIf { it.node == n }?.let { it.rows.getOrNull(it.index)?.id } ?: host.playingId().orEmpty()
        val at = focusIndex(r, if (poll) selected else playing, keep)
        if (r.isNotEmpty()) if (poll) channels.setSelectionFromTop(at, top) else channels.setSelection(at)
        empty.text = when {
            r.isNotEmpty() -> ""
            n == Node.Live -> if (lists.isEmpty()) activity.getString(R.string.lists_none) else liveText()
            n == Node.Recent -> activity.getString(R.string.recent_none)
            n is Node.Search && n.q.isNotEmpty() -> activity.getString(R.string.search_none)
            else -> ""
        }
        empty.visibility = if (empty.text.isEmpty()) View.GONE else View.VISIBLE
        if (n == Node.Live) (live as? LiveState.Rows)?.let { title.text = activity.getString(R.string.live_count, it.rows.size) }
        details(if (r.isEmpty()) -1 else at)
        if (focus && r.isNotEmpty() && !search.hasFocus()) channels.requestFocus()
        else if (focus && n is Node.Search && r.isEmpty()) search.requestFocus()
    }

    private fun listLabel(id: String) = lists.find { it.id == id }?.label.orEmpty()

    // The phone's breadcrumb: Todas las listas › list › group.
    private fun crumb(n: Node): String = listOfNotNull(
        activity.getString(R.string.guide_all_lists),
        (n as? Node.ListNode)?.id?.let(::listLabel) ?: (n as? Node.Group)?.list?.let(::listLabel),
        (n as? Node.Group)?.name?.let(::groupName),
    ).joinToString(" › ")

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
            info?.text = ""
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
        info?.text = SpannableStringBuilder(name).apply {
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
