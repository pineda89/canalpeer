package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class BackTest {
    @Test fun closesTheControlsFirst() =
        assertEquals(Back.HIDE_CONTROLS, backAction(controlsShown = true, updateWaiting = true, guideShown = false, playing = true))

    @Test fun fullscreenGoesToTheGuideWithTheMini() =
        assertEquals(Back.GUIDE, backAction(false, false, guideShown = false, playing = true))

    // Then the entry guide, whose Back leaves the app: no loop back to full screen.
    @Test fun guideWithTheMiniStopsTheVideo() =
        assertEquals(Back.STOP, backAction(false, false, guideShown = true, playing = true))

    @Test fun badLinkReturnsToWhereverItCameFrom() =
        assertEquals(Back.CALLER, backAction(controlsShown = false, updateWaiting = false))

    // Updates are offered on the launcher: a viewer who only ever opens links must still see them.
    @Test fun badLinkGoesToTheLauncherWhenAnUpdateWaits() =
        assertEquals(Back.LAUNCHER, backAction(controlsShown = false, updateWaiting = true))

    @Test fun guideWithNothingPlayingGoesToTheLauncher() =
        assertEquals(Back.LAUNCHER, backAction(false, false, guideShown = true, playing = false))
}
