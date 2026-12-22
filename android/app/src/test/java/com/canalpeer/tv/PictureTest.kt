package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class PictureTest {
    @Test fun cycles() = assertEquals(listOf(Picture.FILL, Picture.STRETCH, Picture.FIT), Picture.entries.map { it.next() })

    @Test fun unknownIdIsFit() {
        assertEquals(Picture.FIT, pictureOf("zoom"))
        assertEquals(Picture.FIT, pictureOf(null))
        assertEquals(Picture.STRETCH, pictureOf("stretch"))
    }

    @Test fun onlyFullScreenSidewaysUsesTheChoice() {
        assertEquals(Picture.FILL, shownPicture(Picture.FILL, mini = false, pip = false, portrait = false))
        assertEquals(Picture.FIT, shownPicture(Picture.FILL, mini = true, pip = false, portrait = false))
        assertEquals(Picture.FIT, shownPicture(Picture.STRETCH, mini = false, pip = true, portrait = false))
        assertEquals(Picture.FIT, shownPicture(Picture.FILL, mini = false, pip = false, portrait = true))
    }
}
