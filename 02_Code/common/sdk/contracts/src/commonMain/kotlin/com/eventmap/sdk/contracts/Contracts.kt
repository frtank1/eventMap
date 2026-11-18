package com.eventmap.sdk.contracts

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.serialization.Serializable

/** WGS 84 point. */
@Serializable
data class GeoPoint(val lat: Double, val lng: Double) {
    val isFinite: Boolean get() = lat.isFinite() && lng.isFinite()
}

/** Pilot area of the public map. Services refuse points outside it instead of guessing. */
object PilotArea {
    const val SOUTH = 50.9
    const val NORTH = 51.4
    const val WEST = 71.1
    const val EAST = 71.9
    fun contains(p: GeoPoint) = p.isFinite && p.lat in SOUTH..NORTH && p.lng in WEST..EAST
}

/**
 * A place the person tapped on a map. The address is the map data's own and may be empty:
 * services never invent one. [buildingId] is a stable building identity (landmark:… / osm:way:…).
 */
@Serializable
data class PlaceInfo(
    val point: GeoPoint,
    val title: String = "",
    val address: String = "",
    val buildingId: String? = null,
    /** Release of the map data the place came from, for reports and support. */
    val dataRelease: String = "",
) {
    /** Generic engine labels are not names. */
    val namedTitle: String get() = title.takeUnless { it.isBlank() || it == "Точка на карте" || it == "Здание" }.orEmpty()
}

enum class EventOrigin { LIVE, CURATED }

/** One event as every service and screen sees it. */
@Serializable
data class EventCard(
    val id: String,
    val title: String,
    val category: String,
    val point: GeoPoint,
    /** ISO-8601 with an offset. */
    val startAt: String,
    val endAt: String = "",
    val place: String = "",
    val address: String = "",
    val price: String = "",
    val description: String = "",
    /** Where the event was announced; curated picks always have one. */
    val sourceUrl: String = "",
    val sourceName: String = "",
    val origin: EventOrigin = EventOrigin.LIVE,
    val status: String = "soon",
    val cover: String? = null,
    val goingCount: Int = 0,
    val kind: String = "planned",
    val sourceType: String = "initiator",
    val capacity: Int? = null,
    val confirmationCount: Int = 0,
    val expiresAtMs: Long? = null,
)

/** Current weather reduced to what a map needs. kind: clear | cloudy | rain | snow. */
@Serializable
data class WeatherNow(val kind: String, val tempC: Int?, val atMs: Long)

/** Result of sending something for moderation. The answer never echoes personal data back. */
sealed interface SubmitResult {
    data object Accepted : SubmitResult
    /** The input is wrong; [message] is shown to the person as is. */
    data class Invalid(val message: String) : SubmitResult
    data object RateLimited : SubmitResult
    data class Failed(val message: String) : SubmitResult
}

/** Minimal HTTP the services need. The app supplies an implementation (Ktor); tests supply a fake. */
interface HttpPort {
    suspend fun get(url: String): HttpReply
    suspend fun postJson(url: String, json: String): HttpReply
}

/** status 0 = no connection. */
data class HttpReply(val status: Int, val body: String) {
    val ok: Boolean get() = status in 200..299
}

/** Where the services live. [mapDataBase] may point to a separate map-data service. */
data class ServiceEndpoints(val apiBase: String, val mapDataBase: String = apiBase) {
    fun api(path: String) = join(apiBase, path)
    fun mapData(path: String) = join(mapDataBase, path)
    private fun join(base: String, path: String) = base.trimEnd('/') + "/" + path.trimStart('/')
}

fun interface Clock { fun nowMs(): Long }

/** Loose coupling between services and screens that do not call each other. */
sealed interface AppSignal {
    data class PlaceSelected(val place: PlaceInfo) : AppSignal
    data class EventSelected(val eventId: String) : AppSignal
    data class DataReleaseChanged(val release: String) : AppSignal
}

class SignalBus {
    private val flow = MutableSharedFlow<AppSignal>(extraBufferCapacity = 16)
    val signals: SharedFlow<AppSignal> = flow.asSharedFlow()
    fun emit(signal: AppSignal) { flow.tryEmit(signal) }
}

/** Server error body {"error":{"code","message"}} → the message, or "". */
fun serverMessage(body: String): String =
    Regex("\"message\"\\s*:\\s*\"((?:[^\"\\\\]|\\\\.)*)\"").find(body)?.groupValues?.get(1)
        ?.replace("\\\"", "\"")?.replace("\\n", " ").orEmpty().take(300)

/** Removes control characters a person cannot see. */
fun String.cleanText(max: Int): String =
    filter { it.code >= 32 && it.code != 127 || it == '\n' }.trim().take(max)

/** Sends something to a moderation queue and turns the HTTP answer into something to show. */
suspend fun submitForModeration(http: HttpPort, url: String, json: String): SubmitResult = try {
    val reply = http.postJson(url, json)
    when (reply.status) {
        200, 201, 202 -> SubmitResult.Accepted
        429 -> SubmitResult.RateLimited
        400 -> SubmitResult.Invalid(serverMessage(reply.body).ifBlank { "Проверьте поля формы" })
        0 -> SubmitResult.Failed("Нет связи с сервером. Попробуйте ещё раз.")
        else -> SubmitResult.Failed(serverMessage(reply.body).ifBlank { "Не удалось отправить. Попробуйте позже." })
    }
} catch (e: CancellationException) { throw e } catch (_: Exception) {
    SubmitResult.Failed("Нет связи с сервером. Попробуйте ещё раз.")
}
