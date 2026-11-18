package com.eventmap.server.domain.repository

import com.eventmap.server.domain.model.Media
import com.eventmap.server.domain.model.Video
import com.eventmap.server.domain.model.Attendance
import com.eventmap.server.domain.model.Badge
import com.eventmap.server.domain.model.BusinessAccount
import com.eventmap.server.domain.model.Mission
import com.eventmap.server.domain.model.TimeCapsule
import com.eventmap.server.domain.model.Event
import com.eventmap.server.domain.model.EventComment
import com.eventmap.server.domain.model.EventRating
import com.eventmap.server.domain.model.Notification
import com.eventmap.server.domain.model.SubscriptionRequest
import com.eventmap.server.domain.model.Bbox
import com.eventmap.server.domain.model.PinAnimation
import com.eventmap.server.domain.model.Quest
import com.eventmap.server.domain.model.QuestRun
import com.eventmap.server.domain.model.EventQuery
import com.eventmap.server.domain.model.Friend
import com.eventmap.server.domain.model.FriendLocation
import com.eventmap.server.domain.model.Invitation
import com.eventmap.server.domain.model.Organizer
import com.eventmap.server.domain.model.Ticket
import com.eventmap.server.domain.model.TicketGuest
import com.eventmap.server.domain.model.TicketOrder
import com.eventmap.server.domain.model.User

interface EventRepository {
    suspend fun search(query: EventQuery): List<Event>
    suspend fun byId(id: String): Event?
    suspend fun byIds(ids: List<String>): List<Event>
    suspend fun byOrganizer(organizerId: String): List<Event>
    suspend fun byOrganizers(organizerIds: List<String>, limit: Int = 50): List<Event>
    suspend fun searchText(q: String, limit: Int = 20): List<Event>
    /** Отличные категории событий, содержащие q (жанры для поиска G2) */
    suspend fun categoriesLike(q: String, limit: Int = 20): List<String>
    suspend fun create(draft: Event): Event
    /** Обновить контент-поля события (счётчики/статус не трогаем). @return null — не найдено */
    suspend fun update(id: String, draft: Event): Event?
    /** @return false — события не было */
    suspend fun delete(id: String): Boolean
    /** Переключить независимый сигнал пользователя: confirm | interest. enabled + новый счётчик. */
    suspend fun toggleSignal(eventId: String, userId: String, type: String): Pair<Boolean, Int>?
    /** Запрос на вступление; open сразу approved, approval остаётся pending, invite отклоняется. */
    suspend fun requestJoin(eventId: String, userId: String, message: String): String?
    /** Автор принимает/отклоняет заявку. null — событие/заявка не найдены или не автор. */
    suspend fun reviewJoin(eventId: String, ownerId: String, userId: String, approve: Boolean): String?
    /** Ближайший живой сигнал той же категории/темы для объединения свидетельств. */
    suspend fun findLiveSignalCandidate(draft: Event, radiusDegrees: Double = 0.002): Event?
    /** Очередь модерации V17: pending — старые сверху, остальные — новые сверху. */
    suspend fun byModeration(status: String, limit: Int = 200): List<Event>
    /** Опубликовать или отклонить ожидающее событие. null — нет такого или решение уже принято. */
    suspend fun moderate(id: String, publish: Boolean, reason: String?, reviewer: String): Event?
    /** Событие редакционного импорта по его постоянному внешнему ID. */
    suspend fun byExternalId(externalId: String): Event?
}

/** «Неточность на карте» (V18). */
interface MapReportRepository {
    suspend fun create(report: com.eventmap.server.domain.model.MapReport): com.eventmap.server.domain.model.MapReport
    /** open — старые сверху, остальные — новые сверху. */
    suspend fun byStatus(status: String, limit: Int = 200): List<com.eventmap.server.domain.model.MapReport>
    /** Закрыть открытое сообщение. null — нет такого или уже закрыто. */
    suspend fun resolve(id: String, fixed: Boolean, note: String?): com.eventmap.server.domain.model.MapReport?
}

interface OrganizerRepository {
    suspend fun byId(id: String): Organizer?
    suspend fun searchByName(q: String, limit: Int = 20): List<Organizer>
}

