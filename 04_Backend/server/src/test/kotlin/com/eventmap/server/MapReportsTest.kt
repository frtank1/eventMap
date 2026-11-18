package com.eventmap.server

import com.eventmap.server.data.db.MapReportsTable
import com.eventmap.server.data.repository.MapReportRepositoryImpl
import com.eventmap.server.domain.model.MapReport
import com.eventmap.server.domain.usecase.ResolveMapReportUseCase
import com.eventmap.server.domain.usecase.SubmitMapReportUseCase
import com.eventmap.server.presentation.routes.*
import io.ktor.client.request.*
import io.ktor.client.statement.bodyAsText
import io.ktor.http.*
import io.ktor.serialization.kotlinx.json.json
import io.ktor.server.application.install
import io.ktor.server.plugins.contentnegotiation.ContentNegotiation
import io.ktor.server.routing.routing
import io.ktor.server.testing.testApplication
import kotlinx.coroutines.test.runTest
import org.jetbrains.exposed.sql.Database
import org.jetbrains.exposed.sql.SchemaUtils
import org.jetbrains.exposed.sql.transactions.transaction
import java.util.UUID
import kotlin.test.*

/** «Неточность на карте» (V18): no account, moderator queue, contact visible to the moderator only. */
class MapReportsTest {
    private fun repo(): MapReportRepositoryImpl {
        val db = Database.connect("jdbc:h2:mem:reports-${UUID.randomUUID()};MODE=PostgreSQL;DB_CLOSE_DELAY=-1", driver = "org.h2.Driver")
        transaction(db) { SchemaUtils.create(MapReportsTable) }
        return MapReportRepositoryImpl(db)
    }
    private val point = MapReport(kind = "wrong_address", lat = 51.128, lng = 71.43, comment = "ул. Достык, 7", buildingId = "osm:way:123")

    @Test fun rulesForKindsPlacesAndDuplicates() = runTest {
        val r = repo(); val submit = SubmitMapReportUseCase(r)
        assertIs<SubmitMapReportUseCase.Result.Accepted>(submit(point))
        assertIs<SubmitMapReportUseCase.Result.Accepted>(submit(point.copy(lat = 51.12801)), "same building: one item")
        assertEquals(1, r.byStatus("open").size)
        assertIs<SubmitMapReportUseCase.Result.Error>(submit(point.copy(kind = "nonsense")))
        assertIs<SubmitMapReportUseCase.Result.Error>(submit(point.copy(comment = "")), "the right address is required")
        assertIs<SubmitMapReportUseCase.Result.Error>(submit(point.copy(lat = 43.2, lng = 76.9)), "Almaty")
        assertIs<SubmitMapReportUseCase.Result.Accepted>(submit(point.copy(kind = "demolished", comment = "", buildingId = "../x")))
        val demolished = r.byStatus("open").single { it.kind == "demolished" }
        assertNull(demolished.buildingId, "invalid building ids are dropped")
        val fixed = ResolveMapReportUseCase(r)(demolished.id, true, "исправлено в OSM")
        assertEquals("fixed", fixed?.status); assertNull(ResolveMapReportUseCase(r)(demolished.id, false, null), "closed once")
        val withContact = submit(point.copy(kind = "other", comment = "x", contact = "@me", lat = 51.2))
        assertIs<SubmitMapReportUseCase.Result.Accepted>(withContact)
        val open = r.byStatus("open").single { it.kind == "other" }
        assertEquals("@me", open.contact)
        assertNull(ResolveMapReportUseCase(r)(open.id, false, null)?.contact, "contact erased on decision")
    }

    @Test fun routesTrapBotsLimitAndKeepContactsForTheModerator() = testApplication {
        val r = repo()
        application {
            install(ContentNegotiation) { json() }
            routing {
                mapReportRoutes(SubmitMapReportUseCase(r), SuggestionLimiter(perClient = 3))
                adminMapReportRoutes(r, ResolveMapReportUseCase(r), "test-only")
            }
        }
        suspend fun send(body: String) = client.post("/map/reports") { contentType(ContentType.Application.Json); setBody(body) }
        val ok = send("""{"kind":"wrong_entrance","lat":51.13,"lng":71.42,"comment":"вход со двора","contact":"@me"}""")
        assertEquals(HttpStatusCode.Accepted, ok.status); assertFalse(ok.bodyAsText().contains("@me"))
        assertEquals(HttpStatusCode.Accepted, send("""{"kind":"other","lat":51.13,"lng":71.42,"comment":"x","website":"spam"}""").status)
        assertEquals(1, r.byStatus("open").size, "bot trap keeps nothing")
        assertEquals(HttpStatusCode.BadRequest, send("{bad").status)
        assertEquals(HttpStatusCode.TooManyRequests, send("""{"kind":"other","lat":51.13,"lng":71.42,"comment":"y"}""").status)
        assertEquals(HttpStatusCode.Forbidden, client.get("/admin/api/map-reports").status)
        val queue = client.get("/admin/api/map-reports") { header("X-Admin-Key", "test-only") }
        assertTrue(queue.bodyAsText().contains("@me"))
        val id = r.byStatus("open").single().id
        suspend fun resolve(decision: String) = client.post("/admin/map-reports/$id/resolve") {
            header("X-Admin-Key", "test-only"); contentType(ContentType.Application.Json); setBody("""{"decision":"$decision"}""") }
        assertEquals(HttpStatusCode.OK, resolve("fixed").status)
        assertEquals(HttpStatusCode.Conflict, resolve("rejected").status)
    }
}
