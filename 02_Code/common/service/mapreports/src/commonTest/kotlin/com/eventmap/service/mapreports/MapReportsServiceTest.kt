package com.eventmap.service.mapreports

import com.eventmap.sdk.contracts.*
import kotlinx.coroutines.test.runTest
import kotlin.test.*

class MapReportsServiceTest {
    private class FakeHttp(var reply: HttpReply = HttpReply(202, "{\"status\":\"received\"}")) : HttpPort {
        val sent = mutableListOf<Pair<String, String>>()
        override suspend fun get(url: String) = HttpReply(404, "")
        override suspend fun postJson(url: String, json: String): HttpReply { sent += url to json; return reply }
    }
    private val place = PlaceInfo(GeoPoint(51.128, 71.43), "Здание", "ул. Достык, 5", "osm:way:123", "geo-v1-abc")

    @Test fun reportGoesToTheMapDataService() = runTest {
        val http = FakeHttp()
        val s = DefaultMapReportsService(http, ServiceEndpoints("https://api.test", mapDataBase = "https://maps.test"))
        assertEquals(SubmitResult.Accepted, s.submit(MapReportDraft(place, ReportKind.WRONG_ADDRESS, " ул. Достык, 7 ")))
        val (url, body) = http.sent.single()
        assertEquals("https://maps.test/map/reports", url)
        for (part in listOf("\"kind\":\"wrong_address\"", "\"buildingId\":\"osm:way:123\"", "\"shownAddress\":\"ул. Достык, 5\"",
            "\"comment\":\"ул. Достык, 7\"", "\"dataRelease\":\"geo-v1-abc\"")) assertTrue(body.contains(part), part)
        assertFalse(body.contains("contact"))
    }

    @Test fun invalidReportsNeverLeaveThePhone() = runTest {
        val http = FakeHttp()
        val s = DefaultMapReportsService(http, ServiceEndpoints("https://api.test"))
        assertIs<SubmitResult.Invalid>(s.submit(MapReportDraft(place, null)))
        assertIs<SubmitResult.Invalid>(s.submit(MapReportDraft(place, ReportKind.WRONG_ADDRESS, "")))
        assertIs<SubmitResult.Invalid>(s.submit(MapReportDraft(place, ReportKind.OTHER, "")))
        assertIs<SubmitResult.Invalid>(s.submit(MapReportDraft(place.copy(point = GeoPoint(43.2, 76.9)), ReportKind.DEMOLISHED)))
        assertTrue(http.sent.isEmpty())
        assertEquals(SubmitResult.Accepted, s.submit(MapReportDraft(place.copy(dataRelease = "../x"), ReportKind.DEMOLISHED)))
        assertTrue(http.sent.single().second.contains("\"dataRelease\":\"\""))
        http.reply = HttpReply(429, ""); assertEquals(SubmitResult.RateLimited, s.submit(MapReportDraft(place, ReportKind.DEMOLISHED)))
    }
}
