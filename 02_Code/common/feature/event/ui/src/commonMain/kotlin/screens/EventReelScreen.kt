package com.eventmap.event.ui.screens

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.pager.VerticalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cafe.adriel.voyager.core.screen.Screen
import cafe.adriel.voyager.navigator.LocalNavigator
import cafe.adriel.voyager.navigator.currentOrThrow
import com.eventmap.event.models.EventDetail
import com.eventmap.event.models.EventStatus
import androidx.compose.material3.Icon
import androidx.compose.ui.graphics.vector.ImageVector
import com.eventmap.theme.*
import com.eventmap.theme.ui_kit.clickableNoRipple
import cafe.adriel.voyager.koin.koinScreenModel
import com.eventmap.event.models.EventComment
import com.eventmap.event.ui.viewmodel.CommentsViewModel
import com.eventmap.event.ui.viewmodel.EventDetailViewModel
import com.eventmap.views.video.VideoPlayer
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import kotlinx.coroutines.delay
import com.eventmap.base_screen.RequestErrorBanner

// =====================================================================
//  D1a / D1b / D1c — Event Reel  (Figma «🎬 D · Событие»)
//  Swipe ↕ between events · bottom sheet collapsed ↔ expanded
//  D9 — Comments sheet · D10 — Share sheet · D11 — Bell toast
// =====================================================================

/** D1c CTA states */
enum class ReelCta { Going, Buy, ImHere, TooFar, Source }

fun ctaFor(event: EventDetail, distanceM: Int?): ReelCta = when {
    event.statusEnum() == EventStatus.Live ->
        if (distanceM != null && distanceM <= 300) ReelCta.ImHere else ReelCta.TooFar
    // Editorial picks are sold by their source, so never offer a purchase here.
    event.isEditorial -> ReelCta.Source
    !event.price.isFree -> ReelCta.Buy
    else -> ReelCta.Going
}

private enum class OverlaySheet { None, Comments, Share }

data class EventReelScreen(
    val events: List<EventDetail>,
    val startIndex: Int = 0,
) : Screen {

    @Composable
    override fun Content() {
        val nav = LocalNavigator.currentOrThrow
        val pager = rememberPagerState(initialPage = startIndex) { events.size }
        // D9: комментарии только с backend; ошибки показываются в шторке
        val commentsVm = koinScreenModel<CommentsViewModel>()
        // Медиа события (GET /events/{id}/media) — ролик текущей страницы для плеера
        val detailVm = koinScreenModel<EventDetailViewModel>()
        LaunchedEffect(pager.currentPage) { detailVm.load(events[pager.currentPage].id, force = true) }
        val media by detailVm.media.collectAsState()
        LaunchedEffect(pager.currentPage) {
            while (true) {
                delay(10_000)
                if (detailVm.media.value.any { it.status in setOf("uploading", "processing") }) detailVm.refreshMedia()
            }
        }
        val detail by detailVm.event.collectAsState()
        val friendsGoing by detailVm.friendsGoing.collectAsState()
        val interested by detailVm.interested.collectAsState()
        val confirmed by detailVm.confirmed.collectAsState()
        // ролик берём только когда медиа уже про текущую страницу (иначе при свайпе мигал бы чужой)
        val currentVideoUrl = media
            .takeIf { detail?.id == events[pager.currentPage].id }
            ?.firstOrNull { it.type == "video" && it.status == "ready" && it.url.isNotBlank() }?.url

        Box(Modifier.fillMaxSize().background(NightBackground)) {
            VerticalPager(state = pager, modifier = Modifier.fillMaxSize()) { page ->
                ReelPage(
                    // свежая карточка с бэка (живые счётчики) — как только загрузилась
                    event = detail?.takeIf { it.id == events[page].id } ?: events[page],
                    friendsGoing = friendsGoing.takeIf { detail?.id == events[page].id },
                    distanceM = null,
                    // играет только видимая страница — у остальных градиент
                    videoUrl = if (pager.currentPage == page) currentVideoUrl else null,
                    commentsVm = commentsVm,
                    // P4: оценка события (звёзды + теги + отзыв)
                    onRate = {
                        nav.push(
                            RateEventScreen(
                                eventId = events[page].id,
                                eventTitle = events[page].title,
                                placeLabel = events[page].location.name,
                            ),
                        )
                    },
                    interested = interested,
                    confirmed = confirmed,
                    onInterest = detailVm::toggleInterest,
                    onConfirm = detailVm::confirmHere,
                    onJoin = { detailVm.join() },
                    onAttend = detailVm::attend,
                    onPurchase = detailVm::purchase,
                    onBack = { nav.pop() },
                    onOpenGallery = { nav.push(EventGalleryScreen(events[page].id)) },
                    onOpenParticipants = { nav.push(EventParticipantsScreen(events[page].id)) },
                )
            }
            RequestErrorBanner(detailVm, onRetry = detailVm::reload, modifier = Modifier.align(Alignment.TopCenter).statusBarsPadding())
            if (currentVideoUrl == null && media.any { it.type == "video" }) {
                val status = media.first { it.type == "video" }.status
                Text(
                    when (status) {
                        "uploading", "processing" -> "Видео обрабатывается — появится автоматически"
                        "errored" -> "Видео не удалось обработать. Загрузите другой файл"
                        "unavailable" -> "Видеосервис временно недоступен"
                        else -> "Ролик недоступен"
                    },
                    color = Color.White, fontSize = 13.sp,
                    modifier = Modifier.align(Alignment.Center).background(Color.Black.copy(alpha = 0.65f), RoundedCornerShape(12.dp)).padding(16.dp),
                )
            }
        }
    }
}

