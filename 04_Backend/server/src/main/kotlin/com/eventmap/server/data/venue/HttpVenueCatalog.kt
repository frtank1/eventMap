package com.eventmap.server.data.venue

import com.eventmap.server.domain.model.EventVenue
import com.eventmap.server.domain.model.VenueBuilding
import com.eventmap.server.domain.model.validBuildingId
import com.eventmap.server.domain.repository.VenueCatalog
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.Json
import java.net.URI
import java.net.URLEncoder
import java.net.http.HttpClient
import java.net.http.HttpRequest
import java.net.http.HttpResponse
import java.time.Duration
import java.util.concurrent.ConcurrentHashMap

/**
 * Core's view of buildings when the map-data service runs separately (MAPDATA_URL):
 * GET {mapDataUrl}/venues/{id}, cached for a minute. If the service is down, event creation
 * gets a clear "try later" instead of a wrong "building not found".
 */
class HttpVenueCatalog(
    private val baseUrl: String,
    private val ttlMs: Long = 60_000,
    private val clock: () -> Long = System::currentTimeMillis,
    private val fetch: (String) -> Pair<Int, String> = defaultFetch(),
) : VenueCatalog {
    private val json = Json { ignoreUnknownKeys = true }
    private val cache = ConcurrentHashMap<String, Pair<Long, VenueBuilding?>>()

    override suspend fun building(id: String): VenueBuilding? {
        if (!validBuildingId(id)) return null
        cache[id]?.let { (at, b) -> if (clock() - at < ttlMs) return b }
        val url = baseUrl.trimEnd('/') + "/venues/" + URLEncoder.encode(id, Charsets.UTF_8)
        val (status, body) = withContext(Dispatchers.IO) { fetch(url) }
        val building = when (status) {
            200 -> json.decodeFromString(VenueBuilding.serializer(), body).takeIf { it.buildingId == id }
            404 -> null
            else -> throw MapDataUnavailable(status)
        }
        cache[id] = clock() to building
        return building
    }

    override suspend fun validate(venue: EventVenue?): String? = try {
        super.validate(venue)
    } catch (e: MapDataUnavailable) {
        "Каталог зданий временно недоступен. Попробуйте позже"
    }

    class MapDataUnavailable(status: Int) : RuntimeException("map data service answered $status")

    companion object {
        fun defaultFetch(): (String) -> Pair<Int, String> {
            val client = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(5)).build()
            return { url ->
                try {
                    val r = client.send(HttpRequest.newBuilder(URI(url)).timeout(Duration.ofSeconds(5)).GET().build(), HttpResponse.BodyHandlers.ofString())
                    r.statusCode() to r.body()
                } catch (e: Exception) { 0 to "" }
            }
        }
    }
}
