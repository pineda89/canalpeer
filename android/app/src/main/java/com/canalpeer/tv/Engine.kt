package com.canalpeer.tv

enum class EngineStep { NONE, START, STOP, LOCK, UNLOCK, LOST }

/**
 * What EngineService's one worker does next. [want]: the setting's service is up; [started]:
 * this worker started the engine; [running]/[active]: the core's status (listening / a channel
 * playing); [locked]: the wake and Wi-Fi locks are held. An engine that stopped by itself is
 * LOST: the service ends and the setting goes Off, so the setting never claims a dead engine.
 */
fun engineStep(want: Boolean, started: Boolean, running: Boolean, active: Boolean, locked: Boolean): EngineStep = when {
    !want -> if (started) EngineStep.STOP else EngineStep.NONE
    !started -> EngineStep.START
    !running -> EngineStep.LOST
    active && !locked -> EngineStep.LOCK
    !active && locked -> EngineStep.UNLOCK
    else -> EngineStep.NONE
}

/** The settings row: Off, On. */
fun engineIndex(on: Boolean): Int = if (on) 1 else 0

fun engineOnAt(i: Int): Boolean = i == 1
