package com.eventmap.service.events

import com.eventmap.sdk.contracts.*
import kotlinx.coroutines.test.runTest
import kotlin.test.*

private class FakeHttp(var get: HttpReply = HttpReply(0, ""), var post: HttpReply = HttpReply(202, "{\"status\":\"pending\"}")) : HttpPort {
    val sent = mutableListOf<Pair<String, String>>()
    override suspend fun get(url: String) = get
    override suspend fun postJson(url: String, json: String): HttpReply { sent += url to json; return post }
}

class EventsServiceTest {
    private val now = AstanaTime.local("2026-11-20", "10:00")!!
    private val curated = """[{"id":"a1","title":"Концерт","category":"music","lat":51.128,"lng":71.43,"startAt":"2026-12-05T19:00:00+05:00","url":"https://sxodim.com/a","source":"sxodim.com"},
        {"id":"old","title":"Прошло","category":"music","lat":51.128,"lng":71.43,"startAt":"2026-11-01T19:00:00+05:00"},
        {"id":"almaty","title":"Не Астана","category":"music","lat":43.2,"lng":76.9,"startAt":"2026-12-05T19:00:00+05:00"},
        {"id":"bad id","title":"x","category":"music","lat":51.1,"lng":71.4,"startAt":"2026-12-05T19:00:00+05:00"}]"""
    private val live = """[{"id":"e1","title":"Живое","category":"sport","status":"soon","startAt":"2026-12-01T10:00:00Z","location":{"lat":51.1,"lng":71.4,"name":"Парк"},
        "price":{"type":"paid","amount":2000},"visibility":"public","futureField":1},
        {"id":"e2","title":"Приватное","startAt":"2026-12-01T10:00:00Z","location":{"lat":51.1,"lng":71.4},"visibility":"invite"},
        {"id":"e3","title":"Закончилось","startAt":"2026-11-01T10:00:00Z","endAt":"2026-11-01T12:00:00Z","location":{"lat":51.1,"lng":71.4}}]"""
    private fun service(http: FakeHttp, curatedText: String? = curated) =
        DefaultEventsService(http, ServiceEndpoints("https://api.test"), { curatedText }, Clock { now })

    @Test fun liveFirstThenCuratedThenHonestEmpty() = runTest {
        val http = FakeHttp(get = HttpReply(200, live))
        val feed = service(http).load()
        assertEquals(FeedSource.LIVE, feed.source); assertEquals(listOf("e1"), feed.events.map { it.id })
        assertEquals("2000 ₸", feed.events[0].price); assertEquals(EventOrigin.LIVE, feed.events[0].origin)
        http.get = HttpReply(200, "[]")
        val fallback = service(http).load()
        assertEquals(FeedSource.CURATED, fallback.source); assertEquals(listOf("a1"), fallback.events.map { it.id })
        assertEquals("https://sxodim.com/a", fallback.events[0].sourceUrl); assertEquals(EventOrigin.CURATED, fallback.events[0].origin)
        http.get = HttpReply(0, "")
        assertEquals(FeedSource.CURATED, service(http).load().source)
        val none = service(http, curatedText = null).load()
        assertEquals(FeedSource.NONE, none.source); assertEquals("Нет связи с событиями", none.note)
    }

    @Test fun nearbyIsWithinMeters() = runTest {
        val s = service(FakeHttp())
        val events = s.load().events
        assertEquals(1, s.near(events, GeoPoint(51.1281, 71.4301)).size)
        assertEquals(0, s.near(events, GeoPoint(51.14, 71.43)).size)
    }

    @Test fun suggestionFollowsServerRules() = runTest {
        val http = FakeHttp()
        val s = service(http)
        val place = PlaceInfo(GeoPoint(51.1324, 71.4036), title = "ТРЦ Хан Шатыр", buildingId = "landmark:khan")
        val draft = SuggestionDraft(place, " Ярмарка ", "market", "2026-11-22", "12:00", "18:00", where = "Атриум, 1 этаж", price = "500", contact = "@me")
        assertEquals(SubmitResult.Accepted, s.suggest(draft))
        val (url, body) = http.sent.single()
        assertEquals("https://api.test/events/suggestions", url)
        for (part in listOf("\"title\":\"Ярмарка\"", "\"startAt\":\"2026-11-22T07:00:00Z\"", "\"endAt\":\"2026-11-22T13:00:00Z\"",
            "\"name\":\"ТРЦ Хан Шатыр · Атриум, 1 этаж\"", "\"buildingId\":\"landmark:khan\"", "\"type\":\"paid\"", "\"amount\":500", "\"contact\":\"@me\""))
            assertTrue(body.contains(part), part)
        val late = buildSuggestion(draft.copy(start = "22:00", end = "02:00", price = ""), now) as Built.Ok
        assertTrue(late.json.contains("\"endAt\":\"2026-11-22T21:00:00Z\"")); assertTrue(late.json.contains("\"type\":\"free\""))
        for (bad in listOf(draft.copy(title = ""), draft.copy(category = "casino"), draft.copy(date = "2026-02-31"), draft.copy(date = "2026-11-19"),
            draft.copy(date = "2028-01-01"), draft.copy(url = "javascript:alert(1)"), draft.copy(price = "12.5"),
            draft.copy(place = place.copy(point = GeoPoint(43.2, 76.9)))))
            assertIs<SubmitResult.Invalid>(s.suggest(bad), bad.toString())
        http.post = HttpReply(400, """{"error":{"code":"BAD_REQUEST","message":"Сервер: категория"}}""")
        assertEquals(SubmitResult.Invalid("Сервер: категория"), s.suggest(draft))
        http.post = HttpReply(429, ""); assertEquals(SubmitResult.RateLimited, s.suggest(draft))
        http.post = HttpReply(0, ""); assertIs<SubmitResult.Failed>(s.suggest(draft))
    }
}
