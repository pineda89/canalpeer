package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class GuideTest {
    private fun list(id: String) = ListInfo(id, "", "", 0, 0, 0, 0, 0, "", "", id, "fine", emptyList())
    private val lists = listOf(list("A"), list("B"))
    private val groups = { id: String -> if (id == "A") listOf(GroupRow("F1", 2), GroupRow("", 1)) else listOf(GroupRow("G", 1)) }
    private fun ch(id: String) = ChannelRow(id, id, "", 0)

    @Test fun startsOnOpenLinkWithoutLists() = assertEquals(Node.OpenLink, startNode(false))

    @Test fun startsOnLiveWithLists() = assertEquals(Node.Live, startNode(true))

    @Test fun treeRowsInOrder() {
        val nav = GuideNav().apply { toggle("A") }
        val rows = nav.rows(lists, groups)
        assertEquals(listOf(Node.OpenLink, Node.Live, Node.Recent, Node.Search(""), Node.ListNode("A"), Node.Group("A", "F1"),
            Node.Group("A", ""), Node.ListNode("B"), Node.Manage, Node.Settings), rows.map { it.node })
        assertEquals(listOf(1, 1), rows.filter { it.node is Node.Group }.map { it.depth })
        assertTrue(rows.first { it.node == Node.ListNode("A") }.expanded)
    }

    @Test fun collapseHidesGroups() {
        val nav = GuideNav().apply { toggle("A"); toggle("A") }
        assertTrue(nav.rows(lists, groups).none { it.node is Node.Group })
    }

    @Test fun playingContextExpandsItsList() {
        val nav = GuideNav()
        nav.showPlaying(PlayContext(Node.Group("B", "F1"), listOf(ch("a"), ch("b"), ch("c"), ch("d")), 3))
        assertEquals(Node.Group("B", "F1"), nav.selected)
        assertTrue("B" in nav.expanded)
    }

    @Test fun playingFromLiveSelectsLive() {
        val nav = GuideNav()
        nav.showPlaying(PlayContext(Node.Live, listOf(ch("a")), 0))
        assertEquals(Node.Live, nav.selected)
        assertTrue(nav.expanded.isEmpty())
    }

    @Test fun focusFollowsPlayingId() {
        val rows = listOf(ch("A"), ch("B"), ch("C"))
        assertEquals(2, focusIndex(rows, "C", 0))
        assertEquals(2, focusIndex(rows, "Z", 7))
        assertEquals(1, focusIndex(rows, "Z", 1))
        assertEquals(0, focusIndex(emptyList(), "A", 5))
    }

    @Test fun pollKeepsTheSelectedChannelWhenRowsReorder() {
        val before = listOf(ch("A"), ch("B"), ch("C"))
        val after = listOf(ch("C"), ch("A"), ch("B"))
        val selected = before[1].id
        assertEquals(2, focusIndex(after, selected, 1))
    }

    @Test fun stepPassesIdsAndPosition() {
        val ctx = PlayContext(Node.Live, listOf(ch("A"), ch("B"), ch("A")), 2)
        var got: Triple<String, Int, Int>? = null
        val next = ctx.step(1) { ids, i, d -> got = Triple(ids, i, d); 1 }
        assertEquals(Triple("""["A","B","A"]""", 2, 1), got)
        assertEquals(1, next?.index)
        assertNull(ctx.step(1) { _, _, _ -> -1 })
    }

    // A link from a phone or a zap re-aligns the context on the channel that plays.
    @Test fun realignKeepsMovesOrDrops() {
        val ctx = PlayContext(Node.Live, listOf(ch("a"), ch("b"), ch("a")), 2)
        assertEquals(ctx, ctx.realign("a")) // a zapped duplicate stays where it is
        assertEquals(1, ctx.realign("b")?.index)
        assertNull(ctx.realign("z"))
    }
}