interface UserRepository {
    suspend fun byEmail(email: String): User?
    suspend fun create(email: String, name: String, passwordHash: String): User
    suspend fun byId(id: String): User?
    suspend fun byIds(ids: List<String>): List<User>
    suspend fun searchByName(q: String, limit: Int = 20): List<User>
    /** @return null — пользователь не найден */
    suspend fun updateProfile(id: String, displayName: String?, bio: String?): User?
    suspend fun saveInterests(id: String, interests: List<String>): Boolean
}

// ===== Профиль/подписки/уведомления/оценки (H, F, G · V9) =====

interface SubscriptionRepository {
    /** @return true — подписка создана сейчас (false — уже была) */
    suspend fun subscribe(userId: String, organizerId: String): Boolean
    suspend fun unsubscribe(userId: String, organizerId: String)
    suspend fun isSubscribed(userId: String, organizerId: String): Boolean
    suspend fun organizersOf(userId: String): List<Organizer>
    suspend fun countFor(userId: String): Int
    suspend fun subscriberCount(organizerId: String): Int
    /** ids организаторов, на которых подписан userId (для ленты F1→feed) */
    suspend fun organizerIdsOf(userId: String): List<String>
    suspend fun requestsFor(userId: String): List<SubscriptionRequest>
    /** @return false — заявка не найдена или уже обработана */
    suspend fun respondRequest(id: String, targetUserId: String, approve: Boolean): Boolean
}

interface NotificationRepository {
    suspend fun add(userId: String, type: String, text: String)
    suspend fun listFor(userId: String, limit: Int = 50): List<Notification>
    suspend fun markAllRead(userId: String)
}

interface RatingRepository {
    /** Upsert оценки; пересчитывает events.rating_avg / rating_count. @return null — событие не найдено */
    suspend fun rate(eventId: String, userId: String, value: Int, review: String, tags: List<String> = emptyList()): EventRating?
    suspend fun byEvent(eventId: String, limit: Int = 50): List<EventRating>
}

data class RefreshTokenRecord(val tokenHash: String, val userId: String, val expiresAtMs: Long, val revoked: Boolean)

interface RefreshTokenRepository {
    suspend fun save(tokenHash: String, userId: String, expiresAtMs: Long)
    suspend fun find(tokenHash: String): RefreshTokenRecord?
    suspend fun revoke(tokenHash: String)
    suspend fun revokeAllForUser(userId: String)
}

// ===== Рилс-соцслой (D9–D11, API §8.6) =====

interface CommentRepository {
    suspend fun byEvent(eventId: String, viewerId: String?): List<EventComment>
    suspend fun add(eventId: String, authorId: String, body: String, parentId: String?): EventComment
    /** @return новое количество лайков; null — комментарий не найден */
    suspend fun toggleLike(commentId: String, userId: String): Int?
}

interface ReminderRepository {
    /** @return true = напоминание включено, false = выключено */
    suspend fun toggle(userId: String, eventId: String, source: String = "bell"): Boolean
    suspend fun isSet(userId: String, eventId: String): Boolean
}

interface AttendanceRepository {
    suspend fun set(userId: String, eventId: String, type: String)
    suspend fun remove(userId: String, eventId: String)
    suspend fun get(userId: String, eventId: String): Attendance?
    /** going из attendance + анонимные билеты «+N»; результат кэшируется в events.going_count */
    suspend fun countGoing(eventId: String): Long
    /** История посещений юзера (H1 «История»): id событий с отметкой type */
    suspend fun eventIdsOf(userId: String, type: String): List<String>
    /** Участники события (D1c): id юзеров с отметкой type */
    suspend fun userIdsOf(eventId: String, type: String): List<String>
}

// ===== Бизнес-аккаунты (M, API §8.1) =====

interface BusinessRepository {
    suspend fun apply(
        userId: String,
        bin: String,
        legalName: String,
        brandName: String,
        category: String,
        phone: String?,
        social: String?,
        documents: List<Pair<String, String>>, // kind to fileUrl
    ): BusinessAccount

