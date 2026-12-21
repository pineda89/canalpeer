package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test
import java.util.Locale

class SettingsTest {
    @Test fun nextIndexClampsWithoutWrapping() {
        assertEquals(0, nextIndex(0, 3, -1))
        assertEquals(1, nextIndex(0, 3, 1))
        assertEquals(2, nextIndex(2, 3, 1))
    }

    @Test fun vpnModeIndexFallsBackToAutomatic() {
        assertEquals(1, vpnModeIndex("on"))
        assertEquals(0, vpnModeIndex("weird"))
        assertEquals("off", vpnModes[2])
    }

    @Test fun chooseSetsOnlyAChangedValue() {
        var value = 1
        val sets = mutableListOf<Int>()
        val row = SettingRow(0, listOf(0, 0, 0), { 0 }, { value }, { value = it; sets += it })
        assertEquals(false, row.choose(1))
        assertEquals(true, row.choose(2))
        assertEquals(listOf(2), sets)
    }

    @Test fun uploadLevelIndexFallsBackToUnlimited() {
        assertEquals(2, uploadLevelIndex("1"))
        assertEquals(5, uploadLevelIndex("weird"))
        assertEquals(5, uploadLevelIndex(""))
        assertEquals("off", uploadLevels[0])
        assertEquals("unlimited", uploadLevels[5])
    }

    @Test fun uploadLabelWritesTheNumberPerLocale() {
        fun label(level: String, locale: Locale) = uploadLabel(level, "None", "Unlimited", "%1\$s Mbps", locale)
        assertEquals("None", label("off", Locale.ENGLISH))
        assertEquals("Unlimited", label("unlimited", Locale.ENGLISH))
        assertEquals("0.5 Mbps", label("0.5", Locale.ENGLISH))
        assertEquals("0,5 Mbps", label("0.5", Locale.forLanguageTag("es")))
        assertEquals("0,5 Mbps", label("0.5", Locale.GERMAN))
        assertEquals("3 Mbps", label("3", Locale.forLanguageTag("pt")))
    }
}
