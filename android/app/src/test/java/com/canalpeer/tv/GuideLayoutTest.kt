package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class GuideLayoutTest {
    @Test fun tvIsAlwaysTvLayout() = assertEquals(Layout.TV, guideLayout(false, true))

    @Test fun phonePortrait() = assertEquals(Layout.PHONE, guideLayout(true, true))

    @Test fun landscapeIsTvLayout() = assertEquals(Layout.TV, guideLayout(true, false))

    @Test fun phoneRotatedWhilePlayingGoesFullscreen() = assertTrue(rotateToFullscreen(true, 400, false, true))

    @Test fun tabletRotatedKeepsGuide() = assertFalse(rotateToFullscreen(true, 700, false, true))

    @Test fun nothingPlayingNoFullscreen() {
        assertFalse(rotateToFullscreen(true, 400, false, false))
        assertFalse(rotateToFullscreen(true, 400, true, true))
        assertFalse(rotateToFullscreen(false, 400, false, true))
    }

    @Test fun swipeUpIsNext() = assertEquals(1, swipeDelta(0f, -200f, 60f))

    @Test fun swipeDownIsPrevious() = assertEquals(-1, swipeDelta(10f, 200f, 60f))

    @Test fun sidewaysOrShortIsNothing() {
        assertEquals(0, swipeDelta(200f, -100f, 60f))
        assertEquals(0, swipeDelta(0f, -59f, 60f))
        assertEquals(1, swipeDelta(0f, -60f, 60f)) // the threshold counts, as iOS's >= 60
        assertEquals(0, swipeDelta(80f, 80f, 60f))
    }

    @Test fun upClimbsLevels() {
        val nav = GuideNav().apply { selected = Node.Group("A", "F1") }
        assertTrue(nav.up())
        assertEquals(Node.ListNode("A"), nav.selected)
        assertTrue(nav.up())
        assertEquals(Node.Lists, nav.selected)
        assertFalse(nav.up())
        assertEquals(Node.Lists, nav.selected)
    }

    @Test fun manageClimbsToLists() {
        val nav = GuideNav().apply { selected = Node.Manage }
        assertTrue(nav.up())
        assertEquals(Node.Lists, nav.selected)
    }

    @Test fun tabResetsLevel() {
        val nav = GuideNav().apply { selected = Node.Group("A", "F1") }
        nav.tab(Node.Live)
        assertEquals(Node.Live, nav.selected)
        assertFalse(nav.up())
        nav.tab(Node.Lists)
        assertFalse(nav.up())
    }

    @Test fun levelRows() {
        val lists = listOf(ListInfo("A", "", "", 3, 2, 0, 0, 0, "", "", "A", "fine", emptyList()))
        val groups = { _: String -> listOf(GroupRow("F1", 2), GroupRow("", 1)) }
        assertEquals(listOf(Node.ListNode("A"), Node.Manage), levelRows(Node.Lists, lists, groups).map { it.node })
        assertEquals(listOf(Node.Group("A", "F1"), Node.Group("A", "")), levelRows(Node.ListNode("A"), lists, groups).map { it.node })
    }

    @Test fun eachLayoutShowsItsOwnNodes() {
        assertEquals(Node.Lists, Node.OpenLink.forLayout(Layout.PHONE, false))
        assertEquals(Node.Live, Node.Lists.forLayout(Layout.TV, true))
        assertEquals(Node.OpenLink, Node.ListNode("A").forLayout(Layout.TV, false))
        assertEquals(Node.Group("A", "F1"), Node.Group("A", "F1").forLayout(Layout.TV, true))
    }
}