// ─────────────────────────────────────────────────────────────────────────────
//  Single Reel Page
// ─────────────────────────────────────────────────────────────────────────────

@Composable
private fun ReelPage(
    event: EventDetail,
    friendsGoing: com.eventmap.event.models.FriendsGoing?,
    distanceM: Int?,
    videoUrl: String?,
    commentsVm: CommentsViewModel,
    onRate: () -> Unit,
    interested: Boolean,
    confirmed: Boolean,
    onInterest: () -> Unit,
    onConfirm: () -> Unit,
    onJoin: () -> Unit,
    onAttend: () -> Unit,
    onPurchase: () -> Unit,
    onBack: () -> Unit,
    onOpenGallery: () -> Unit,
    onOpenParticipants: () -> Unit,
) {
    var sheetExpanded by remember { mutableStateOf(false) }
    var overlaySheet by remember { mutableStateOf(OverlaySheet.None) }
    var bellEnabled by remember { mutableStateOf(false) }
    var showBellToast by remember { mutableStateOf(false) }
    val cta = ctaFor(event, distanceM)
    val uriHandler = androidx.compose.ui.platform.LocalUriHandler.current
    // Системный шаринг (Android chooser / iOS activity sheet)
    val share = remember { org.koin.mp.KoinPlatform.getKoin().get<com.eventmap.core.platform.share.ShareService>() }
    // Локальные напоминания: колокольчик D11 = «напомнить за час»
    val reminders = remember { org.koin.mp.KoinPlatform.getKoin().get<com.eventmap.core.platform.reminders.LocalReminders>() }

    // D11 — Bell toast auto-dismiss
    LaunchedEffect(showBellToast) {
        if (showBellToast) {
            delay(2500)
            showBellToast = false
        }
    }

    Box(Modifier.fillMaxSize()) {
        // ── Видео события: реальный плеер; нет ролика — градиент, как в макете ──
        if (videoUrl != null) {
            VideoPlayer(url = videoUrl, playing = true, modifier = Modifier.fillMaxSize())
        } else {
            Box(
                Modifier.fillMaxSize().background(
                    Brush.linearGradient(
                        listOf(Color(0xFF3A1F4D), Color(0xFF10131F)),
                        start = Offset(0f, 0f),
                        end = Offset(300f, 800f),
                    ),
                ),
            )
        }

        // Top gradient shade
        Box(
            Modifier.fillMaxWidth().height(140.dp)
                .background(Brush.verticalGradient(listOf(Color(0x8C000000), Color.Transparent))),
        )

        // ── Top bar ────────────────────────────────────────────────────────
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 58.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            RoundIconBtn("‹", onBack)
            Spacer(Modifier.width(8.dp))
            if (event.statusEnum() == EventStatus.Live) {
                ReelPill("● LIVE · ${event.liveViewers}", Live)
                Spacer(Modifier.width(6.dp))
            }
            if (event.category.isNotBlank()) {
                ReelPill(event.category, Color.Black.copy(alpha = 0.45f))
                Spacer(Modifier.width(6.dp))
            }
            Spacer(Modifier.weight(1f))
            RoundIconBtn("⋯") { }
        }

        // Feed context pill
        FeedContextPill(
            text = "↕ Похожие → сегодня → завтра",
            modifier = Modifier.align(Alignment.TopCenter).padding(top = 110.dp),
        )

        // Play button placeholder
        Text(
            "▶",
            color = Color.White.copy(alpha = 0.45f),
            fontSize = 54.sp,
            modifier = Modifier.align(Alignment.Center),
        )

        // ── Action column: ❤️ 💬 ↗ 🔔 ─────────────────────────────────────
        Column(
            Modifier.align(Alignment.CenterEnd).padding(end = 12.dp, top = 80.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            ActionBtn(
                EventMapIcons.Heart,
                formatCount(event.interestCount),
                tint = if (interested) Color(0xFFFF6B8A) else Color.White,
                onClick = onInterest,
            )
            if (event.kind == "live_signal") {
                ActionBtn(
                    EventMapIcons.Pulse,
                    formatCount(event.confirmationCount),
                    tint = if (confirmed) Soft else Color.White,
                    onClick = onConfirm,
                )
            }
            ActionBtn(EventMapIcons.Star, formatCount(event.ratingCount)) { onRate() }
            ActionBtn(EventMapIcons.Comment, formatCount(event.commentsCount)) {
                commentsVm.load(event.id) // D9: тянем комментарии события
                overlaySheet = OverlaySheet.Comments
            }
            ActionBtn(EventMapIcons.Share, null) {
                // реальный системный share вместо мок-шторки
                val date = event.startAt.take(10).takeIf { it.isNotBlank() }
                share.shareText(
                    listOfNotNull("«${event.title}»", date, event.location.name.takeIf { it.isNotBlank() })
                        .joinToString(" · ") + " — нашёл в EventMap 📍",
                )
            }
            ActionBtn(
                icon = EventMapIcons.Bell,
                label = null,
                tint = if (bellEnabled) Soft else Color.White,
                onClick = {
                    bellEnabled = !bellEnabled
                    // реальное локальное уведомление за час до старта (D11)
                    val startMs = runCatching { kotlin.time.Instant.parse(event.startAt).toEpochMilliseconds() }.getOrNull()
                    if (bellEnabled) {
                        showBellToast = true
                        if (startMs != null) {
                            reminders.schedule(
                                id = "event-${event.id}",
                                title = "Через час: ${event.title}",
                                body = event.location.name,
                                atEpochMs = startMs - 60 * 60 * 1000,
                            )
                        }
                    } else {
                        reminders.cancel("event-${event.id}")
                    }
                },
            )
        }

        // ── Organizer + title (visible when sheet collapsed) ───────────────
        AnimatedVisibility(
            visible = !sheetExpanded,
            enter = fadeIn(tween(200)),
            exit = fadeOut(tween(200)),
            modifier = Modifier
                .align(Alignment.BottomStart)
                .padding(start = 16.dp, bottom = 196.dp),
        ) {
            Column {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Box(
                        Modifier.size(30.dp).clip(RoundedCornerShape(8.dp))
                            .background(Brush.linearGradient(BrandGradient)),
                        contentAlignment = Alignment.Center,
                    ) { Text("🎤", fontSize = 14.sp) }
                    Spacer(Modifier.width(8.dp))
                    Text(
                        event.organizerName,
                        color = Color.White,
                        fontSize = 14.sp,
                        fontWeight = FontWeight.ExtraBold,
                    )
                    Spacer(Modifier.width(6.dp))
                    Text("✓", color = Soft, fontSize = 13.sp, fontWeight = FontWeight.ExtraBold)
                }
                Spacer(Modifier.height(7.dp))
                Text(
                    event.title,
                    color = Color.White,
                    fontSize = 24.sp,
                    fontWeight = FontWeight.ExtraBold,
                    modifier = Modifier.widthIn(max = 300.dp),
                )
                Spacer(Modifier.height(4.dp))
                val infoLine = if (event.statusEnum() == EventStatus.Live)
                    "LIVE · ${event.liveViewers} человек сейчас"
                else "${event.goingCount} человек идут · ${event.location.name}"
                Text(infoLine, color = Color(0xFFDFE3F0), fontSize = 12.5.sp)

                // «N друзей уже там» — реальные друзья × отметки (бэк friends-going)
                if (friendsGoing != null && friendsGoing.count > 0) {
                    Spacer(Modifier.height(7.dp))
                    val first = friendsGoing.names.firstOrNull()
                    val label = when {
                        first == null -> "${friendsGoing.count} друзей уже там"
                        friendsGoing.count == 1 -> "$first уже там"
                        else -> "$first и ещё ${friendsGoing.count - 1} — уже там"
                    }
                    ReelPill("👥 $label", Color(0xB37C5CFF))
                }
            }
        }

        // ── Bottom sheet ───────────────────────────────────────────────────
        ReelSheet(
            event = event,
            expanded = sheetExpanded,
            onExpandChange = { sheetExpanded = it },
            cta = cta,
            distanceM = distanceM,
            onCta = {
                when {
                    it == ReelCta.Source -> event.sourceUrl?.takeIf { url -> url.startsWith("https://") }?.let { url -> uriHandler.openUri(url) }
                    event.joinPolicy == "approval" -> onJoin()
                    it == ReelCta.Buy -> onPurchase()
                    else -> onAttend()
                }
            },
            onOpenGallery = onOpenGallery,
            onOpenParticipants = onOpenParticipants,
            modifier = Modifier.align(Alignment.BottomCenter),
        )

        // ── Overlay sheets ─────────────────────────────────────────────────
        if (overlaySheet != OverlaySheet.None) {
            Box(
                Modifier.fillMaxSize()
                    .background(Color.Black.copy(alpha = 0.6f))
                    .clickableNoRipple { overlaySheet = OverlaySheet.None },
            )
        }
        if (overlaySheet == OverlaySheet.Comments) {
            CommentsSheet(
                vm = commentsVm,
                onDismiss = { overlaySheet = OverlaySheet.None },
                modifier = Modifier.align(Alignment.BottomCenter),
            )
        }
        if (overlaySheet == OverlaySheet.Share) {
            ShareSheet(
                onDismiss = { overlaySheet = OverlaySheet.None },
                modifier = Modifier.align(Alignment.BottomCenter),
            )
        }

        // ── D11 Bell toast ─────────────────────────────────────────────────
        AnimatedVisibility(
            visible = showBellToast,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier.align(Alignment.BottomCenter).padding(bottom = 200.dp),
        ) {
            Box(
                Modifier.clip(RoundedCornerShape(12.dp))
                    .background(NightSurface)
                    .padding(horizontal = 16.dp, vertical = 12.dp),
            ) {
                Text(
                    "✓ Напомним за час до начала «${event.title.take(28)}»",
                    color = Soft,
                    fontSize = 13.sp,
                    fontWeight = FontWeight.Bold,
                )
            }
        }
    }
}

