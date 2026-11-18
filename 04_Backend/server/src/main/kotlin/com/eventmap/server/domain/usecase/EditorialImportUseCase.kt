package com.eventmap.server.domain.usecase

import com.eventmap.server.domain.model.Event
import com.eventmap.server.domain.model.GeoPoint
import com.eventmap.server.domain.model.Money
import com.eventmap.server.domain.repository.EventRepository
import java.time.Instant

/** One row of the curated list — the same format as 02_Code/web/events.json. */
data class CuratedRow(
    val id: String, val title: String, val category: String, val lat: Double, val lng: Double,
    val startAt: String, val endAt: String = "", val place: String = "", val address: String = "",
    val price: String = "", val description: String = "", val url: String = "", val source: String = "",
)

data class ImportReport(val created: Int, val updated: Int, val skipped: List<Pair<String, String>>)

/**
 * Editorial picks: published at once, marked editorial, with a mandatory source link.
 * Re-importing the same file updates rows by their stable id instead of duplicating them.
 */
class EditorialImportUseCase(private val repo: EventRepository, private val clock: () -> Long = System::currentTimeMillis) {
    suspend operator fun invoke(rows: List<CuratedRow>): ImportReport {
        var created = 0; var updated = 0
        val skipped = mutableListOf<Pair<String, String>>()
        val now = clock()
        for (row in rows.take(MAX_ROWS)) {
            if (!Regex("[A-Za-z0-9_-]{1,90}").matches(row.id)) { skipped += row.id.take(40) to "Некорректный id"; continue }
            val draft = row.toDraft()
            val error = draft.validationError(now) ?: if (!PilotCity.contains(row.lat, row.lng)) "Вне Астаны" else null
            if (error != null) { skipped += row.id to error; continue }
            val end = draft.endAt.takeIf { it.isNotBlank() }?.let { Instant.parse(it).toEpochMilli() }
                ?: (Instant.parse(draft.startAt).toEpochMilli() + 3 * 3_600_000L)
            if (end <= now) { skipped += row.id to "Уже прошло"; continue }
            val existing = repo.byExternalId(draft.externalId!!)
            if (existing == null) { repo.create(draft); created++ }
            else { repo.update(existing.id, draft); updated++ }
        }
        if (rows.size > MAX_ROWS) skipped += "…" to "Больше $MAX_ROWS строк — остальные не загружены"
        return ImportReport(created, updated, skipped)
    }

    companion object { const val MAX_ROWS = 500 }
}

/** "от 2 500 ₸" → paid 2500, "Бесплатно" → free, empty or unclear → unknown (see the source). */
internal fun parsePriceText(text: String): Money {
    val t = text.lowercase()
    if (t.contains("бесплат") || t.contains("свободн") || t.contains("free")) return Money("free", 0)
    val digits = Regex("\\d[\\d\\s\\u00a0]*").find(t)?.value?.filter(Char::isDigit)?.toIntOrNull()
    return if (digits != null && digits in 1..10_000_000) Money("paid", digits) else Money("unknown", 0)
}

internal fun CuratedRow.toDraft() = Event(
    id = "", title = title.trim(), description = description.trim(), category = category,
    startAt = startAt, endAt = endAt,
    location = GeoPoint(lat, lng, listOf(place.trim(), address.trim()).filter { it.isNotEmpty() }.joinToString(" · ").ifBlank { "Точка на карте" }.take(255)),
    price = parsePriceText(price), organizerId = null, kind = "planned", visibility = "public",
    sourceType = "editorial", moderationStatus = "published",
    sourceUrl = url.trim().takeIf { it.isNotEmpty() }, sourceName = source.trim().takeIf { it.isNotEmpty() }?.take(120),
    externalId = "editorial:$id",
)
