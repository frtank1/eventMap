package com.eventmap.map.city

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.eventmap.core.network.CoreConfig
import com.eventmap.core.network.ktor.createMediaHttpClient
import com.eventmap.event.EventRepository
import com.eventmap.event.models.EventVenue
import com.eventmap.sdk.contracts.*
import com.eventmap.service.events.EventCategories
import com.eventmap.service.events.EventsFeed
import com.eventmap.service.events.EventsService
import com.eventmap.service.events.FeedSource
import com.eventmap.service.events.SuggestionDraft
import com.eventmap.service.mapreports.MapReportDraft
import com.eventmap.service.mapreports.MapReportsService
import com.eventmap.service.mapreports.ReportKind
import com.eventmap.service.weather.WeatherService
import com.eventmap.service.weather.formatTemp
import eventmap.common.feature.map.ui.generated.resources.Res
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.encodeToString
import org.jetbrains.compose.resources.ExperimentalResourceApi
import org.koin.mp.KoinPlatform.getKoin
import kotlin.math.*

/**
 * The main map: the live 3D city. It only composes independent services
 * (events, map reports, weather) and the city engine; it knows nothing about how they work.
 * The provider (2D) map stays one tap away until it has parity.
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalResourceApi::class)
@Composable
fun GameCityContent(
    onExit: () -> Unit,
    onOpenEvent: (String) -> Unit,
    onCreateHere: (CityCreationPoint) -> Unit,
    modifier: Modifier = Modifier,
) {
    val koin = remember { getKoin() }
    val eventsService = remember { koin.get<EventsService>() }
    val reportsService = remember { koin.get<MapReportsService>() }
    val weatherService = remember { koin.get<WeatherService>() }
    val signals = remember { koin.get<SignalBus>() }
    val repo = remember { koin.get<EventRepository>() } // covers of live events (media) only
    val manifest = remember { koin.get<CoreConfig>().baseUrl.trimEnd('/') + "/world/manifest.json" }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    var active by remember { mutableStateOf(lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) }
    DisposableEffect(lifecycle) {
        val observer = LifecycleEventObserver { _, _ -> active = lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED) }
        lifecycle.addObserver(observer); onDispose { lifecycle.removeObserver(observer) }
    }
    var feed by remember { mutableStateOf(EventsFeed(emptyList(), FeedSource.NONE, "Загружаем события…")) }
    val coverClient = remember { createMediaHttpClient(allowRedirects = false) }
    val coverLoader = remember { CityCovers(coverClient, repo::getMedia) }
    DisposableEffect(coverClient) { onDispose { coverClient.close() } }
    var coverIds by remember { mutableStateOf<List<String>>(emptyList()) }
    var covers by remember { mutableStateOf<List<CityCover>>(emptyList()) }
    var fetchRevision by remember { mutableIntStateOf(0) }
    var focusRevision by remember { mutableIntStateOf(0) }
    var updateRevision by remember { mutableIntStateOf(0) }
    // Whole-city first view: light to render on phones, every event in sight (as on the web).
    var focus by remember { mutableStateOf("city") }
    // Time of day, season and weather of the scene. "auto" lets the engine follow Astana's clock.
    var phase by rememberSaveable { mutableStateOf("auto") }
    var season by rememberSaveable { mutableStateOf("auto") }
    var weather by rememberSaveable { mutableStateOf("auto") }
    var live by remember { mutableStateOf<WeatherNow?>(null) }
    val night = if (phase == "auto") AstanaTime.isNight(nowEpochMs()) else phase == "night"
    // Date of the bundled map data, shown so people know how fresh the map is.
    var osmDate by remember { mutableStateOf("") }
    LaunchedEffect(Unit) {
        osmDate = try { osmDateLabel(Res.readBytes("files/game-city/places.json").decodeToString()) }
            catch (e: CancellationException) { throw e } catch (_: Exception) { "" }
    }
    val dataRelease = if (osmDate.isEmpty()) "" else "osm-" + osmDate.split('.').reversed().joinToString("-")
    val theme = if (season == "winter") "winter" else "default"
    var place by remember { mutableStateOf<CityMessage?>(null) }
    var selectedEntranceId by remember { mutableStateOf<String?>(null) }
    var selectedVenue by remember { mutableStateOf<EventVenue?>(null) }
    var selectedCard by remember { mutableStateOf<EventCard?>(null) }
    var reportPlace by remember { mutableStateOf<PlaceInfo?>(null) }
    var suggestPlace by remember { mutableStateOf<PlaceInfo?>(null) }
    var options by remember { mutableStateOf(false) }
    var ready by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val liveEvents = feed.events.filter { it.origin == EventOrigin.LIVE }
    LaunchedEffect(active, feed, coverIds, fetchRevision) {
        // Clear immediately so replaced/deleted event covers cannot linger.
        covers = covers.filter { c -> c.id in coverIds && liveEvents.any { it.id == c.id && it.cover == c.ref } }
        if (!active) return@LaunchedEffect
        delay(180) // debounce camera movement, then at most two downloads at once
        covers = coverLoader.loadCards(coverIds, liveEvents)
    }
    LaunchedEffect(active, fetchRevision) {
        if (!active) return@LaunchedEffect
        while (true) { feed = eventsService.load(); delay(30_000) }
    }
    LaunchedEffect(active) {
        while (active) { weatherService.now()?.let { live = it }; delay(15 * 60_000L) }
    }
    LaunchedEffect(ready) { if (!ready) { delay(15_000); if (!ready) error = "3D не запустилась. Вернись к обычной карте и попробуй снова." } }
    val now = nowEpochMs()
    val cityEvents = feed.events.mapNotNull { it.toCityEvent(now) }.take(150)
    val payload = cityJson.encodeToString(CitySnapshot(manifestUrl = manifest,
        events = cityEvents,
        night=night,theme=theme,active=active,focusId=focus,focusRevision=focusRevision,updateRevision=updateRevision,
        interactionBlocked=place!=null || options || selectedCard!=null || reportPlace!=null || suggestPlace!=null,covers=covers,
        phase=phase,season=season,weather=if (weather == "auto") live?.kind ?: "clear" else weather))
    Box(modifier.fillMaxSize()) {
        GameCityView(payload, Modifier.fillMaxSize()) { raw ->
            parseCityMessage(raw)?.let { message ->
                when (message.type) {
                    "ready" -> { ready = true; error = null }
                    "covers" -> coverIds = message.ids.filter { id -> liveEvents.take(150).any { it.id == id && it.cover != null } }
                    "place" -> {
                        place = message; selectedEntranceId = null; selectedVenue = message.buildingId?.let { EventVenue(it) }
                        signals.emit(AppSignal.PlaceSelected(message.toPlaceInfo(dataRelease)))
                    }
                    "event" -> {
                        val card = feed.events.firstOrNull { it.id == message.id }
                        if (card?.origin == EventOrigin.LIVE) onOpenEvent(message.id) else if (card != null) selectedCard = card
                        signals.emit(AppSignal.EventSelected(message.id))
                    }
                    "error" -> error = "3D недоступна на этом устройстве. Обычная карта остаётся доступна."
                }
            }
        }
        Column(Modifier.align(Alignment.TopCenter).statusBarsPadding().padding(8.dp)
            .background(Color(0xED172536), RoundedCornerShape(18.dp)).padding(horizontal=8.dp,vertical=4.dp)) {
            Row(verticalAlignment=Alignment.CenterVertically, horizontalArrangement=Arrangement.SpaceBetween, modifier=Modifier.fillMaxWidth()) {
                TextButton(onClick=onExit) { Text("2D-карта", color=Color.White) }
                Column(horizontalAlignment=Alignment.CenterHorizontally) {
                    Text("Астана",color=Color.White,fontSize=16.sp)
                    Text(listOf("Живой город", formatTemp(live?.tempC)).filter { it.isNotEmpty() }.joinToString(" · "),color=Color(0xFFC9B6FF),fontSize=10.sp)
                }
                TextButton(onClick={options=true}) { Text("Вид",color=Color.White) }
            }
            Text(feed.note,color=Color(0xFFCBD6E4),fontSize=9.sp,modifier=Modifier.align(Alignment.CenterHorizontally).padding(bottom=3.dp))
        }
        if (error != null) Surface(Modifier.align(Alignment.Center).padding(20.dp),shape=RoundedCornerShape(20.dp)) {
            Column(Modifier.padding(20.dp)) { Text(error!!); TextButton(onClick=onExit) { Text("К обычной карте") } }
        }
    }
    if(options) ModalBottomSheet(onDismissRequest={options=false}) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(20.dp),verticalArrangement=Arrangement.spacedBy(8.dp)) {
            Text("Вид города",style=MaterialTheme.typography.headlineSmall)
            Text("Места",style=MaterialTheme.typography.titleSmall)
            Row(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.SpaceBetween) {
                listOf("city" to "Вся Астана", "baiterek" to "Байтерек", "arena" to "Арена").forEach { (id,title) ->
                    TextButton(onClick={focus=id;focusRevision++;options=false}) { Text(title) }
                }
            }
            Text("Другие здания: кнопка «Сцена» на карте → «Перейти к зданию».",style=MaterialTheme.typography.bodySmall)
            LookChoices("Время суток", listOf("auto" to "Авто", "sunrise" to "Рассвет", "day" to "День", "sunset" to "Закат", "night" to "Ночь"), phase) { phase = it }
            LookChoices("Сезон", listOf("auto" to "Авто", "spring" to "Весна", "summer" to "Лето", "autumn" to "Осень", "winter" to "Зима"), season) { season = it }
            LookChoices("Погода", listOf("auto" to "Авто", "clear" to "Ясно", "cloudy" to "Облачно", "rain" to "Дождь", "snow" to "Снег"), weather) { weather = it }
            val nowText = live?.let { w -> listOf(formatTemp(w.tempC), when (w.kind) { "cloudy" -> "облачно"; "rain" -> "дождь"; "snow" -> "снег"; else -> "ясно" }).filter { it.isNotEmpty() }.joinToString(", ") }
            Text("«Авто» — по часам, календарю и реальной погоде в Астане." + (nowText?.let { " Сейчас: $it." } ?: "") + " Погода: ${weatherService.credit}.",style=MaterialTheme.typography.bodySmall)
            if (osmDate.isNotEmpty()) Text("Данные карты: © участники OpenStreetMap на $osmDate, этажность — НИПД РК (map.gov.kz).",style=MaterialTheme.typography.bodySmall)
            Text("О данных: для карты аккаунт не нужен. В формах «Предложить событие» и «Неточность на карте» контакт необязателен, его видит только модератор, и он удаляется после решения. IP-адрес и идентификатор устройства не сохраняются.",style=MaterialTheme.typography.bodySmall)
            TextButton(onClick={updateRevision++;fetchRevision++;options=false}) { Text("Обновить карту и события") }
            Text("Персонаж пока настраивается локально. Передача местоположения друзьям здесь не включена.",style=MaterialTheme.typography.bodySmall)
            Spacer(Modifier.height(20.dp))
        }
    }
    selectedCard?.let { e ->
        val uri = LocalUriHandler.current
        ModalBottomSheet(onDismissRequest={selectedCard=null}) {
            Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(20.dp),verticalArrangement=Arrangement.spacedBy(8.dp)) {
                Text(EventCategories.label(e.category),style=MaterialTheme.typography.labelMedium)
                Text(e.title,style=MaterialTheme.typography.headlineSmall)
                AstanaTime.parseIso(e.startAt)?.let { Text(AstanaTime.label(it),style=MaterialTheme.typography.titleSmall) }
                val where = listOf(e.place, e.address).filter { it.isNotBlank() }.joinToString(" · ")
                if (where.isNotBlank()) Text(where,style=MaterialTheme.typography.bodyMedium)
                if (e.price.isNotBlank()) Text(e.price,style=MaterialTheme.typography.bodyMedium)
                if (e.description.isNotBlank()) Text(e.description,style=MaterialTheme.typography.bodyMedium)
                Button(onClick={ uri.openUri(twoGisUrl(e.point)) },modifier=Modifier.fillMaxWidth()) { Text("Открыть в 2ГИС") }
                // Curated picks link to the announcement: tickets are sold there, not here.
                if (e.sourceUrl.startsWith("https://")) OutlinedButton(onClick={ uri.openUri(e.sourceUrl) },modifier=Modifier.fillMaxWidth()) {
                    Text(if (e.sourceName.isNotBlank()) "Подробнее: ${e.sourceName}" else "Подробнее у источника")
                }
                Spacer(Modifier.height(20.dp))
            }
        }
    }
    place?.let { p ->
        val info = p.toPlaceInfo(dataRelease)
        val uri = LocalUriHandler.current
        val nearby = eventsService.near(feed.events, info.point).take(12)
        ModalBottomSheet(onDismissRequest={place=null}) {
            Column(Modifier.fillMaxWidth().heightIn(max=650.dp).verticalScroll(rememberScrollState()).padding(20.dp),verticalArrangement=Arrangement.spacedBy(10.dp)) {
                CityPlaceDetails(p, selectedEntranceId) { selectedEntranceId = it }
                Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(onClick={ uri.openUri(twoGisUrl(info.point)) }) { Text("Открыть в 2ГИС") }
                    OutlinedButton(onClick={ reportPlace = info; place = null }) { Text("Неточность на карте") }
                }
                if (p.buildingId != null) {
                    VenueBrowser(venue=selectedVenue ?: EventVenue(p.buildingId),onSelect={selectedVenue=it},
                        active=active,onOpenEvent={id -> place=null;onOpenEvent(id)})
                } else {
                    if (p.geometryKind != "point") Text("У этого объекта пока нет устойчивого идентификатора здания. Можно создать событие в выбранной точке, но не назначить ему этаж.")
                    Text("События рядом · в радиусе 150 м",style=MaterialTheme.typography.titleSmall)
                    if(nearby.isEmpty()) Text(if(feed.source == FeedSource.NONE) "Данные сейчас недоступны" else "Пока ничего нет — можно создать своё событие")
                    nearby.forEach { e -> TextButton(onClick={ place=null; if (e.origin == EventOrigin.LIVE) onOpenEvent(e.id) else selectedCard = e }) { Text(e.title) } }
                }
                Button(onClick={
                    val point = p.creationPoint(selectedEntranceId)
                    place=null
                    onCreateHere(point.copy(venue=selectedVenue))
                },modifier=Modifier.fillMaxWidth()) { Text("Создать событие здесь") }
                TextButton(onClick={ suggestPlace = info; place = null },modifier=Modifier.fillMaxWidth()) { Text("Предложить событие без аккаунта") }
                Text("Выбор точки не подтверждает бронирование или право проводить мероприятие.",style=MaterialTheme.typography.bodySmall)
                Spacer(Modifier.height(12.dp))
            }
        }
    }
    reportPlace?.let { target ->
        ModalBottomSheet(onDismissRequest={reportPlace=null}) {
            MapReportForm(target, onSubmit = { draft -> reportsService.submit(draft) }, onDone = { reportPlace = null })
        }
    }
    suggestPlace?.let { target ->
        ModalBottomSheet(onDismissRequest={suggestPlace=null}) {
            SuggestEventForm(target, todayAstana = AstanaTime.today(nowEpochMs()), onSubmit = { draft -> eventsService.suggest(draft) }, onDone = { suggestPlace = null })
        }
    }
}

/** Shown under every form that can carry a contact; mirrors the web privacy page. */
private const val CONSENT_NOTE = "Отправляя форму с контактом, вы соглашаетесь на его обработку для ответа модератора. Согласие можно отозвать — контакт удалят."

