package com.eventmap.server.mapdata

import com.eventmap.server.config.AppConfig
import com.eventmap.server.data.db.DatabaseFactory
import com.eventmap.server.data.repository.MapReportRepositoryImpl
import com.eventmap.server.data.venue.DbVenueCatalog
import com.eventmap.server.domain.repository.MapReportRepository
import com.eventmap.server.domain.repository.VenueEditor
import com.eventmap.server.domain.usecase.ResolveMapReportUseCase
import com.eventmap.server.domain.usecase.SubmitMapReportUseCase
import com.eventmap.server.presentation.dto.ErrorResponse
import com.eventmap.server.presentation.routes.adminConsoleRoutes
import com.eventmap.server.presentation.routes.adminMapReportRoutes
import com.eventmap.server.presentation.routes.adminVenueRoutes
import com.eventmap.server.presentation.routes.mapReportRoutes
import com.eventmap.server.presentation.routes.venueRoutes
import com.eventmap.server.presentation.routes.worldRoutes
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpStatusCode
import io.ktor.serialization.kotlinx.json.json
import io.ktor.server.application.Application
import io.ktor.server.application.call
import io.ktor.server.application.install
import io.ktor.server.engine.embeddedServer
import io.ktor.server.netty.Netty
import io.ktor.server.plugins.callloging.CallLogging
import io.ktor.server.plugins.contentnegotiation.ContentNegotiation
import io.ktor.server.plugins.cors.routing.CORS
import io.ktor.server.plugins.statuspages.StatusPages
import io.ktor.server.response.respond
import io.ktor.server.response.respondText
import io.ktor.server.routing.Route
import io.ktor.server.routing.get
import io.ktor.server.routing.route
import io.ktor.server.routing.routing
import kotlinx.serialization.json.Json

// Map-data service: everything about the map itself, nothing about people or events.
// /world/*              3D city content and geography (public, cacheable)
// /venues/{id}          building plans (floors, rooms)
// /map/reports          «Неточность на карте» without an account
// /admin/api/venues*    plan editor, /admin/api/map-reports*  report queue (X-Admin-Key)
// Tables: venue_plans, venue_revisions, map_reports. It never imports core packages
// (checked by MapDataBoundaryTest), so it can run as its own process.

/** The service's routes, for both modes: inside the main server or standalone. */
fun Route.mapDataRoutes(venues: VenueEditor, reports: MapReportRepository, adminKey: String) {
    venueRoutes(venues)
    mapReportRoutes(SubmitMapReportUseCase(reports))
    adminVenueRoutes(venues, adminKey)
    adminMapReportRoutes(reports, ResolveMapReportUseCase(reports), adminKey)
}

/** Standalone process: `MapDataServiceKt` (see Dockerfile.mapdata). Shares the database with core for now. */
fun main() {
    val config = AppConfig()
    embeddedServer(Netty, port = config.port, host = config.host) { mapDataModule(config) }.start(wait = true)
}

fun Application.mapDataModule(config: AppConfig = AppConfig(), migrate: Boolean = true) {
    if (migrate) DatabaseFactory.init(config)
    install(ContentNegotiation) { json(Json { ignoreUnknownKeys = true }) }
    install(CallLogging)
    install(StatusPages) {
        exception<Throwable> { call, _ ->
            call.respond(HttpStatusCode.InternalServerError, ErrorResponse(ErrorResponse.Body("INTERNAL", "Ошибка сервиса данных карты")))
        }
    }
    val venues = DbVenueCatalog()
    val reports = MapReportRepositoryImpl()
    routing {
        worldRoutes() // its own CORS policy
        route("/") {
            install(CORS) {
                allowHeader(HttpHeaders.ContentType)
                allowHeader("X-Admin-Key")
                if (config.corsHosts.isEmpty()) anyHost() else config.corsHosts.forEach { allowHost(it, schemes = listOf("https")) }
            }
            get("/health") { call.respondText("OK") }
            adminConsoleRoutes()
            mapDataRoutes(venues, reports, config.adminKey)
        }
    }
}
