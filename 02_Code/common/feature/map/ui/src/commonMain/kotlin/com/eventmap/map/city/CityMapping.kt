package com.eventmap.map.city

import com.eventmap.sdk.contracts.AstanaTime
import com.eventmap.sdk.contracts.EventCard
import com.eventmap.sdk.contracts.GeoPoint
import com.eventmap.sdk.contracts.PlaceInfo
import kotlin.math.roundToLong
import kotlin.time.ExperimentalTime

/** Same mapping as the web shell (lib.js CATEGORIES.engine): theatre looks like music, exhibitions like finds. */
internal fun engineCategory(category: String): String = when (category) {
    "theatre" -> "music"
    "art" -> "discovery"
    "newyear", "kids", "education" -> "community"
    else -> category
}

/** Marker for the 3D city. Ended events never reach the engine. */
internal fun EventCard.toCityEvent(nowMs: Long): CityEvent? {
    val start = AstanaTime.parseIso(startAt) ?: return null
    val end = AstanaTime.parseIso(endAt) ?: (start + 3 * 3_600_000L)
    if (end <= nowMs || (expiresAtMs ?: Long.MAX_VALUE) <= nowMs) return null
    return CityEvent(id = id, lat = point.lat, lng = point.lng, title = title.take(120), category = engineCategory(category),
        status = if (status == "live" || nowMs >= start) "live" else "soon", goingCount = goingCount, endAt = endAt,
        expiresAtMs = expiresAtMs, kind = kind, sourceType = sourceType, capacity = capacity,
        confirmationCount = confirmationCount, startAt = startAt, visibility = "public", coverRef = cover)
}

/** A place tap from the engine in contract terms, for the services. */
internal fun CityMessage.toPlaceInfo(dataRelease: String): PlaceInfo =
    PlaceInfo(GeoPoint(lat ?: Double.NaN, lng ?: Double.NaN), title, address, buildingId, dataRelease)

internal fun twoGisUrl(p: GeoPoint): String {
    fun f(v: Double) = ((v * 1e6).roundToLong() / 1e6).toString()
    return "https://2gis.kz/astana?m=${f(p.lng)}%2C${f(p.lat)}%2F17"
}

/** "2026-11-16T05:43:36Z" → "16.11.2026"; "" when unknown. */
internal fun osmDateLabel(placesJson: String): String =
    Regex("\"timestamp\"\\s*:\\s*\"(\\d{4})-(\\d{2})-(\\d{2})").find(placesJson.take(4096))?.groupValues
        ?.let { "${it[3]}.${it[2]}.${it[1]}" }.orEmpty()

@OptIn(ExperimentalTime::class)
internal fun nowEpochMs(): Long = kotlin.time.Clock.System.now().toEpochMilliseconds()
