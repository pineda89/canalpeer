package com.canalpeer.tv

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

    fun showPlaying(ctx: PlayContext) {
        selected = ctx.node
        (ctx.node as? Node.Group)?.let { expanded.add(it.list) }
    }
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