    suspend fun byUser(userId: String): BusinessAccount?
    suspend fun byId(id: String): BusinessAccount?
    /** Админ-модерация (M6). @return null — заявка не найдена */
    suspend fun review(id: String, approved: Boolean, reason: String?): BusinessAccount?
    /** Пин (M4). @return null — нет аккаунта */
    suspend fun updatePin(userId: String, logoUrl: String?, pinColor: String?, animationId: String?): BusinessAccount?
    /** Заявки по статусу — для админ-модерации (/admin) */
    suspend fun listByStatus(status: String, limit: Int = 200): List<BusinessAccount>
}

interface PinAnimationRepository {
    suspend fun byCategory(category: String): List<PinAnimation>
    suspend fun byId(id: String): PinAnimation?
    suspend fun add(category: String, name: String, lottieKey: String): PinAnimation
}

// ===== Геймификация (R, API §8.4) =====

interface GameRepository {
    suspend fun badgesOf(userId: String): List<Badge>
    /** Выдать значок один раз (code создаётся при отсутствии). @return true — выдан сейчас */
    suspend fun awardBadgeOnce(userId: String, code: String, title: String, emoji: String?, source: String?): Boolean
    suspend fun missionsOf(userId: String): List<Mission>
    suspend fun districtsStats(userId: String): Pair<Int, Int> // visited to total
    suspend fun visitedDistrictIds(userId: String): List<String>
    suspend fun leaderboard(): List<Triple<String, String, Long>> // districtId, name, visits
}

interface CapsuleRepository {
    suspend fun create(c: TimeCapsule): TimeCapsule
    suspend fun byId(id: String): TimeCapsule?
    /** Капсулы, доступные юзеру в bbox: адресованные ему / его собственные / публичные */
    suspend fun nearbyFor(userId: String, bbox: Bbox?): List<TimeCapsule>
    suspend fun markOpened(id: String, by: String)
}

// ===== Друзья и приглашения (N, API §8.7) =====

/** Гео-шеринг друзей (C10/L5, V12). Приватность: см. FriendLocationRepositoryImpl. */
interface FriendLocationRepository {
    /** Upsert моей позиции (клиент шлёт только при включённом тумблере I2) */
    suspend fun share(userId: String, lat: Double, lng: Double)
    /** Перестать делиться (тумблер выключен) */
    suspend fun stop(userId: String)
    /** Свежие (≤ maxAgeMs) позиции МОИХ друзей, которые делятся */
    suspend fun friendsOf(userId: String, maxAgeMs: Long): List<FriendLocation>
}

interface FriendRepository {
    /** @return false — заявка/дружба уже существует */
    suspend fun request(fromId: String, toId: String): Boolean
    /** @return true — принята; false — заявки не было */
    suspend fun respond(userId: String, otherId: String, accept: Boolean): Boolean
    suspend fun listFor(userId: String): List<Friend>
    suspend fun areFriends(a: String, b: String): Boolean
}

interface InvitationRepository {
    suspend fun create(eventId: String, templateId: String, guestUserIds: List<String>, linkToken: String?): Invitation
    suspend fun byId(id: String): Invitation?
    suspend fun byEvent(eventId: String): Invitation?
    suspend fun byLinkToken(token: String): Invitation?
    /** RSVP юзера из приложения. @return false — гость не найден в списке */
    suspend fun rsvpByUser(invitationId: String, userId: String, answer: String, plusOne: Int): Boolean
    /** RSVP по ссылке (без аккаунта): создаёт гостя с именем */
    suspend fun rsvpByLink(invitationId: String, guestName: String, answer: String, plusOne: Int)
}

// ===== Промо-квесты (Q, API §8.3) =====

interface QuestRepository {
    suspend fun create(quest: Quest): Quest
    /** Активные квесты, у которых есть точка внутри bbox; + мой прогресс */
    suspend fun nearby(bbox: Bbox?, viewerId: String?): List<Quest>
    suspend fun byId(id: String, viewerId: String?): Quest?
    /** Старт прохождения (идемпотентно). @return run */
    suspend fun join(questId: String, userId: String): QuestRun
    /** Отметить точку; @return обновлённый run. Если все точки закрыты — finished + prizeQr */
    suspend fun checkin(runId: String, pointId: String, proofType: String, mediaUrl: String?): QuestRun
    suspend fun review(questId: String, approved: Boolean): Quest?
    /** Квесты по статусу — для админ-модерации (/admin) */
    suspend fun listByStatus(status: String, limit: Int = 200): List<Quest>
}

