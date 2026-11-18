package com.eventmap.server.data.db

import org.jetbrains.exposed.sql.Table

// «Неточность на карте» · V18
object MapReportsTable : Table("map_reports") {
    val id = varchar("id", 64)
    val kind = varchar("kind", 24)
    val lat = double("lat")
    val lng = double("lng")
    val buildingId = varchar("building_id", 100).nullable()
    val placeTitle = varchar("place_title", 120).default("")
    val shownAddress = varchar("shown_address", 202).default("")
    val comment = varchar("comment", 1000).default("")
    val contact = varchar("contact", 200).nullable() // moderator only
    val dataRelease = varchar("data_release", 64).default("")
    val status = varchar("status", 16).default("open") // open | fixed | rejected
    val resolution = varchar("resolution", 1000).nullable()
    val resolvedAtMs = long("resolved_at_ms").nullable()
    val createdAtMs = long("created_at_ms")
    override val primaryKey = PrimaryKey(id)
}
