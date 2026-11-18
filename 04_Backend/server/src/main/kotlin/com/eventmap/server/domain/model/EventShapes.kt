package com.eventmap.server.domain.model

import kotlinx.serialization.Serializable

/** Weekly rule: ISO weekdays (1 = Monday) at the start/end time of day, until an Astana date (inclusive). */
@Serializable data class EventRecurrence(val weekdays: List<Int>, val until: String)
/** Territory of a large event: polygon of [lng, lat] pairs and named entrances. */
@Serializable data class EventArea(val polygon: List<List<Double>>, val entrances: List<EventEntrance> = emptyList())
@Serializable data class EventEntrance(val lng: Double, val lat: Double, val name: String = "")
