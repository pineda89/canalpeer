package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ControlRowsTest {
    @Test fun bothRowsMapToSameControl() {
        val pairs = mapOf(
            Control.PLAY_PAUSE to (R.id.playPause to R.id.guide_play_pause),
            Control.AUDIO to (R.id.audioButton to R.id.guide_audio),
            Control.SUBTITLES to (R.id.subtitlesButton to R.id.guide_subtitles),
            Control.PICTURE to (R.id.pictureButton to R.id.guide_picture),
            Control.INFO to (R.id.infoButton to R.id.guide_info_button),
            Control.STOP to (R.id.stop to R.id.guide_stop),
            Control.SETTINGS to (R.id.settingsButton to R.id.guide_settings),
        )
        for ((c, ids) in pairs) {
            assertEquals(c, controlFor(ids.first))
            assertEquals(c, controlFor(ids.second))
        }
    }

    @Test fun unknownViewIsNull() = assertNull(controlFor(R.id.back5))
}
