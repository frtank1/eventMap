package com.eventmap.map.city.services

import com.eventmap.core.network.CoreConfig
import com.eventmap.core.network.ktor.createMediaHttpClient
import com.eventmap.map.city.nowEpochMs
import com.eventmap.sdk.contracts.Clock
import com.eventmap.sdk.contracts.HttpPort
import com.eventmap.sdk.contracts.HttpReply
import com.eventmap.sdk.contracts.ServiceEndpoints
import com.eventmap.sdk.contracts.SignalBus
import com.eventmap.service.events.DefaultEventsService
import com.eventmap.service.events.EventsService
import com.eventmap.service.mapreports.DefaultMapReportsService
import com.eventmap.service.mapreports.MapReportsService
import com.eventmap.service.weather.OpenMeteoWeatherService
import com.eventmap.service.weather.WeatherService
import eventmap.common.feature.map.ui.generated.resources.Res
import io.ktor.client.HttpClient
import io.ktor.client.request.get
import io.ktor.client.request.post
import io.ktor.client.request.setBody
import io.ktor.client.statement.HttpResponse
import io.ktor.client.statement.bodyAsText
import io.ktor.http.ContentType
import io.ktor.http.contentType
import kotlinx.coroutines.CancellationException
import org.jetbrains.compose.resources.ExperimentalResourceApi
import org.koin.dsl.module

/** HttpPort on Ktor: no account token, no redirects. Services never see Ktor. */
internal class KtorHttpPort(private val client: HttpClient) : HttpPort {
    override suspend fun get(url: String): HttpReply = call { client.get(url) }
    override suspend fun postJson(url: String, json: String): HttpReply = call {
        client.post(url) { contentType(ContentType.Application.Json); setBody(json) }
    }
    private suspend fun call(block: suspend () -> HttpResponse): HttpReply = try {
        val r = block(); HttpReply(r.status.value, r.bodyAsText().take(2_000_000))
    } catch (e: CancellationException) { throw e } catch (_: Exception) { HttpReply(0, "") }
}

/**
 * Wiring of the city services. Each service is independent; only this module knows the
 * server address and the bundled data. A separate map-data service can be set here later.
 */
@OptIn(ExperimentalResourceApi::class)
val cityServicesModule = module {
    single<HttpPort> { KtorHttpPort(createMediaHttpClient(allowRedirects = false)) }
    single { ServiceEndpoints(apiBase = get<CoreConfig>().baseUrl) }
    single { Clock { nowEpochMs() } }
    single { SignalBus() }
    single<EventsService> {
        DefaultEventsService(get(), get(), curatedSource = {
            runCatching { Res.readBytes("files/game-city/events.json").decodeToString() }.getOrNull()
        }, get())
    }
    single<MapReportsService> { DefaultMapReportsService(get(), get()) }
    single<WeatherService> { OpenMeteoWeatherService(get(), get()) }
}
