package com.eventmap.sdk.contracts

import kotlin.test.*

class ContractsTest {
    @Test fun pilotAreaAndEndpoints() {
        assertTrue(PilotArea.contains(GeoPoint(51.128, 71.43)))
        assertFalse(PilotArea.contains(GeoPoint(43.24, 76.89)))
        assertFalse(PilotArea.contains(GeoPoint(Double.NaN, 71.4)))
        val e = ServiceEndpoints("https://api.eventmap.kz/")
        assertEquals("https://api.eventmap.kz/events/suggestions", e.api("/events/suggestions"))
        assertEquals("https://api.eventmap.kz/map/reports", e.mapData("map/reports"))
        assertEquals("https://maps.eventmap.kz/map/reports", e.copy(mapDataBase = "https://maps.eventmap.kz").mapData("map/reports"))
    }
    @Test fun serverMessagesAndText() {
        assertEquals("Пока принимаем события только в Астане", serverMessage("""{"error":{"code":"BAD_REQUEST","message":"Пока принимаем события только в Астане"}}"""))
        assertEquals("", serverMessage("<html>"))
        assertEquals("a b", "a\u0000 b\u0007".cleanText(10).replace("  ", " "))
        assertEquals("", PlaceInfo(GeoPoint(51.1, 71.4), title = "Точка на карте").namedTitle)
        assertEquals("ТРЦ Хан Шатыр", PlaceInfo(GeoPoint(51.1, 71.4), title = "ТРЦ Хан Шатыр").namedTitle)
    }
}

class AstanaTimeTest {
    @Test fun wallClockAndIso() {
        val ms = AstanaTime.local("2026-11-22", "19:00")!!
        assertEquals("2026-11-22T14:00:00Z", AstanaTime.toIsoUtc(ms))
        assertEquals(ms, AstanaTime.parseIso("2026-11-22T19:00:00+05:00"))
        assertEquals(ms, AstanaTime.parseIso("2026-11-22T14:00:00.000Z"))
        assertNull(AstanaTime.local("2026-02-31", "10:00"))
        assertNull(AstanaTime.local("2026-11-22", "25:00"))
        assertEquals("22 ноября · 19:00", AstanaTime.label(ms))
        assertEquals("2026-11-23", AstanaTime.today(AstanaTime.parseIso("2026-11-22T19:30:00Z")!!))
        assertTrue(AstanaTime.isNight(ms)); assertFalse(AstanaTime.isNight(AstanaTime.local("2026-11-22", "12:00")!!))
    }
}
