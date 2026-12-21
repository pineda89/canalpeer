package com.canalpeer.tv

import org.json.JSONArray
import org.json.JSONObject

// The core's lists JSON (Mobile.lists, listGroups, listChannels, live) as data.
// Derived values (label, status, Live state) come from the core: only mapped here.

data class ListInfo(
    val id: String, val url: String, val name: String, val channels: Int, val groups: Int, val unsupported: Int,
    val fetchedAt: Long, val failedSince: Long, val err: String, val shown: String, val label: String, val status: String,
    val broken: List<Pair<String, String>>, // shown, err
    val slots: Int = 1, // of the 20: itself and the lists it points to
)

data class GroupRow(val name: String, val count: Int)

data class ChannelRow(val id: String, val name: String, val logo: String, val peers: Int)

private fun info(o: JSONObject): ListInfo {
    val b = o.optJSONArray("broken") ?: JSONArray()
    return ListInfo(o.getString("id"), o.optString("url"), o.optString("name"), o.optInt("channels"), o.optInt("groups"),
        o.optInt("unsupported"), o.optLong("fetchedAt"), o.optLong("failedSince"), o.optString("err"), o.optString("shown"),
        o.optString("label"), o.optString("status"),
        (0 until b.length()).map { b.getJSONObject(it).let { n -> n.optString("shown") to n.optString("err") } },
        o.optInt("slots", 1))
}

private fun <T> objects(json: String, f: (JSONObject) -> T): List<T> = try {
    JSONArray(json).let { a -> (0 until a.length()).map { f(a.getJSONObject(it)) } }
} catch (e: Exception) {
    emptyList()
}

fun parseLists(json: String): List<ListInfo> = objects(json, ::info)

/** Null for "[]": ListsRefresh answers that on error. */
fun parseInfo(json: String): ListInfo? = try {
    info(JSONObject(json))
} catch (e: Exception) {
    null
}

fun parseGroups(json: String): List<GroupRow> = objects(json) { GroupRow(it.optString("name"), it.optInt("count")) }

private fun channel(o: JSONObject) = ChannelRow(o.getString("id"), o.optString("name"), o.optString("logo"), o.optInt("peers"))

fun parseChannels(json: String): List<ChannelRow> = objects(json, ::channel)

sealed interface LiveState {
    data class Rows(val rows: List<ChannelRow>) : LiveState
    data class Waiting(val n: Int) : LiveState
    object NoData : LiveState
    object Nobody : LiveState
}

fun parseLive(json: String): LiveState = try {
    parseLive(JSONObject(json))
} catch (e: Exception) {
    LiveState.Nobody
}

fun parseLive(o: JSONObject): LiveState = try {
    when (o.optString("state")) {
        "rows" -> LiveState.Rows(parseChannels(o.optJSONArray("channels")?.toString() ?: "[]"))
        "waiting" -> LiveState.Waiting(o.optInt("waiting"))
        "noData" -> LiveState.NoData
        else -> LiveState.Nobody
    }
} catch (e: Exception) {
    LiveState.Nobody
}

/** Every checked channel's peers: absent = never checked, 0 = nobody. */
fun parsePeers(json: String): Map<String, Int> = try {
    parsePeers(JSONObject(json))
} catch (e: Exception) {
    emptyMap()
}

fun parsePeers(live: JSONObject): Map<String, Int> = try {
    val o = live.optJSONObject("peers") ?: JSONObject()
    o.keys().asSequence().associateWith { o.getInt(it) }
} catch (e: Exception) {
    emptyMap()
}

sealed interface ListStatus {
    data class Fine(val fetchedAt: Long) : ListStatus
    data class Down(val since: Long, val err: String) : ListStatus
    data class Never(val err: String) : ListStatus
}

fun listStatus(i: ListInfo): ListStatus = when (i.status) {
    "fine" -> ListStatus.Fine(i.fetchedAt)
    "down" -> ListStatus.Down(i.failedSince, i.err)
    else -> ListStatus.Never(i.err)
}