interface XpRepository {
    suspend fun add(userId: String, source: String, sourceId: String?, amount: Int)
    suspend fun totalFor(userId: String): Long
    /** Топ игроков по XP: (userId, name, xp) по убыванию — лидерборд R2 */
    suspend fun topUsers(limit: Int = 50): List<Triple<String, String, Long>>
    /** Суммы XP по конкретным юзерам (скоуп «друзья») */
    suspend fun totalsFor(userIds: List<String>): Map<String, Long>
}

// ===== Билеты (P, API §8.2) =====

interface TicketRepository {
    /** Создаёт заказ + qty билетов: buyer, гости с userId, остальные — анонимные (owner NULL) */
    suspend fun createPaidOrder(
        eventId: String,
        buyerId: String,
        guests: List<TicketGuest>,
        amount: Int,
        currency: String,
        provider: String,
    ): TicketOrder

    suspend fun myTickets(userId: String): List<Ticket>
    suspend fun byId(ticketId: String): Ticket?
    /** Чек-ин по QR на входе. @return билет после отметки; null — не найден/не совпал/уже использован */
    suspend fun checkin(ticketId: String, qrSecret: String): Ticket?
}

// ===== Медиа-хранилище (R2/S3, §8 storage) =====

/** Порт object-storage. Реализация — SigV4-presign на чистом JDK (data/storage). */
interface StoragePort {
    /** true, если заданы env S3_ENDPOINT/S3_BUCKET/S3_ACCESS_KEY/S3_SECRET_KEY. */
    val configured: Boolean
    /** Временная ссылка для прямой загрузки файла клиентом (HTTP PUT). */
    fun presignPut(key: String, contentType: String): String
    /** Публичная ссылка для чтения загруженного файла. */
    fun publicUrl(key: String): String
}

interface MediaRepository {
    suspend fun create(
        id: String,
        ownerUserId: String,
        url: String,
        contentType: String,
        kind: String,
        eventId: String?,
    ): Media

    suspend fun byEvent(eventId: String): List<Media>
    suspend fun byId(id: String): Media?
}

/** Фолбэк-хранилище байтов в Postgres (V10) — когда S3/R2 не настроены. */
interface MediaBlobRepository {
    suspend fun save(key: String, contentType: String, bytes: ByteArray)
    suspend fun get(key: String): Pair<String, ByteArray>? // contentType to bytes
}

// ===== Видео-рилсы (E1/E2 «Сейчас») =====

interface VideoRepository {
    /** Лента «Сейчас»: свежие рилсы; viewerId — для отметки liked. */
    suspend fun feedNow(viewerId: String?): List<Video>

    suspend fun create(
        id: String,
        authorUserId: String,
        eventId: String?,
        mediaUrl: String,
        thumb: String?,
        caption: String,
        category: String,
    ): Video

    /** Тоггл ♡. @return новый счётчик лайков; null — видео не найдено. */
    suspend fun toggleReaction(videoId: String, userId: String): Int?
}

// ===== Push-уведомления (FCM/APNS) =====

interface DeviceTokenRepository {
    /** Регистрирует/обновляет токен устройства (upsert по token). */
    suspend fun register(userId: String, token: String, platform: String)
    suspend fun tokensFor(userId: String): List<String>
    suspend fun delete(token: String)
}

/** Порт отправки пушей. Реализация — FCM HTTP v1 (data/push), включается env-секретами. */
interface NotificationPort {
    /** true, если заданы FCM_PROJECT_ID/FCM_CLIENT_EMAIL/FCM_PRIVATE_KEY. */
    val configured: Boolean
    /** Шлёт пуш на все устройства пользователя. @return число успешных отправок. */
    suspend fun sendToUser(
        userId: String,
        title: String,
        body: String,
        data: Map<String, String> = emptyMap(),
    ): Int
}
