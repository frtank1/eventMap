package com.eventmap.server.data.repository

import com.eventmap.server.data.db.MapReportsTable
import com.eventmap.server.domain.model.MapReport
import com.eventmap.server.domain.repository.MapReportRepository
import kotlinx.coroutines.Dispatchers
import org.jetbrains.exposed.sql.ResultRow
import org.jetbrains.exposed.sql.SortOrder
import org.jetbrains.exposed.sql.and
import org.jetbrains.exposed.sql.insert
import org.jetbrains.exposed.sql.selectAll
import org.jetbrains.exposed.sql.transactions.experimental.newSuspendedTransaction
import org.jetbrains.exposed.sql.update
import java.util.UUID

class MapReportRepositoryImpl(private val database: org.jetbrains.exposed.sql.Database? = null) : MapReportRepository {
    override suspend fun create(report: MapReport): MapReport = tx {
        val id = UUID.randomUUID().toString()
        val now = System.currentTimeMillis()
        MapReportsTable.insert {
            it[MapReportsTable.id] = id
            it[kind] = report.kind
            it[lat] = report.lat
            it[lng] = report.lng
            it[buildingId] = report.buildingId
            it[placeTitle] = report.placeTitle
            it[shownAddress] = report.shownAddress
            it[comment] = report.comment
            it[contact] = report.contact
            it[dataRelease] = report.dataRelease
            it[status] = "open"
            it[createdAtMs] = now
        }
        report.copy(id = id, status = "open", createdAtMs = now)
    }

    override suspend fun byStatus(status: String, limit: Int): List<MapReport> = tx {
        MapReportsTable.selectAll().where { MapReportsTable.status eq status }
            .orderBy(MapReportsTable.createdAtMs, if (status == "open") SortOrder.ASC else SortOrder.DESC)
            .limit(limit).map(::toReport)
    }

    override suspend fun resolve(id: String, fixed: Boolean, note: String?): MapReport? = tx {
        val changed = MapReportsTable.update({ (MapReportsTable.id eq id) and (MapReportsTable.status eq "open") }) {
            it[status] = if (fixed) "fixed" else "rejected"
            it[resolution] = note
            it[resolvedAtMs] = System.currentTimeMillis()
            it[contact] = null // needed only while the report is open
        }
        if (changed == 0) null else MapReportsTable.selectAll().where { MapReportsTable.id eq id }.map(::toReport).singleOrNull()
    }

    private fun toReport(r: ResultRow) = MapReport(
        id = r[MapReportsTable.id], kind = r[MapReportsTable.kind], lat = r[MapReportsTable.lat], lng = r[MapReportsTable.lng],
        buildingId = r[MapReportsTable.buildingId], placeTitle = r[MapReportsTable.placeTitle],
        shownAddress = r[MapReportsTable.shownAddress], comment = r[MapReportsTable.comment],
        contact = r[MapReportsTable.contact], dataRelease = r[MapReportsTable.dataRelease],
        status = r[MapReportsTable.status], resolution = r[MapReportsTable.resolution],
        resolvedAtMs = r[MapReportsTable.resolvedAtMs], createdAtMs = r[MapReportsTable.createdAtMs],
    )

    private suspend fun <T> tx(block: () -> T) = newSuspendedTransaction(Dispatchers.IO, db = database) { block() }
}