/** «Неточность на карте»: kind, note, optional contact. The service checks and sends it. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun MapReportForm(place: PlaceInfo, onSubmit: suspend (MapReportDraft) -> SubmitResult, onDone: () -> Unit) {
    val scope = rememberCoroutineScope()
    var kind by remember { mutableStateOf<ReportKind?>(null) }
    var comment by remember { mutableStateOf("") }
    var contact by remember { mutableStateOf("") }
    var message by remember { mutableStateOf<String?>(null) }
    var sending by remember { mutableStateOf(false) }
    var done by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(20.dp),verticalArrangement=Arrangement.spacedBy(10.dp)) {
        Text("Неточность на карте",style=MaterialTheme.typography.headlineSmall)
        Text(listOf(place.namedTitle, place.address).filter { it.isNotBlank() }.joinToString(" · ").ifBlank { "Точка на карте" },style=MaterialTheme.typography.bodyMedium)
        if (done) {
            Text("Спасибо! Сообщение у модератора. Исправление появится с обновлением карты.")
            Button(onClick=onDone,modifier=Modifier.fillMaxWidth()) { Text("Готово") }
            return@Column
        }
        Text("Что не так",style=MaterialTheme.typography.titleSmall)
        Row(Modifier.horizontalScroll(rememberScrollState()),horizontalArrangement=Arrangement.spacedBy(6.dp)) {
            ReportKind.entries.forEach { k -> FilterChip(selected = kind == k, onClick = { kind = k; message = null }, label = { Text(k.label) }) }
        }
        OutlinedTextField(comment, { comment = it.take(1000); message = null }, label = { Text(kind?.hint ?: "Комментарий") },
            modifier=Modifier.fillMaxWidth(), minLines = 2)
        OutlinedTextField(contact, { contact = it.take(200) }, label = { Text("Как с вами связаться") },
            supportingText = { Text("Необязательно. Видит только модератор; удаляется после его решения.") }, singleLine = true, modifier=Modifier.fillMaxWidth())
        message?.let { Text(it,color=MaterialTheme.colorScheme.error) }
        Button(enabled = !sending, onClick = {
            sending = true
            scope.launch {
                when (val r = onSubmit(MapReportDraft(place, kind, comment, contact))) {
                    SubmitResult.Accepted -> done = true
                    is SubmitResult.Invalid -> message = r.message
                    SubmitResult.RateLimited -> message = "Слишком много сообщений подряд. Попробуйте через час."
                    is SubmitResult.Failed -> message = r.message
                }
                sending = false
            }
        }, modifier=Modifier.fillMaxWidth()) { Text(if (sending) "Отправляем…" else "Отправить") }
        Text("Исправления вносим в данные карты (OpenStreetMap) после проверки. Данные чужих карт не копируем.",style=MaterialTheme.typography.bodySmall)
        Text(CONSENT_NOTE,style=MaterialTheme.typography.bodySmall)
        Spacer(Modifier.height(20.dp))
    }
}

/** «Предложить событие» without an account: goes to the moderation queue, not straight to the map. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SuggestEventForm(place: PlaceInfo, todayAstana: String, onSubmit: suspend (SuggestionDraft) -> SubmitResult, onDone: () -> Unit) {
    val scope = rememberCoroutineScope()
    var title by remember { mutableStateOf("") }
    var category by remember { mutableStateOf("") }
    var date by remember { mutableStateOf(todayAstana) }
    var start by remember { mutableStateOf("") }
    var end by remember { mutableStateOf("") }
    var where by remember { mutableStateOf("") }
    var description by remember { mutableStateOf("") }
    var url by remember { mutableStateOf("") }
    var price by remember { mutableStateOf("") }
    var contact by remember { mutableStateOf("") }
    var message by remember { mutableStateOf<String?>(null) }
    var sending by remember { mutableStateOf(false) }
    var done by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(20.dp),verticalArrangement=Arrangement.spacedBy(10.dp)) {
        Text("Предложить событие",style=MaterialTheme.typography.headlineSmall)
        Text(listOf(place.namedTitle, place.address).filter { it.isNotBlank() }.joinToString(" · ").ifBlank { "Точка на карте" },style=MaterialTheme.typography.bodyMedium)
        if (done) {
            Text("Спасибо! Предложение у модератора. Если всё в порядке, событие появится на карте.")
            Button(onClick=onDone,modifier=Modifier.fillMaxWidth()) { Text("Готово") }
            return@Column
        }
        OutlinedTextField(title, { title = it.take(120); message = null }, label = { Text("Название") }, singleLine = true, modifier=Modifier.fillMaxWidth())
        Text("Категория",style=MaterialTheme.typography.titleSmall)
        Row(Modifier.horizontalScroll(rememberScrollState()),horizontalArrangement=Arrangement.spacedBy(6.dp)) {
            EventCategories.labels.forEach { (key, label) -> FilterChip(selected = category == key, onClick = { category = key; message = null }, label = { Text(label) }) }
        }
        OutlinedTextField(date, { date = it.take(10); message = null }, label = { Text("Дата (ГГГГ-ММ-ДД)") }, singleLine = true, modifier=Modifier.fillMaxWidth())
        Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
            OutlinedTextField(start, { start = it.take(5); message = null }, label = { Text("Начало, ЧЧ:ММ") }, singleLine = true, modifier=Modifier.weight(1f))
            OutlinedTextField(end, { end = it.take(5); message = null }, label = { Text("Конец") }, singleLine = true, modifier=Modifier.weight(1f))
        }
        OutlinedTextField(where, { where = it.take(200) }, label = { Text("Адрес или ориентир") },
            supportingText = { Text("Если пусто — подпись места на карте.") }, singleLine = true, modifier=Modifier.fillMaxWidth())
        OutlinedTextField(description, { description = it.take(2000) }, label = { Text("Описание") }, minLines = 2, modifier=Modifier.fillMaxWidth())
        OutlinedTextField(url, { url = it.take(500) }, label = { Text("Ссылка на анонс") }, singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri), modifier=Modifier.fillMaxWidth())
        OutlinedTextField(price, { price = it.filter(Char::isDigit).take(8) }, label = { Text("Цена, ₸ (пусто — бесплатно)") }, singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), modifier=Modifier.fillMaxWidth())
        OutlinedTextField(contact, { contact = it.take(200) }, label = { Text("Как с вами связаться") },
            supportingText = { Text("Необязательно. Видит только модератор, на карте не показывается; удаляется после его решения.") }, singleLine = true, modifier=Modifier.fillMaxWidth())
        message?.let { Text(it,color=MaterialTheme.colorScheme.error) }
        Button(enabled = !sending, onClick = {
            sending = true
            scope.launch {
                when (val r = onSubmit(SuggestionDraft(place, title, category, date, start, end, where, description, url, price, contact))) {
                    SubmitResult.Accepted -> done = true
                    is SubmitResult.Invalid -> message = r.message
                    SubmitResult.RateLimited -> message = "Слишком много предложений подряд. Попробуйте через час."
                    is SubmitResult.Failed -> message = r.message
                }
                sending = false
            }
        }, modifier=Modifier.fillMaxWidth()) { Text(if (sending) "Отправляем…" else "Отправить на проверку") }
        Text("Событие появится на карте после проверки модератором.",style=MaterialTheme.typography.bodySmall)
        Text(CONSENT_NOTE,style=MaterialTheme.typography.bodySmall)
        Spacer(Modifier.height(20.dp))
    }
}

/** Shared by the live place sheet and the isolated Android debug preview. */
@Composable
fun CityPlaceDetails(place: CityMessage, selectedEntranceId: String?, onSelectEntrance: (String?) -> Unit) {
    Text(place.title,style=MaterialTheme.typography.headlineSmall)
    Text(place.addressLabel(),style=MaterialTheme.typography.bodyMedium)
    if (place.id.isNotBlank()) Text("Объект: ${place.id}",style=MaterialTheme.typography.bodySmall)
    if (place.sourceRef.isNotBlank()) Text("Источник объекта: ${place.sourceRef}",style=MaterialTheme.typography.bodySmall)
    if (place.geometryKind == "stylized") Text("Стилизованная модель, не точная копия здания",style=MaterialTheme.typography.bodySmall)
    Text("Исходная точка: ${place.lat}, ${place.lng}",style=MaterialTheme.typography.bodySmall)
    Text("Входы",style=MaterialTheme.typography.titleSmall)
    Text(place.entranceStatusLabel(),style=MaterialTheme.typography.bodySmall)
    if (place.entranceStatus == CityEntranceStatus.MAPPED) {
        place.entrances.forEach { entrance ->
            OutlinedButton(onClick={onSelectEntrance(entrance.id)},modifier=Modifier.fillMaxWidth().semantics {
                selected = selectedEntranceId == entrance.id
            }) {
                Text((if (selectedEntranceId == entrance.id) "Выбран · " else "Выбрать · ") + entrance.label())
            }
        }
        if (selectedEntranceId != null) TextButton(onClick={onSelectEntrance(null)}) { Text("Сбросить выбор входа") }
    }
    Text(place.creationPoint(selectedEntranceId).selectionLabel(),style=MaterialTheme.typography.bodySmall)
}

internal fun distanceMeters(lat:Double,lng:Double,toLat:Double,toLng:Double):Double {
    val rad=PI/180; val a=sin((toLat-lat)*rad/2).pow(2)+cos(lat*rad)*cos(toLat*rad)*sin((toLng-lng)*rad/2).pow(2)
    return 6371000*2*asin(sqrt(a.coerceIn(0.0,1.0)))
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun LookChoices(title: String, choices: List<Pair<String, String>>, current: String, onPick: (String) -> Unit) {
    Text(title, style = MaterialTheme.typography.titleSmall)
    Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        choices.forEach { (id, label) -> FilterChip(selected = current == id, onClick = { onPick(id) }, label = { Text(label) }) }
    }
}
