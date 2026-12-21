package com.canalpeer.tv

import kotlin.math.abs
import org.json.JSONArray

// The guide's navigation, without views: the tree, where it starts, and the
// context a channel was chosen from (zapping moves through it).

const val LIVE_EVERY_MS = 60_000L // the core answers from its cache and refreshes the stale behind

sealed interface Node {
    object OpenLink : Node
    object Live : Node
    object Recent : Node
    data class Search(val q: String) : Node
    data class ListNode(val id: String) : Node
    data class Group(val list: String, val name: String) : Node
    object Lists : Node // the phone's root level (Task 10)
    object Manage : Node
    object Settings : Node
}

/** label: a list's label or a group's name; the fixed nodes are worded by the view. */
data class TreeRow(val node: Node, val label: String, val depth: Int, val expanded: Boolean)

fun startNode(hasLists: Boolean): Node = if (hasLists) Node.Live else Node.OpenLink

class GuideNav {
    var selected: Node = Node.OpenLink
    val expanded: MutableSet<String> = mutableSetOf()

    fun rows(lists: List<ListInfo>, groups: (String) -> List<GroupRow>): List<TreeRow> = buildList {
        listOf(Node.OpenLink, Node.Live, Node.Recent, Node.Search("")).forEach { add(TreeRow(it, "", 0, false)) }
        for (l in lists) {
            val open = l.id in expanded
            add(TreeRow(Node.ListNode(l.id), l.label, 0, open))
            if (open) groups(l.id).forEach { add(TreeRow(Node.Group(l.id, it.name), it.name, 1, false)) }
        }
        add(TreeRow(Node.Manage, "", 0, false))
        add(TreeRow(Node.Settings, "", 0, false))
    }

    fun toggle(listId: String) {
        if (!expanded.remove(listId)) expanded.add(listId)
    }

    /** The phone's Back: Group → its list → Lists (Gestionar listas too). False at a tab root. */
    fun up(): Boolean {
        selected = when (val s = selected) {
            is Node.Group -> Node.ListNode(s.list)
            is Node.ListNode, Node.Manage -> Node.Lists
            else -> return false
        }
        return true
    }

    /** A phone tab: its root, whatever level the last visit left. */
    fun tab(n: Node) {
        selected = n
    }

    fun showPlaying(ctx: PlayContext) {
        selected = ctx.node
        (ctx.node as? Node.Group)?.let { expanded.add(it.list) }
    }
}

enum class Layout { TV, PHONE }

/** The phone layout only on a touch screen held upright; landscape phones and tablets get the TV's. */
fun guideLayout(touch: Boolean, portrait: Boolean) = if (touch && portrait) Layout.PHONE else Layout.TV

/** A phone (not a tablet) turned sideways while a channel plays: the video takes the screen. */
fun rotateToFullscreen(touch: Boolean, smallestWidthDp: Int, portrait: Boolean, playing: Boolean) =
    touch && smallestWidthDp < 600 && !portrait && playing

/** A vertical swipe of at least minPx: up = +1 (next), down = -1; anything else 0. */
fun swipeDelta(dx: Float, dy: Float, minPx: Float): Int = when {
    abs(dy) <= abs(dx) || abs(dy) < minPx -> 0
    dy < 0 -> 1
    else -> -1
}

/** The phone's list levels: the lists then Gestionar listas, or one list's groups. */
fun levelRows(n: Node, lists: List<ListInfo>, groups: (String) -> List<GroupRow>): List<TreeRow> = when (n) {
    Node.Lists -> lists.map { TreeRow(Node.ListNode(it.id), it.label, 0, false) } + TreeRow(Node.Manage, "", 0, false)
    is Node.ListNode -> groups(n.id).map { TreeRow(Node.Group(n.id, it.name), it.name, 1, false) }
    else -> emptyList()
}

/** A node the layout has: the phone has Abrir enlace above its tabs, the TV no list levels. */
fun Node.forLayout(l: Layout, hasLists: Boolean): Node = when {
    l == Layout.PHONE && (this == Node.OpenLink || this == Node.Settings) -> Node.Lists
    l == Layout.TV && (this == Node.Lists || this is Node.ListNode) -> startNode(hasLists)
    else -> this
}

/** The row with playingId, else fallback kept inside the rows. */
fun focusIndex(rows: List<ChannelRow>, playingId: String, fallback: Int): Int =
    rows.indexOfFirst { it.id == playingId }.takeIf { it >= 0 } ?: fallback.coerceIn(0, maxOf(rows.size - 1, 0))

data class PlayContext(val node: Node, val rows: List<ChannelRow>, val index: Int)

/** The context zapped by delta rows (Mobile.zapIndex decides), or null when there is nowhere to go. */
fun PlayContext.step(delta: Int, zapIndex: (ids: String, index: Int, delta: Int) -> Int): PlayContext? {
    val i = zapIndex(JSONArray(rows.map { it.id }).toString(), index, delta)
    return if (i < 0) null else copy(index = i)
}

/** The context once id plays: kept if its row is id, moved to id's first row, or null when id is not in it. */
fun PlayContext.realign(id: String): PlayContext? = when {
    rows.getOrNull(index)?.id == id -> this
    else -> rows.indexOfFirst { it.id == id }.takeIf { it >= 0 }?.let { copy(index = it) }
}

/** Process-wide: the guide restores from it, the player zaps with it. */
object Playing {
    var ctx: PlayContext? = null
}