// ─────────────────────────────────────────────────────────────────────────────
//  Bottom Sheet (D1a collapsed / D1b expanded)
// ─────────────────────────────────────────────────────────────────────────────

@Composable
private fun ReelSheet(
    event: EventDetail,
    expanded: Boolean,
    onExpandChange: (Boolean) -> Unit,
    cta: ReelCta,
    distanceM: Int?,
    onCta: (ReelCta) -> Unit,
    onOpenGallery: () -> Unit,
    onOpenParticipants: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val height by animateDpAsState(if (expanded) 640.dp else 176.dp, tween(350))
    var dragAcc by remember { mutableStateOf(0f) }
    val drag = rememberDraggableState { delta -> dragAcc += delta }

    Column(
        modifier
            .fillMaxWidth()
            .height(height)
            .clip(RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp))
            .background(Color(0xF70D1623))
            .draggable(
                state = drag,
                orientation = Orientation.Vertical,
                onDragStopped = {
                    if (dragAcc < -60f) onExpandChange(true)
                    if (dragAcc > 60f) onExpandChange(false)
                    dragAcc = 0f
                },
            )
            .animateContentSize(),
    ) {
        // Grab handle
        Box(
            Modifier
                .align(Alignment.CenterHorizontally)
                .padding(top = 10.dp)
                .size(width = 44.dp, height = 5.dp)
                .clip(RoundedCornerShape(99.dp))
                .background(Color.White.copy(alpha = 0.28f))
                .clickableNoRipple { onExpandChange(!expanded) },
        )

        if (!expanded) {
            // D1a — collapsed
            Text(
                "▲ потяни вверх — описание",
                color = NightTextSecondary,
                fontSize = 10.5.sp,
                fontWeight = FontWeight.Medium,
                modifier = Modifier.align(Alignment.CenterHorizontally).padding(top = 6.dp),
            )
            Row(
                Modifier.padding(start = 16.dp, top = 8.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                SheetChip("📍 ${event.location.name.take(16)}")
                SheetChip("🕗 ${event.startAt.ifBlank { "скоро" }}")
                SheetChip("🎟️ ${if (event.price.isFree) "Free" else event.price.label()}")
            }
            Spacer(Modifier.height(12.dp))
            CtaBlock(cta, event, distanceM, onCta, Modifier.padding(horizontal = 16.dp))
        } else {
            // D1b — expanded
            Column(
                Modifier
                    .weight(1f)
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 18.dp),
            ) {
                Spacer(Modifier.height(14.dp))
                Text(event.title, color = Color.White, fontSize = 21.sp, fontWeight = FontWeight.ExtraBold)
                Text(
                    "${event.liveViewers} человек сейчас · 18 мин в эфире",
                    color = NightTextSecondary,
                    fontSize = 12.sp,
                )
                Spacer(Modifier.height(14.dp))
                SheetInfoRow("📍", event.location.name, distanceM?.let { "$it м · выбранная точка встречи" } ?: "Выбранная точка встречи")
                event.venue?.let { com.eventmap.map.city.EventVenueLocation(it) }
                SheetInfoRow("🕗", "Сегодня ${event.startAt.ifBlank { "20:00–23:00" }}", "идёт сейчас")
                SheetInfoRow(
                    "🎟️",
                    if (event.price.isFree) "Вход свободный" else event.price.label(),
                    if (event.price.isFree) "по регистрации" else "покупка = автоматически «иду»",
                )
                SheetInfoRow("👤", event.organizerName, "организатор · ✓ верифицирован")
                Spacer(Modifier.height(10.dp))
                Text(
                    event.description.ifBlank { "Описание отсутствует." },
                    color = Color(0xFFCDD3E6),
                    fontSize = 13.sp,
                    lineHeight = 19.sp,
                )
                Spacer(Modifier.height(16.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    TabChipBtn("Галерея · 86", onClick = onOpenGallery)
                    TabChipBtn("Участники · ${event.goingCount}", onClick = onOpenParticipants)
                }
                Spacer(Modifier.height(20.dp))
            }
            CtaBlock(cta, event, distanceM, onCta, Modifier.padding(horizontal = 16.dp))
        }
        Spacer(Modifier.height(28.dp))
    }
}

