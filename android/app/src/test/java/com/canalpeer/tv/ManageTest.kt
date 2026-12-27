package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class ManageTest {
    @Test fun errorCodesHaveTexts() {
        mapOf(
            "unreachable" to R.string.lists_err_unreachable,
            "too_big" to R.string.lists_err_too_big,
            "not_text" to R.string.lists_err_not_text,
            "not_a_list" to R.string.lists_err_not_a_list,
            "loopback" to R.string.lists_err_loopback,
            "http_404" to R.string.lists_err_404,
            "bad_url" to R.string.lists_err_bad_url,
        ).forEach { (code, res) -> assertEquals(code, ErrText(res), errText(code)) }
    }

    @Test fun httpCodeCarriesStatus() = assertEquals(ErrText(R.string.lists_err_http, "503"), errText("http_503"))

    @Test fun limitAndDuplicateTexts() {
        assertEquals(ErrText(R.string.lists_too_many), errText("too_many"))
        assertEquals(ErrText(R.string.lists_exists), errText("exists"))
    }

    @Test fun unknownCodeIsGeneric() = assertEquals(ErrText(R.string.lists_err_other), errText("x"))
}
