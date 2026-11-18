package com.eventmap.server.domain.usecase

import com.eventmap.server.domain.model.MapReport
import com.eventmap.server.domain.model.MapReportVocabulary
import com.eventmap.server.domain.model.validBuildingId
import com.eventmap.server.domain.repository.MapReportRepository
import kotlin.math.cos
import kotlin.math.hypot

private fun String.clean(max: Int) = replace(Regex("[\\u0000-\\u0008\\u000b\\u000c\\u000e-\\u001f\\u007f]"), "").trim().take(max)

/** «Неточность на карте» without an account: only a point in the pilot city, a kind and a short note. */
class SubmitMapReportUseCase(private val repo: MapReportRepository) {
    sealed interface Result {
        data object Accepted : Result
        data object QueueFull : Result
        data class Error(val message: String) : Result
    }

    suspend operator fun invoke(input: MapReport): Result {
        if (input.kind !in MapReportVocabulary.KINDS) return Result.Error("Выберите, что не так")
        if (!input.lat.isFinite() || !input.lng.isFinite() || !PilotCity.contains(input.lat, input.lng))
            return Result.Error("Пока принимаем сообщения только по Астане")
        if (input.comment.length > 1000 || (input.contact?.length ?: 0) > 200) return Result.Error("Комментарий до 1000 символов, контакт до 200")
        val comment = input.comment.clean(1000)
        if ((input.kind == "other" || input.kind == "wrong_address") && comment.isBlank())
            return Result.Error(if (input.kind == "other") "Опишите, что не так" else "Напишите правильный адрес")
        val report = input.copy(
            buildingId = input.buildingId?.takeIf { validBuildingId(it) },
            placeTitle = input.placeTitle.clean(120), shownAddress = input.shownAddress.clean(202),
            comment = comment, contact = input.contact?.clean(200)?.takeIf { it.isNotEmpty() },
            dataRelease = input.dataRelease.takeIf { Regex("[a-zA-Z0-9._-]{1,64}").matches(it) } ?: "",
        )
        val open = repo.byStatus("open", QUEUE_LIMIT + 1)
        // The same problem at the same spot is one item for the moderator, however many people saw it.
        if (open.any { it.kind == report.kind && (it.buildingId != null && it.buildingId == report.buildingId ||
                distanceMeters(it.lat, it.lng, report.lat, report.lng) <= 15.0) }) return Result.Accepted
        if (open.size >= QUEUE_LIMIT) return Result.QueueFull
        repo.create(report)
        return Result.Accepted
    }

    companion object { const val QUEUE_LIMIT = 1000 }
}

class ResolveMapReportUseCase(private val repo: MapReportRepository) {
    suspend operator fun invoke(id: String, fixed: Boolean, note: String?): MapReport? {
        val text = note?.trim()?.takeIf { it.isNotEmpty() }?.take(1000)
        return repo.resolve(id, fixed, text)
    }
}

internal fun distanceMeters(lat: Double, lng: Double, toLat: Double, toLng: Double): Double =
    hypot((toLng - lng) * 111_320.0 * cos(Math.toRadians(lat)), (toLat - lat) * 111_320.0)