// ─────────────────────────────────────────────────────────────────────────────
//  D1c — CTA Block
// ─────────────────────────────────────────────────────────────────────────────

@Composable
private fun CtaBlock(
    cta: ReelCta,
    event: EventDetail,
    distanceM: Int?,
    onCta: (ReelCta) -> Unit,
    modifier: Modifier = Modifier,
) {
    val isEnabled = cta != ReelCta.TooFar
    val gradient = when (cta) {
        ReelCta.ImHere -> Brush.linearGradient(LiveGradient)
        ReelCta.TooFar -> Brush.linearGradient(listOf(NightSurface, NightSurface))
        else -> Brush.linearGradient(BrandGradient)
    }
    val label = when (cta) {
        ReelCta.Going -> "🙋 Приду"
        ReelCta.Buy -> "🎟️ Купить · ${event.price.label()}"
        ReelCta.ImHere, ReelCta.TooFar -> "📍 Я тоже здесь"
        ReelCta.Source -> "↗ Подробнее у источника"
    }

    Column(modifier.fillMaxWidth()) {
        Box(
            Modifier
                .fillMaxWidth()
                .height(50.dp)
                .clip(RoundedCornerShape(14.dp))
                .then(
                    if (cta == ReelCta.ImHere)
                        Modifier.shadow(8.dp, RoundedCornerShape(14.dp),
                            ambientColor = Live.copy(0.4f), spotColor = Live.copy(0.4f))
                    else Modifier,
                )
                .background(gradient)
                .clickableNoRipple { if (isEnabled) onCta(cta) },
            contentAlignment = Alignment.Center,
        ) {
            Text(
                label,
                color = if (isEnabled) Color.White else NightTextTertiary,
                fontSize = 15.sp,
                fontWeight = FontWeight.ExtraBold,
            )
        }
        Spacer(Modifier.height(6.dp))
        val hint = when (cta) {
            ReelCta.ImHere -> "✓ ты на месте — локация совпадает"
            ReelCta.TooFar -> distanceM?.let { "ты в $it м — кнопка активируется рядом с событием" }
                ?: "включи геолокацию, чтобы отметиться"
            ReelCta.Buy -> "билет = автоматически в списке «идут» · можно купить друзьям"
            ReelCta.Going -> "попадёшь в список «идут» · напомним к старту"
            ReelCta.Source -> "детали и билеты — на ${event.sourceName?.takeIf { n -> n.isNotBlank() } ?: "сайте источника"}"
        }
        Text(
            hint,
            color = if (cta == ReelCta.ImHere) Soft else NightTextSecondary,
            fontSize = 10.5.sp,
            fontWeight = FontWeight.Bold,
            textAlign = TextAlign.Center,
            modifier = Modifier.fillMaxWidth(),
        )
    }
}

