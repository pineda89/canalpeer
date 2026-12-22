package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class ZapKeysTest {
    @Test fun movieSeeks() = assertEquals(UpDown.SEEK, upDownAction(vod = true, inContext = true))

    @Test fun liveInContextZaps() = assertEquals(UpDown.ZAP, upDownAction(vod = false, inContext = true))

    @Test fun liveWithoutContextDoesNothing() = assertEquals(UpDown.NONE, upDownAction(vod = false, inContext = false))
}
