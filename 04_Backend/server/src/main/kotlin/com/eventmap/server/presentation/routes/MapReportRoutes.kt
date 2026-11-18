package com.eventmap.server.presentation.routes

import com.eventmap.server.domain.model.MapReport
import com.eventmap.server.domain.model.MapReportVocabulary
import com.eventmap.server.domain.repository.MapReportRepository
import com.eventmap.server.domain.usecase.ResolveMapReportUseCase
import com.eventmap.server.domain.usecase.SubmitMapReportUseCase
import com.eventmap.server.presentation.dto.ErrorResponse
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpStatusCode
import io.ktor.server.application.call
import io.ktor.server.request.header
import io.ktor.server.request.receive
import io.ktor.server.request.receiveChannel
import io.ktor.server.response.header
import io.ktor.server.response.respond
import io.ktor.server.routing.Route
import io.ktor.server.routing.get
import io.ktor.server.routing.post
import io.ktor.utils.io.core.readBytes
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

private const val REPORT_BODY_LIMIT = 8 * 1024
private val reportJson = Json { ignoreUnknownKeys = true }

/** Body of POST /map/reports. `website` is a bot trap: people never see that field. */
@Serializable data class MapReportRequest(
    val kind: String = "", val lat: Double = Double.NaN, val lng: Double = Double.NaN,
    val buildingId: String? = null, val placeTitle: String = "", val shownAddress: String = "",
    val comment: String = "", val contact: String? = null, val dataRelease: String = "", val website: String = "",
)
@Serializable data class MapReportResponse(val status: String)
@Serializable data class AdminMapReportDto(
    val id: String, val kind: String, val lat: Double, val lng: Double, val buildingId: String? = null,
    val placeTitle: String, val shownAddress: String, val comment: String, val contact: String? = null,
    val dataRelease: String, val status: String, val resolution: String? = null,
    val resolvedAtMs: Long? = null, val createdAtMs: Long,
)
@Serializable data class ResolveMapReportRequest(val decision: String, val note: String? = null) // fixed | rejected

private fun MapReport.toAdminDto() = AdminMapReportDto(id, kind, lat, lng, buildingId, placeTitle, shownAddress,
    comment, contact, dataRelease, status, resolution, resolvedAtMs, createdAtMs)
private fun problem(code: String, message: String) = ErrorResponse(ErrorResponse.Body(code, message))

fun Route.mapReportRoutes(submit: SubmitMapReportUseCase, limiter: SuggestionLimiter = SuggestionLimiter(perClient = 10, total = 500)) {
    post("/map/reports") {
        call.response.header(HttpHeaders.CacheControl, "no-store")
        val declared = call.request.header(HttpHeaders.ContentLength)?.toLongOrNull()
        if (declared != null && declared > REPORT_BODY_LIMIT)
            return@post call.respond(HttpStatusCode.PayloadTooLarge, problem("BODY_TOO_LARGE", "Слишком длинное сообщение"))
        if (!limiter.tryAcquire(call.clientAddress())) {
            call.response.header(HttpHeaders.RetryAfter, "3600")
            return@post call.respond(HttpStatusCode.TooManyRequests, problem("RATE_LIMITED", "Слишком много сообщений подряд. Попробуйте через час"))
        }
        val bytes = try {
            withTimeout(10_000) { call.receiveChannel().readRemaining((REPORT_BODY_LIMIT + 1).toLong()).readBytes() }
        } catch (e: Exception) {
            return@post call.respond(HttpStatusCode.BadRequest, problem("BAD_REQUEST", "Не удалось получить сообщение"))
        }
        if (bytes.size > REPORT_BODY_LIMIT)
            return@post call.respond(HttpStatusCode.PayloadTooLarge, problem("BODY_TOO_LARGE", "Слишком длинное сообщение"))
        val body = runCatching { reportJson.decodeFromString(MapReportRequest.serializer(), bytes.decodeToString()) }.getOrNull()
            ?: return@post call.respond(HttpStatusCode.BadRequest, problem("BAD_REQUEST", "Некорректное сообщение"))
        if (body.website.isNotBlank()) return@post call.respond(HttpStatusCode.Accepted, MapReportResponse("received"))
        val report = MapReport(kind = body.kind, lat = body.lat, lng = body.lng, buildingId = body.buildingId,
            placeTitle = body.placeTitle, shownAddress = body.shownAddress, comment = body.comment,
            contact = body.contact, dataRelease = body.dataRelease)
        when (val r = submit(report)) {
            is SubmitMapReportUseCase.Result.Accepted -> call.respond(HttpStatusCode.Accepted, MapReportResponse("received"))
            is SubmitMapReportUseCase.Result.QueueFull -> {
                call.response.header(HttpHeaders.RetryAfter, "3600")
                call.respond(HttpStatusCode.ServiceUnavailable, problem("QUEUE_FULL", "Очередь сообщений заполнена. Попробуйте позже"))
            }
            is SubmitMapReportUseCase.Result.Error -> call.respond(HttpStatusCode.BadRequest, problem("BAD_REQUEST", r.message))
        }
    }
}

fun Route.adminMapReportRoutes(reports: MapReportRepository, resolve: ResolveMapReportUseCase, adminKey: String) {
    get("/admin/api/map-reports") {
        call.response.header(HttpHeaders.CacheControl, "no-store")
        if (!call.validAdminKey(adminKey)) return@get call.respond(HttpStatusCode.Forbidden, problem("FORBIDDEN", "Неверный админ-ключ"))
        val status = call.request.queryParameters["status"] ?: "open"
        if (status !in MapReportVocabulary.STATUSES)
            return@get call.respond(HttpStatusCode.BadRequest, problem("INVALID_STATUS", "Неизвестный статус сообщения"))
        call.respond(reports.byStatus(status).map { it.toAdminDto() })
    }
    post("/admin/map-reports/{id}/resolve") {
        call.response.header(HttpHeaders.CacheControl, "no-store")
        if (!call.validAdminKey(adminKey)) return@post call.respond(HttpStatusCode.Forbidden, problem("FORBIDDEN", "Неверный админ-ключ"))
        val body = runCatching { call.receive<ResolveMapReportRequest>() }.getOrNull()
        if (body == null || body.decision !in setOf("fixed", "rejected"))
            return@post call.respond(HttpStatusCode.BadRequest, problem("BAD_REQUEST", "decision: fixed | rejected"))
        val saved = resolve(call.parameters["id"].orEmpty(), body.decision == "fixed", body.note)
            ?: return@post call.respond(HttpStatusCode.Conflict, problem("NOT_OPEN", "Сообщение не найдено или уже закрыто"))
        call.respond(saved.toAdminDto())
    }
}
