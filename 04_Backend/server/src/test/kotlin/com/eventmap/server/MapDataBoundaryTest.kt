package com.eventmap.server

import java.io.File
import kotlin.test.*

/**
 * The map-data service must be able to run as its own process (05_Docs/SERVICES_ARCHITECTURE_2026-11-18.md),
 * so its code may use only its own files and the shared kernel — never accounts, events or social code.
 */
class MapDataBoundaryTest {
    private val root = File("src/main/kotlin/com/eventmap/server")
    private val service = listOf(
        "mapdata/MapDataService.kt",
        "presentation/routes/WorldRoutes.kt", "presentation/routes/VenueRoutes.kt",
        "presentation/routes/AdminVenueRoutes.kt", "presentation/routes/MapReportRoutes.kt",
        "domain/usecase/MapReportUseCases.kt", "domain/usecase/PilotCity.kt",
        "domain/model/Venues.kt", "domain/model/MapReports.kt",
        "domain/repository/VenueCatalog.kt", "domain/repository/VenueEditor.kt", "domain/repository/MapReportRepository.kt",
        "data/venue/DbVenueCatalog.kt", "data/venue/JsonVenueCatalog.kt",
        "data/repository/MapReportRepositoryImpl.kt", "data/db/MapDataTables.kt",
    )
    /** Shared kernel both services may use. */
    private val kernel = setOf(
        "com.eventmap.server.config.AppConfig", "com.eventmap.server.data.db.DatabaseFactory",
        "com.eventmap.server.presentation.dto.ErrorResponse",
    )
    private val ownPackages = setOf(
        "com.eventmap.server.mapdata", "com.eventmap.server.presentation.routes", "com.eventmap.server.domain.model",
        "com.eventmap.server.domain.repository", "com.eventmap.server.domain.usecase", "com.eventmap.server.data.venue",
        "com.eventmap.server.data.repository", "com.eventmap.server.data.db",
    )
    private val ownNames = setOf(
        "VenueBuilding", "VenueFloor", "VenueRoom", "VenuePlan", "PlanPoint", "EventVenue", "validBuildingId", "VenueEditError",
        "VenueCatalog", "VenueEditor", "MapReport", "MapReportVocabulary", "MapReportRepository", "MapReportRepositoryImpl",
        "MapReportsTable", "SubmitMapReportUseCase", "ResolveMapReportUseCase", "DbVenueCatalog", "JsonVenueCatalog",
        "worldRoutes", "venueRoutes", "adminVenueRoutes", "adminConsoleRoutes", "mapReportRoutes", "adminMapReportRoutes",
    )
    /** Core identifiers that would tie the map-data service to accounts, events or social data. */
    private val coreWords = listOf("EventRepository", "EventsTable", "UsersTable", "JwtService", "SuggestEventUseCase",
        "validationError", "AttendanceTable", "Koin", "inject(")

    @Test fun mapDataCodeUsesOnlyItselfAndTheKernel() {
        for (path in service) {
            val text = File(root, path).readText()
            for (line in text.lines().filter { it.startsWith("import com.eventmap.") }) {
                val target = line.removePrefix("import ").trim()
                val pkg = target.substringBeforeLast('.')
                val name = target.substringAfterLast('.')
                val ok = target in kernel || (pkg in ownPackages && (name == "*" || name in ownNames))
                assertTrue(ok, "$path imports $target — move it to the shared kernel or keep it in core")
            }
            for (word in coreWords) assertFalse(text.contains(word), "$path mentions $word")
        }
    }
}