// ─────────────────────────────────────────────────────────────────────────────
//  D9 — Comments Sheet
// ─────────────────────────────────────────────────────────────────────────────

@Composable
internal fun CommentsSheet(vm: CommentsViewModel, onDismiss: () -> Unit, modifier: Modifier = Modifier, heightFraction: Float = 0.67f) {
    val shown by vm.comments.collectAsState()
    val live by vm.live.collectAsState()
    var draft by remember { mutableStateOf("") }
    Column(
        modifier
            .fillMaxWidth()
            .fillMaxHeight(heightFraction)
            .clip(RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp))
            .background(Color(0xFF0D1623))
            .clickableNoRipple { /* consume */ },
    ) {
        Box(
            Modifier.align(Alignment.CenterHorizontally).padding(top = 10.dp)
                .size(width = 44.dp, height = 5.dp).clip(RoundedCornerShape(99.dp))
                .background(Color.White.copy(alpha = 0.28f)),
        )
        Text(
            "Комментарии · ${shown.size}",
            color = Color.White,
            fontSize = 14.sp,
            fontWeight = FontWeight.ExtraBold,
            textAlign = TextAlign.Center,
            modifier = Modifier.fillMaxWidth().padding(top = 16.dp, bottom = 8.dp),
        )
        RequestErrorBanner(vm)
        LazyColumn(
            Modifier.weight(1f).padding(horizontal = 16.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
            contentPadding = PaddingValues(vertical = 8.dp),
        ) {
            items(shown, key = { it.id }) { c ->
                val isReply = c.parentId != null
                Row(
                    Modifier.padding(start = if (isReply) 40.dp else 0.dp),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    val sz = if (isReply) 26.dp else 32.dp
                    Box(
                        Modifier.size(sz).clip(CircleShape)
                            .background(Color.White.copy(alpha = 0.08f)),
                        contentAlignment = Alignment.Center,
                    ) { Text("🙂", fontSize = if (isReply) 12.sp else 14.sp) }
                    Column(Modifier.weight(1f)) {
                        Row {
                            Text(c.authorName.ifEmpty { "гость" }, color = Color.White, fontSize = 12.sp, fontWeight = FontWeight.Bold)
                        }
                        Text(c.body, color = Color(0xFFCDD3E6), fontSize = 13.sp, lineHeight = 18.sp)
                        Text("Ответить", color = NightTextSecondary, fontSize = 11.sp,
                            modifier = Modifier.padding(top = 3.dp))
                    }
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        modifier = Modifier.clickableNoRipple { if (live) vm.toggleLike(c.id) },
                    ) {
                        Text(if (c.likedByMe) "♥" else "♡", color = if (c.likedByMe) Color(0xFFFF6B81) else Color.White, fontSize = 13.sp)
                        Text("${c.likeCount}", color = NightTextSecondary, fontSize = 10.sp)
                    }
                }
            }
        }
        // Input bar
        Row(
            Modifier.fillMaxWidth().background(Color(0xFF0D1623))
                .padding(horizontal = 14.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(
                Modifier.size(36.dp).clip(CircleShape).background(Color.White.copy(alpha = 0.08f)),
                contentAlignment = Alignment.Center,
            ) { Text("🙂", fontSize = 18.sp) }
            Spacer(Modifier.width(8.dp))
            TextField(
                value = draft,
                onValueChange = { draft = it },
                placeholder = { Text("Добавь комментарий…", color = NightTextSecondary, fontSize = 13.sp) },
                singleLine = true,
                colors = TextFieldDefaults.colors(
                    focusedContainerColor = Color.White.copy(alpha = 0.08f),
                    unfocusedContainerColor = Color.White.copy(alpha = 0.08f),
                    focusedTextColor = Color.White,
                    unfocusedTextColor = Color.White,
                    cursorColor = Violet400,
                    focusedIndicatorColor = Color.Transparent,
                    unfocusedIndicatorColor = Color.Transparent,
                ),
                shape = RoundedCornerShape(21.dp),
                modifier = Modifier.weight(1f).height(50.dp),
            )
            Spacer(Modifier.width(8.dp))
            Box(
                Modifier.size(42.dp).clip(CircleShape).background(Brush.linearGradient(BrandGradient))
                    .clickableNoRipple {
                        val submitted = draft
                        vm.send(submitted) { if (draft == submitted) draft = "" }
                    },
                contentAlignment = Alignment.Center,
            ) { Text("➤", color = Color.White, fontSize = 15.sp) }
        }
    }
}

