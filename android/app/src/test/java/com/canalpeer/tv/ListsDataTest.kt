package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ListsDataTest {
    private val info = """{"id":"a1","url":"https://u:p@h/x/l.m3u?t=1","name":"","channels":905,"unsupported":2,
        "fetchedAt":100,"failedSince":200,"err":"timeout","broken":[{"url":"http://h/y","err":"http_404","shown":"h/…/y"}],
        "groups":7,"shown":"h/…/l.m3u","label":"h/…/l.m3u","status":"down"}"""

    @Test fun parsesAList() = assertEquals(
        listOf(ListInfo("a1", "https://u:p@h/x/l.m3u?t=1", "", 905, 7, 2, 100, 200, "timeout", "h/…/l.m3u", "h/…/l.m3u", "down",
            listOf("h/…/y" to "http_404"))),
        parseLists("[$info]"))

    @Test fun slotsCountLinkedLists() {
        assertEquals(3, parseLists("""[{"id":"w","slots":3}]""")[0].slots)
        assertEquals(1, parseLists("""[{"id":"m"}]""")[0].slots) // an older core: the list itself
    }

    @Test fun parsesOneInfo() = assertEquals("a1", parseInfo(info)?.id)

    @Test fun refreshErrorIsNull() = assertNull(parseInfo("[]"))

    @Test fun badJsonIsEmpty() {
        assertTrue(parseLists("nope").isEmpty())
        assertNull(parseInfo("nope"))
        assertTrue(parseGroups("nope").isEmpty())
        assertTrue(parseChannels("nope").isEmpty())
    }

    @Test fun labelAsGiven() = assertEquals("Mine", parseLists("""[{"id":"b","label":"Mine","shown":"h/l"}]""")[0].label)

    @Test fun parsesGroups() = assertEquals(
        listOf(GroupRow("⚽ Liga", 14), GroupRow("", 3)),
        parseGroups("""[{"name":"⚽ Liga","count":14},{"name":"","count":3}]"""))

    @Test fun peersAbsentIsZero() = assertEquals(
        listOf(ChannelRow("x", "X", "http://l/x.png", 0), ChannelRow("y", "", "", 4)),
        parseChannels("""[{"id":"x","name":"X","logo":"http://l/x.png"},{"id":"y","name":"","logo":"","peers":4}]"""))

    @Test fun liveWaiting() = assertEquals(LiveState.Waiting(12),
        parseLive("""{"state":"waiting","channels":[],"noData":false,"waiting":12}"""))

    @Test fun liveNoData() = assertEquals(LiveState.NoData,
        parseLive("""{"state":"noData","channels":[],"noData":true,"waiting":0}"""))

    @Test fun liveNobody() = assertEquals(LiveState.Nobody,
        parseLive("""{"state":"nobody","channels":[],"noData":false,"waiting":0}"""))

    @Test fun liveRows() = assertEquals(LiveState.Rows(listOf(ChannelRow("x", "X", "", 9))),
        parseLive("""{"state":"rows","channels":[{"id":"x","name":"X","logo":"","peers":9}],"noData":false,"waiting":3}"""))

    @Test fun liveUnknownIsNobody() {
        assertEquals(LiveState.Nobody, parseLive("""{"state":"later"}"""))
        assertEquals(LiveState.Nobody, parseLive("nope"))
    }

    @Test fun peersZeroIsKnownAbsentIsNot() {
        val p = parsePeers("""{"state":"nobody","channels":[],"peers":{"a":0,"b":4}}""")
        assertEquals(mapOf("a" to 0, "b" to 4), p)
        assertEquals(emptyMap<String, Int>(), parsePeers("nope"))
    }

    private fun withStatus(s: String) = parseLists("""[{"id":"a","fetchedAt":100,"failedSince":200,"err":"timeout","status":"$s"}]""")[0]

    @Test fun statusFine() = assertEquals(ListStatus.Fine(100), listStatus(withStatus("fine")))

    @Test fun statusDown() = assertEquals(ListStatus.Down(200, "timeout"), listStatus(withStatus("down")))

    @Test fun statusNever() = assertEquals(ListStatus.Never("timeout"), listStatus(withStatus("never")))
}
