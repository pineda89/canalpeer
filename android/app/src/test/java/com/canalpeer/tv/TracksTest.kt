package com.canalpeer.tv

import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.TrackGroup
import androidx.media3.common.TrackSelectionParameters
import androidx.media3.common.Tracks
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TracksTest {
    private fun text(lang: String?, supported: Boolean = true, selected: Boolean = false) =
        Tracks.Group(
            TrackGroup(Format.Builder().setSampleMimeType(MimeTypes.APPLICATION_DVBSUBS).setLanguage(lang).build()),
            false,
            intArrayOf(if (supported) C.FORMAT_HANDLED else C.FORMAT_UNSUPPORTED_SUBTYPE),
            booleanArrayOf(selected),
        )

    private val audio = Tracks.Group(
        TrackGroup(Format.Builder().setSampleMimeType(MimeTypes.AUDIO_AAC).build()),
        false, intArrayOf(C.FORMAT_HANDLED), booleanArrayOf(true),
    )

    @Test fun onlySupportedTextTracksAreListed() {
        val teletext = text("eng", supported = false)
        val tracks = Tracks(listOf(audio, text("spa"), teletext))
        assertEquals(1, trackOptions(tracks, C.TRACK_TYPE_TEXT).size)
        assertEquals(1, trackOptions(tracks, C.TRACK_TYPE_AUDIO).size)
        assertTrue(trackOptions(Tracks(listOf(audio)), C.TRACK_TYPE_TEXT).isEmpty())
    }

    @Test fun rowsAreOffThenEachTrack() {
        val options = trackOptions(Tracks(listOf(text("spa"), text("und"), text(null))), C.TRACK_TYPE_TEXT)
        val rows = subtitleRows(options, "Off") { "Track $it" }
        assertEquals("Off", rows[0])
        assertEquals(java.util.Locale.forLanguageTag("es").displayLanguage.replaceFirstChar { it.titlecase() }, rows[1])
        assertEquals(listOf("Track 2", "Track 3"), rows.drop(2))
    }

    @Test fun offByDefaultThenAChoiceThenOffAgain() {
        val spa = text("spa", selected = true)
        val options = trackOptions(Tracks(listOf(spa)), C.TRACK_TYPE_TEXT)
        // A new player (every channel) gets Off, even if the group reports a selection.
        val off = TrackSelectionParameters.DEFAULT.withSubtitles(null)
        assertTrue(C.TRACK_TYPE_TEXT in off.disabledTrackTypes)
        assertEquals(0, subtitleRow(options, off))
        val on = off.withSubtitles(options[0])
        assertFalse(C.TRACK_TYPE_TEXT in on.disabledTrackTypes)
        assertEquals(1, on.overrides.size)
        assertEquals(1, subtitleRow(options, on))
        val offAgain = on.withSubtitles(null)
        assertTrue(C.TRACK_TYPE_TEXT in offAgain.disabledTrackTypes)
        assertTrue(offAgain.overrides.isEmpty())
    }
}