// ─────────────────────────────────────────────────────────────────────────────
//  D10 — Share Sheet
// ─────────────────────────────────────────────────────────────────────────────

@Composable
private fun ShareSheet(onDismiss: () -> Unit, modifier: Modifier = Modifier) {
    Column(
        modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp))
            .background(Color(0xFF0D1623))
            .padding(bottom = 32.dp)
            .clickableNoRipple { /* consume */ },
    ) {
        Box(
            Modifier.align(Alignment.CenterHorizontally).padding(top = 10.dp)
                .size(width = 44.dp, height = 5.dp).clip(RoundedCornerShape(99.dp))
                .background(Color.White.copy(alpha = 0.28f)),
        )
        Text(
            "Поделиться событием",
            color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.ExtraBold,
            textAlign = TextAlign.Center,
            modifier = Modifier.fillMaxWidth().padding(top = 16.dp),
        )
        Spacer(Modifier.height(16.dp))
        Text(
            "ДРУЗЬЯМ В EVENTMAP",
            color = NightTextSecondary, fontSize = 10.sp, fontWeight = FontWeight.Bold,
            letterSpacing = 0.8.sp, modifier = Modifier.padding(start = 16.dp, bottom = 10.dp),
        )
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp),
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            for ((emoji, name) in listOf("😎" to "Дамир", "🥰" to "Алия", "🤓" to "Тимур", "😄" to "Сабина", "😀" to "Ержан")) {
                Column(Modifier.weight(1f), horizontalAlignment = Alignment.CenterHorizontally) {
                    Box(
                        Modifier.size(52.dp).clip(CircleShape).background(Color.White.copy(alpha = 0.08f)),
                        contentAlignment = Alignment.Center,
                    ) { Text(emoji, fontSize = 22.sp) }
                    Spacer(Modifier.height(4.dp))
                    Text(name, color = NightTextSecondary, fontSize = 10.sp, textAlign = TextAlign.Center)
                }
            }
        }
        Spacer(Modifier.height(20.dp))
        Text(
            "В ДРУГИЕ ПРИЛОЖЕНИЯ",
            color = NightTextSecondary, fontSize = 10.sp, fontWeight = FontWeight.Bold,
            letterSpacing = 0.8.sp, modifier = Modifier.padding(start = 16.dp, bottom = 10.dp),
        )
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp),
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            for ((emoji, name) in listOf("✈️" to "Telegram", "💬" to "WhatsApp", "📸" to "Instagram", "🔗" to "Ссылка", "⋯" to "Ещё")) {
                Column(Modifier.weight(1f), horizontalAlignment = Alignment.CenterHorizontally) {
                    Box(
                        Modifier.size(52.dp).clip(CircleShape).background(Color.White.copy(alpha = 0.08f)),
                        contentAlignment = Alignment.Center,
                    ) { Text(emoji, fontSize = 22.sp) }
                    Spacer(Modifier.height(4.dp))
                    Text(name, color = NightTextSecondary, fontSize = 10.sp, textAlign = TextAlign.Center)
                }
            }
        }
        Spacer(Modifier.height(20.dp))
        Box(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp).height(48.dp)
                .clip(RoundedCornerShape(12.dp)).background(Color.White.copy(alpha = 0.06f))
                .clickableNoRipple(onDismiss),
            contentAlignment = Alignment.Center,
        ) { Text("Отмена", color = Color.White, fontSize = 15.sp, fontWeight = FontWeight.SemiBold) }
    }
}

