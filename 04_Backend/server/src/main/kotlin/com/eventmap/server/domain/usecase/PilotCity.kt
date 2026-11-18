package com.eventmap.server.domain.usecase

/** Pilot city. A suggestion or report outside it is almost always a mistake or spam. */
object PilotCity {
    const val SOUTH = 50.9
    const val NORTH = 51.4
    const val WEST = 71.1
    const val EAST = 71.9
    fun contains(lat: Double, lng: Double) = lat in SOUTH..NORTH && lng in WEST..EAST
}
