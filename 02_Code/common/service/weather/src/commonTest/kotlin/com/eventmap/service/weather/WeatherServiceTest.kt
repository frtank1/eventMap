package com.eventmap.service.weather

import com.eventmap.sdk.contracts.*
import kotlinx.coroutines.test.runTest
import kotlin.test.*

class WeatherServiceTest {
    @Test fun openMeteoCodesAndFailures() = runTest {
        var reply = HttpReply(200, """{"current":{"temperature_2m":-7.6,"weather_code":73}}""")
        val http = object : HttpPort {
            override suspend fun get(url: String) = reply
            override suspend fun postJson(url: String, json: String) = HttpReply(405, "")
        }
        val s = OpenMeteoWeatherService(http, Clock { 42L })
        assertEquals(WeatherNow("snow", -8, 42L), s.now())
        reply = HttpReply(500, ""); assertNull(s.now())
        reply = HttpReply(200, "not json"); assertNull(s.now())
        assertEquals("clear", weatherKind(0)); assertEquals("cloudy", weatherKind(45)); assertEquals("rain", weatherKind(95))
        assertEquals("−8°", formatTemp(-8)); assertEquals("+3°", formatTemp(3)); assertEquals("", formatTemp(null))
    }
}