// ─────────────────────────────────────────────────────────────────────────────
//  Small components
// ─────────────────────────────────────────────────────────────────────────────

@Composable
private fun RoundIconBtn(symbol: String, onClick: () -> Unit) {
    Box(
        Modifier.size(38.dp).clip(RoundedCornerShape(19.dp))
            .background(Color.Black.copy(alpha = 0.4f))
            .clickableNoRipple(onClick),
        contentAlignment = Alignment.Center,
    ) { Text(symbol, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.Bold) }
}

@Composable
private fun ReelPill(text: String, bg: Color) {
    Box(
        Modifier.clip(RoundedCornerShape(999.dp)).background(bg)
            .padding(horizontal = 11.dp, vertical = 5.dp),
    ) { Text(text, color = Color.White, fontSize = 11.sp, fontWeight = FontWeight.ExtraBold) }
}

@Composable
private fun FeedContextPill(text: String, modifier: Modifier = Modifier) {
    Box(
        modifier.clip(RoundedCornerShape(999.dp))
            .background(Color.Black.copy(alpha = 0.45f))
            .padding(horizontal = 13.dp, vertical = 6.dp),
    ) { Text(text, color = Color(0xFFDFE3F0), fontSize = 10.5.sp, fontWeight = FontWeight.Bold) }
}

