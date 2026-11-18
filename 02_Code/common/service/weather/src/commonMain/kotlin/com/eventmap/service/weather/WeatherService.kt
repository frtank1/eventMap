package com.eventmap.service.weather

import com.eventmap.sdk.contracts.*
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlin.math.abs
import kotlin.math.roundToInt

/** Current weather for a map. Never throws; null when unknown. */
interface WeatherService {
    suspend fun now(): WeatherNow?
    /** Shown wherever the weather is shown (CC BY 4.0). */
    val credit: String
}

class OpenMeteoWeatherService(
    private val http: HttpPort,
    private val clock: Clock,
    private val point: GeoPoint = GeoPoint(51.1694, 71.4491), // Astana
) : WeatherService {
    override val credit = "Open-Meteo.com (CC BY 4.0)"

    override suspend fun now(): WeatherNow? = try {
        val reply = http.get("https://api.open-meteo.com/v1/forecast?latitude=${point.lat}&longitude=${point.lng}&current=temperature_2m,weather_code")
        if (reply.ok) parseOpenMeteo(reply.body.take(20_000), clock.nowMs()) else null
    } catch (e: CancellationException) { throw e } catch (_: Exception) { null }
}

/** WMO weather code → the scene's weather kinds (clear, cloudy, rain, snow). */
fun weatherKind(code: Int): String = when {
    code <= 1 -> "clear"
    code <= 48 -> "cloudy"
    code in 71..77 || code == 85 || code == 86 -> "snow"
    else -> "rain" // drizzle, rain, freezing rain, showers, thunderstorms
}

fun parseOpenMeteo(raw: String, atMs: Long): WeatherNow? = try {
    val current = Json.parseToJsonElement(raw).jsonObject["current"]?.jsonObject
    val code = current?.get("weather_code")?.jsonPrimitive?.intOrNull
    if (current == null || code == null) null
    else WeatherNow(weatherKind(code), current["temperature_2m"]?.jsonPrimitive?.doubleOrNull?.takeIf { abs(it) < 70 }?.roundToInt(), atMs)
} catch (_: Exception) { null }

fun formatTemp(t: Int?): String = when {
    t == null -> ""
    t > 0 -> "+$t°"
    t < 0 -> "−${-t}°"
    else -> "0°"
}
