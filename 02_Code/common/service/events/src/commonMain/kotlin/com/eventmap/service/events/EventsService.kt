package com.eventmap.service.events

import com.eventmap.sdk.contracts.*
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonObject
import kotlin.math.cos
import kotlin.math.hypot

/** Categories of the public map, the same keys as the web shell and the server. */
object EventCategories {
    val labels: List<Pair<String, String>> = listOf(
        "sport" to "Спорт", "music" to "Музыка", "market" to "Маркеты и еда", "discovery" to "Находки",
        "route" to "Забеги и прогулки", "quest" to "Игры и квесты", "community" to "Встречи", "newyear" to "Новый год",
        "kids" to "Детям", "art" to "Выставки", "theatre" to "Театр и кино", "education" to "Лекции и мастер-классы",
    )
    val keys: Set<String> = labels.map { it.first }.toSet()
    fun label(key: String) = labels.firstOrNull { it.first == key }?.second ?: "Встречи"
}

enum class FeedSource { LIVE, CURATED, NONE }

data class EventsFeed(val events: List<EventCard>, val source: FeedSource, val note: String)

/** What a person fills in to suggest an event at a place on the map. Dates and times are Astana wall clock. */
data class SuggestionDraft(
    val place: PlaceInfo,
    val title: String,
    val category: String,
    val date: String,
    val start: String,
    val end: String = "",
    /** Address or landmark in the person's words; wins over the map's own label. */
    val where: String = "",
    val description: String = "",
    val url: String = "",
    /** Whole tenge; empty = free. */
    val price: String = "",
    val contact: String = "",
    /** Bot trap: a field people never see. */
    val website: String = "",
)

interface EventsService {
    /** Live public events; the curated list when the server is unreachable or has none. Never throws. */
    suspend fun load(): EventsFeed
    /** Events within [meters] of a point. */
    fun near(events: List<EventCard>, point: GeoPoint, meters: Double = 150.0): List<EventCard>
    /** Checks the draft like the server does, then sends it to the moderation queue. */
    suspend fun suggest(draft: SuggestionDraft): SubmitResult
}

class DefaultEventsService(
    private val http: HttpPort,
    private val endpoints: ServiceEndpoints,
    /** Bundled curated list (the web version's events.json); null if unavailable. */
    private val curatedSource: suspend () -> String?,
    private val clock: Clock,
) : EventsService {
    private val json = Json { ignoreUnknownKeys = true; isLenient = false }

    override suspend fun load(): EventsFeed {
        val now = clock.nowMs()
        val live = try {
            val reply = http.get(endpoints.api("events"))
            if (reply.ok) parseLive(reply.body, now) else null
        } catch (e: CancellationException) { throw e } catch (_: Exception) { null }
        if (!live.isNullOrEmpty()) return EventsFeed(live, FeedSource.LIVE, "Загружено событий: ${live.size}")
        val curated = try { curatedSource()?.let { parseCurated(it, now) }.orEmpty() }
            catch (e: CancellationException) { throw e } catch (_: Exception) { emptyList() }
        if (curated.isNotEmpty()) return EventsFeed(curated, FeedSource.CURATED, "Подборка событий города · ${curated.size}")
        return EventsFeed(emptyList(), FeedSource.NONE, if (live == null) "Нет связи с событиями" else "Пока нет событий в Астане")
    }

    override fun near(events: List<EventCard>, point: GeoPoint, meters: Double): List<EventCard> {
        val k = 111_320.0 * cos(point.lat * kotlin.math.PI / 180)
        return events.filter { hypot((it.point.lng - point.lng) * k, (it.point.lat - point.lat) * 111_320.0) <= meters }
    }

    override suspend fun suggest(draft: SuggestionDraft): SubmitResult {
        val body = when (val built = buildSuggestion(draft, clock.nowMs())) {
            is Built.Error -> return SubmitResult.Invalid(built.message)
            is Built.Ok -> built.json
        }
        return submitForModeration(http, endpoints.api("events/suggestions"), body)
    }

    internal fun parseLive(text: String, now: Long): List<EventCard>? = runCatching {
        json.decodeFromString(ListSerializer(LiveEventDto.serializer()), text)
    }.getOrNull()?.mapNotNull { e ->
        val point = GeoPoint(e.location.lat, e.location.lng)
        val end = AstanaTime.parseIso(e.endAt) ?: AstanaTime.parseIso(e.startAt)?.plus(3 * 3_600_000L)
        if (e.visibility != "public" || e.status in setOf("ended", "cancelled") || !PilotArea.contains(point) ||
            (end != null && end <= now) || (e.expiresAtMs != null && e.expiresAtMs <= now)) return@mapNotNull null
        EventCard(
            id = e.id, title = e.title.cleanText(120), category = e.category, point = point, startAt = e.startAt, endAt = e.endAt,
            place = e.location.name.cleanText(120),
            price = when { e.price.type == "paid" && e.price.amount > 0 -> "${e.price.amount} ₸"; e.price.type == "free" -> "Бесплатно"; else -> "" },
            description = e.description.cleanText(1200), sourceUrl = e.sourceUrl.orEmpty(), sourceName = e.sourceName.orEmpty(),
            origin = EventOrigin.LIVE, status = e.status, cover = e.cover, goingCount = e.goingCount, kind = e.kind,
            sourceType = e.sourceType, capacity = e.capacity, confirmationCount = e.confirmationCount, expiresAtMs = e.expiresAtMs,
        )
    }

    internal fun parseCurated(text: String, now: Long): List<EventCard> = runCatching {
        json.decodeFromString(ListSerializer(CuratedDto.serializer()), text)
    }.getOrDefault(emptyList()).asSequence().mapNotNull { e ->
        val point = GeoPoint(e.lat, e.lng)
        val start = AstanaTime.parseIso(e.startAt) ?: return@mapNotNull null
        val end = e.endAt?.let(AstanaTime::parseIso)
        if (!Regex("[A-Za-z0-9_-]{1,100}").matches(e.id) || e.title.isBlank() || !PilotArea.contains(point)) return@mapNotNull null
        if (end != null && end <= start) return@mapNotNull null
        if ((end ?: (start + 3 * 3_600_000L)) <= now) return@mapNotNull null
        EventCard(
            id = e.id, title = e.title.cleanText(120), category = e.category.takeIf { it in EventCategories.keys } ?: "community",
            point = point, startAt = e.startAt, endAt = e.endAt.orEmpty(), place = e.place.cleanText(120), address = e.address.cleanText(200),
            price = e.price.cleanText(60), description = e.description.cleanText(1200),
            sourceUrl = e.url.takeIf { it.startsWith("https://") || it.startsWith("http://") }.orEmpty().take(500),
            sourceName = e.source.cleanText(80), origin = EventOrigin.CURATED, status = if (now >= start) "live" else "soon",
        )
    }.distinctBy { it.id }.sortedBy { AstanaTime.parseIso(it.startAt) }.toList()
}

