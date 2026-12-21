package com.canalpeer.tv

import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.TrackSelectionParameters
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import java.util.Locale

/** Every track of one type the device can play (media3 lists teletext too, but cannot render it). */
fun trackOptions(tracks: Tracks, type: Int) = tracks.groups.filter { it.type == type }
    .flatMap { g -> (0 until g.length).filter(g::isTrackSupported).map { g to it } }

/** The track's own label, else its language in the viewer's (capitalised: "español"); null when it has neither ("und"). */
fun trackName(f: Format): String? = f.label
    ?: f.language?.let { Locale.forLanguageTag(it).displayLanguage }?.takeIf { it.isNotBlank() }?.replaceFirstChar { it.titlecase() }

/** The subtitles menu: Off, then one row per track. */
fun subtitleRows(options: List<Pair<Tracks.Group, Int>>, off: String, trackN: (Int) -> String) =
    listOf(off) + options.mapIndexed { i, (g, t) -> trackName(g.getTrackFormat(t)) ?: trackN(i + 1) }

/** The marked row of [subtitleRows]: 0 = Off. */
fun subtitleRow(options: List<Pair<Tracks.Group, Int>>, params: TrackSelectionParameters): Int =
    if (C.TRACK_TYPE_TEXT in params.disabledTrackTypes) 0
    else options.indexOfFirst { (g, t) -> g.isTrackSelected(t) } + 1

/**
 * Off (null) or one track. Off is set explicitly on every new player, so a channel starts
 * without subtitles whatever Android's caption settings say.
 */
fun TrackSelectionParameters.withSubtitles(choice: Pair<Tracks.Group, Int>?): TrackSelectionParameters {
    val b = buildUpon().clearOverridesOfType(C.TRACK_TYPE_TEXT).setTrackTypeDisabled(C.TRACK_TYPE_TEXT, choice == null)
    if (choice != null) b.setOverrideForType(TrackSelectionOverride(choice.first.mediaTrackGroup, choice.second))
    return b.build()
}
