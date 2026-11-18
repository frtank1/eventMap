package com.eventmap.server.domain.model

/** A visitor's note that the map is wrong here. Public map data plus an optional contact for the moderator. */
data class MapReport(
    val id: String = "",
    val kind: String,
    val lat: Double,
    val lng: Double,
    val buildingId: String? = null,
    val placeTitle: String = "",
    val shownAddress: String = "",
    val comment: String = "",
    val contact: String? = null,
    val dataRelease: String = "",
    val status: String = "open",
    val resolution: String? = null,
    val resolvedAtMs: Long? = null,
    val createdAtMs: Long = 0,
)

object MapReportVocabulary {
    val KINDS = setOf("wrong_address", "missing_building", "demolished", "new_building", "wrong_entrance", "other")
    val STATUSES = setOf("open", "fixed", "rejected")
}
