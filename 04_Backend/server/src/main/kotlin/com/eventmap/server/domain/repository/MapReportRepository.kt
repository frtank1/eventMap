package com.eventmap.server.domain.repository

/** «Неточность на карте» (V18). */
interface MapReportRepository {
    suspend fun create(report: com.eventmap.server.domain.model.MapReport): com.eventmap.server.domain.model.MapReport
    /** open — старые сверху, остальные — новые сверху. */
    suspend fun byStatus(status: String, limit: Int = 200): List<com.eventmap.server.domain.model.MapReport>
    /** Закрыть открытое сообщение. null — нет такого или уже закрыто. */
    suspend fun resolve(id: String, fixed: Boolean, note: String?): com.eventmap.server.domain.model.MapReport?
}