@Composable
private fun ActionBtn(
    icon: ImageVector,
    label: String?,
    tint: Color = Color.White,
    onClick: () -> Unit,
) {
    Column(horizontalAlignment = Alignment.CenterHorizontally) {
        Box(
            Modifier.size(48.dp).clip(RoundedCornerShape(12.dp))
                .background(Color.White.copy(alpha = 0.14f))
                .clickableNoRipple(onClick),
            contentAlignment = Alignment.Center,
        ) { Icon(icon, contentDescription = null, tint = tint, modifier = Modifier.size(26.dp)) }
        if (label != null) {
            Spacer(Modifier.height(4.dp))
            Text(label, color = tint, fontSize = 11.sp, fontWeight = FontWeight.Bold)
        }
    }
}

@Composable
private fun SheetChip(text: String) {
    Box(
        Modifier.clip(RoundedCornerShape(999.dp))
            .background(Color.White.copy(alpha = 0.08f))
            .padding(horizontal = 11.dp, vertical = 6.dp),
    ) { Text(text, color = Color(0xFFDFE3F0), fontSize = 11.sp, fontWeight = FontWeight.Bold) }
}

@Composable
private fun SheetInfoRow(emoji: String, value: String, caption: String) {
    Row(Modifier.padding(vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(
            Modifier.size(34.dp).clip(RoundedCornerShape(11.dp))
                .background(Color.White.copy(alpha = 0.07f)),
            contentAlignment = Alignment.Center,
        ) { Text(emoji, fontSize = 16.sp) }
        Spacer(Modifier.width(11.dp))
        Column {
            Text(value, color = Color.White, fontSize = 13.5.sp, fontWeight = FontWeight.Bold)
            Text(caption, color = NightTextSecondary, fontSize = 11.sp)
        }
    }
}

@Composable
private fun TabChipBtn(text: String, onClick: () -> Unit) {
    Box(
        Modifier.clip(RoundedCornerShape(10.dp))
            .background(Color.White.copy(alpha = 0.06f))
            .clickableNoRipple(onClick)
            .padding(horizontal = 16.dp, vertical = 8.dp),
    ) { Text(text, color = Color.White, fontSize = 12.sp, fontWeight = FontWeight.SemiBold) }
}

private fun formatCount(n: Int): String = when {
    n >= 1000 -> "${n / 1000}.${(n % 1000) / 100}k"
    else -> "$n"
}
