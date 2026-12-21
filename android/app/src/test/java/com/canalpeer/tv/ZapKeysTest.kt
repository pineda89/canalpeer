package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class ZapKeysTest {
    @Test fun movieSeeks() = assertEquals(UpDown.SEEK, upDownAction(vod = true, inContext = true))

    @Test fun liveInContextZaps() = assertEquals(UpDown.ZAP, upDownAction(vod = false, inContext = true))

    @Test fun liveWithoutContextDoesNothing() = assertEquals(UpDown.NONE, upDownAction(vod = false, inContext = false))

    @Test fun okOpensGuideOnLive() = assertEquals(Ok.GUIDE, okAction(vod = false))

    // A movie keeps its seek controls on OK.
    @Test fun okShowsControlsOnMovie() = assertEquals(Ok.CONTROLS, okAction(vod = true))
}
