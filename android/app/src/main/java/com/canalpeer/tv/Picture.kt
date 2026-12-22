package com.canalpeer.tv

/** How the picture fills the screen: whole with bars, cropped, or deformed. In the button's order. */
enum class Picture(val id: String) {
    FIT("fit"), FILL("fill"), STRETCH("stretch");

    fun next() = entries[(ordinal + 1) % entries.size]
}

fun pictureOf(id: String?) = Picture.entries.find { it.id == id } ?: Picture.FIT

/** The small windows, and a phone held upright (where filling leaves a strip of the centre), show it whole. */
fun shownPicture(chosen: Picture, mini: Boolean, pip: Boolean, portrait: Boolean) =
    if (mini || pip || portrait) Picture.FIT else chosen
