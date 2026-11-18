package com.eventmap.map.city

import com.eventmap.sdk.contracts.*
import kotlin.test.*

class CityMappingTest {
    private val card = EventCard(id = "linda-30-nov", title = "Концерт", category = "theatre", point = GeoPoint(51.12, 71.43),
        startAt = "2026-12-05T19:00:00+05:00", origin = EventOrigin.CURATED)

    @Test fun cardsBecomeEngineMarkersUntilTheyEnd() {
        val start = AstanaTime.parseIso(card.startAt)!!
        val soon = card.toCityEvent(start - 1)!!
        assertEquals("soon", soon.status); assertEquals("music", soon.category); assertEquals("public", soon.visibility)
        assertEquals("live", card.toCityEvent(start + 1)!!.status)
        assertNull(card.toCityEvent(start + 3 * 3_600_000L), "no end time counts as three hours")
        assertNull(card.copy(expiresAtMs = start).toCityEvent(start))
        assertEquals("community", engineCategory("kids")); assertEquals("discovery", engineCategory("art")); assertEquals("sport", engineCategory("sport"))
    }

    @Test fun placeLinksAndDataDate() {
        assertEquals("https://2gis.kz/astana?m=71.43%2C51.12%2F17", twoGisUrl(GeoPoint(51.12, 71.43)))
        assertEquals("16.11.2026", osmDateLabel("""{"schemaVersion":1,"timestamp":"2026-11-16T06:10:36.000Z","places":[]}"""))
        assertEquals("", osmDateLabel("{}"))
    }
}
