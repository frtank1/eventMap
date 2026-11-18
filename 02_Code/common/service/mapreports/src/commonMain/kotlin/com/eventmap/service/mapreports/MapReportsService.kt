package com.eventmap.service.mapreports

import com.eventmap.sdk.contracts.*
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

/** What can be wrong with the map at a place. [needsComment]: the note is the point of the report. */
enum class ReportKind(val key: String, val label: String, val hint: String, val needsComment: Boolean) {
    WRONG_ADDRESS("wrong_address", "Неверный адрес", "Правильный адрес", true),
    MISSING_BUILDING("missing_building", "Здания нет на карте", "Что здесь стоит (необязательно)", false),
    DEMOLISHED("demolished", "Здание снесено", "Когда снесли, что сейчас на месте (необязательно)", false),
    NEW_BUILDING("new_building", "Новый дом или ЖК", "Название и адрес (необязательно)", false),
    WRONG_ENTRANCE("wrong_entrance", "Неверный вход", "Где на самом деле вход (необязательно)", false),
    OTHER("other", "Другое", "Что не так", true),
}

data class MapReportDraft(
    val place: PlaceInfo,
    val kind: ReportKind?,
    val comment: String = "",
    val contact: String = "",
    /** Bot trap: a field people never see. */
    val website: String = "",
)

/** «Неточность на карте»: sends a note to the map-data moderators. Fixes go into the map data, never copied from other maps. */
interface MapReportsService {
    suspend fun submit(draft: MapReportDraft): SubmitResult
}

class DefaultMapReportsService(private val http: HttpPort, private val endpoints: ServiceEndpoints) : MapReportsService {
    override suspend fun submit(draft: MapReportDraft): SubmitResult {
        val kind = draft.kind ?: return SubmitResult.Invalid("Выберите, что не так")
        val p = draft.place.point
        if (!PilotArea.contains(p)) return SubmitResult.Invalid("Пока принимаем сообщения только по Астане")
        val comment = draft.comment.cleanText(2000)
        val contact = draft.contact.cleanText(1000)
        if (kind.needsComment && comment.isEmpty())
            return SubmitResult.Invalid(if (kind == ReportKind.WRONG_ADDRESS) "Напишите правильный адрес" else "Опишите, что не так")
        if (comment.length > 1000) return SubmitResult.Invalid("Комментарий — до 1000 символов")
        if (contact.length > 200) return SubmitResult.Invalid("Контакт — до 200 символов")
        val body = buildJsonObject {
            put("kind", kind.key); put("lat", p.lat); put("lng", p.lng)
            draft.place.buildingId?.takeIf { it.isNotBlank() }?.let { put("buildingId", it) }
            put("placeTitle", draft.place.title.cleanText(120)); put("shownAddress", draft.place.address.cleanText(202))
            put("comment", comment)
            if (contact.isNotEmpty()) put("contact", contact)
            put("dataRelease", draft.place.dataRelease.takeIf { Regex("[a-zA-Z0-9._-]{1,64}").matches(it) }.orEmpty())
            put("website", draft.website.cleanText(200))
        }
        return submitForModeration(http, endpoints.mapData("map/reports"), body.toString())
    }
}
