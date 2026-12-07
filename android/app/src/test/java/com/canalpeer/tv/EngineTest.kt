package com.canalpeer.tv

import com.canalpeer.tv.EngineStep.LOCK
import com.canalpeer.tv.EngineStep.LOST
import com.canalpeer.tv.EngineStep.NONE
import com.canalpeer.tv.EngineStep.START
import com.canalpeer.tv.EngineStep.STOP
import com.canalpeer.tv.EngineStep.UNLOCK
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class EngineTest {
    private fun step(want: Boolean, started: Boolean = false, running: Boolean = started, active: Boolean = false, locked: Boolean = false) =
        engineStep(want, started, running, active, locked)

    @Test fun startsWhenWantedAndStopsWhenNot() {
        assertEquals(START, step(want = true))
        assertEquals(STOP, step(want = false, started = true))
        assertEquals(NONE, step(want = false))
    }

    @Test fun locksOnlyWhileAChannelPlays() {
        assertEquals(LOCK, step(want = true, started = true, active = true))
        assertEquals(NONE, step(want = true, started = true, active = true, locked = true))
        assertEquals(UNLOCK, step(want = true, started = true, locked = true))
        assertEquals(NONE, step(want = true, started = true))
    }

    @Test fun anEngineThatDiedIsLost() =
        assertEquals(LOST, step(want = true, started = true, running = false, locked = true))

    // The worker as EngineService runs it, against a fake engine: each wish is
    // applied until nothing is left to do.
    private fun replay(wants: List<Boolean>): List<EngineStep> {
        val done = mutableListOf<EngineStep>()
        var started = false
        for (want in wants) {
            while (true) {
                val s = step(want, started)
                if (s == NONE) break
                done += s
                started = s == START
            }
        }
        return done
    }

    @Test fun quickTogglesEndOnAStartWithNoStopAfterIt() {
        val done = replay(listOf(false, true, false, true))
        assertEquals(listOf(START, STOP, START), done)
        assertEquals(START, done.last())
    }

    @Test fun repeatedOnsStartOnce() = assertEquals(listOf(START), replay(listOf(true, true, true)))

    @Test fun settingRowIndex() {
        assertEquals(1, engineIndex(true))
        assertEquals(0, engineIndex(false))
        assertTrue(engineOnAt(1))
        assertFalse(engineOnAt(0))
    }
}