@Serializable internal data class LiveLocation(val lat: Double = Double.NaN, val lng: Double = Double.NaN, val name: String = "")
@Serializable internal data class LivePrice(val type: String = "free", val amount: Int = 0)
@Serializable internal data class LiveEventDto(
    val id: String, val title: String = "", val description: String = "", val category: String = "", val status: String = "soon",
    val startAt: String = "", val endAt: String = "", val location: LiveLocation = LiveLocation(), val price: LivePrice = LivePrice(),
    val goingCount: Int = 0, val cover: String? = null, val kind: String = "planned", val sourceType: String = "initiator",
    val visibility: String = "public", val capacity: Int? = null, val expiresAtMs: Long? = null, val confirmationCount: Int = 0,
    val sourceUrl: String? = null, val sourceName: String? = null,
)
@Serializable internal data class CuratedDto(
    val id: String = "", val title: String = "", val lat: Double = Double.NaN, val lng: Double = Double.NaN, val startAt: String = "",
    val endAt: String? = null, val category: String = "", val place: String = "", val address: String = "",
    val description: String = "", val price: String = "", val url: String = "", val source: String = "",
)

internal sealed interface Built {
    data class Ok(val json: String) : Built
    data class Error(val message: String) : Built
}

/** The same rules as the server (EventValidation + SuggestEventUseCase) and the web form. */
internal fun buildSuggestion(d: SuggestionDraft, now: Long): Built {
    val p = d.place.point
    if (!p.isFinite) return Built.Error("Выберите место на карте")
    if (!PilotArea.contains(p)) return Built.Error("Пока принимаем события только в Астане")
    val title = d.title.cleanText(1000)
    if (title.isEmpty()) return Built.Error("Напишите название")
    if (title.length > 120) return Built.Error("Название — до 120 символов")
    if (d.category !in EventCategories.keys) return Built.Error("Выберите категорию")
    val start = AstanaTime.local(d.date.trim(), d.start.trim()) ?: return Built.Error("Укажите дату и время начала")
    var end: Long? = null
    if (d.end.isNotBlank()) {
        end = AstanaTime.local(d.date.trim(), d.end.trim()) ?: return Built.Error("Проверьте время окончания")
        if (end <= start) end += 86_400_000L // past midnight
    }
    if ((end ?: (start + 3 * 3_600_000L)) <= now) return Built.Error("Это время уже прошло")
    if (start > now + 366L * 86_400_000L) return Built.Error("Событие должно быть в ближайший год")
    val description = d.description.cleanText(5000)
    if (description.length > 2000) return Built.Error("Описание — до 2000 символов")
    val url = d.url.trim()
    if (url.isNotEmpty() && (!(url.startsWith("https://") || url.startsWith("http://")) || url.length > 500 || url.any { it.isWhitespace() }))
        return Built.Error("Ссылка должна начинаться с https:// или http://")
    val contact = d.contact.cleanText(1000)
    if (contact.length > 200) return Built.Error("Контакт — до 200 символов")
    val amount = if (d.price.isBlank()) 0 else d.price.trim().toIntOrNull() ?: return Built.Error("Цена — целое число тенге")
    if (amount !in 0..10_000_000) return Built.Error("Цена — целое число тенге")
    val where = d.where.cleanText(200)
    val named = d.place.namedTitle
    val name = when {
        where.isNotEmpty() -> if (named.isNotEmpty() && !where.contains(named)) "$named · $where" else where
        named.isNotEmpty() -> named
        else -> d.place.address.ifBlank { "Точка на карте" }
    }.take(255)
    val body = buildJsonObject {
        put("title", title); put("description", description); put("category", d.category)
        put("startAt", AstanaTime.toIsoUtc(start)); put("endAt", end?.let(AstanaTime::toIsoUtc) ?: "")
        putJsonObject("location") { put("lat", p.lat); put("lng", p.lng); put("name", name) }
        d.place.buildingId?.takeIf { it.isNotBlank() }?.let { put("buildingId", it) }
        putJsonObject("price") { put("type", if (amount > 0) "paid" else "free"); put("amount", amount); put("currency", "KZT") }
        if (url.isNotEmpty()) put("sourceUrl", url)
        if (contact.isNotEmpty()) put("contact", contact)
        put("website", d.website.cleanText(200))
    }
    return Built.Ok(body.toString())
}
