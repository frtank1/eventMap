package com.eventmap.server.presentation.routes

import io.ktor.server.application.ApplicationCall
import io.ktor.server.plugins.origin
import io.ktor.server.request.header
import java.security.MessageDigest

// Shared kernel of every service (core and map data): admin key, client address, rate limits.

internal fun ApplicationCall.validAdminKey(key: String): Boolean {
    val supplied=request.header("X-Admin-Key") ?: return false
    return key.isNotBlank() && supplied.length<=4096 && MessageDigest.isEqual(key.toByteArray(),supplied.toByteArray())
}

/** The proxy in front of the server appends the real address last; earlier entries are client-supplied. */
internal fun ApplicationCall.clientAddress(): String =
    (request.header("X-Forwarded-For")?.split(',')?.map { it.trim() }?.lastOrNull { it.isNotEmpty() }
        ?: request.origin.remoteHost).take(64)

/**
 * Sliding one-hour window per client and for the whole endpoint. In memory on purpose: client
 * addresses are hashed, never stored, and are forgotten with the window.
 */
class SuggestionLimiter(
    private val perClient: Int = 5,
    private val total: Int = 300,
    private val windowMs: Long = 3_600_000L,
    private val clock: () -> Long = System::currentTimeMillis,
) {
    private val byClient = HashMap<String, ArrayDeque<Long>>()
    private val all = ArrayDeque<Long>()

    @Synchronized fun tryAcquire(client: String): Boolean {
        val now = clock()
        val from = now - windowMs
        while (all.isNotEmpty() && all.first() <= from) all.removeFirst()
        val key = digest(client)
        val mine = byClient.getOrPut(key) { ArrayDeque() }
        while (mine.isNotEmpty() && mine.first() <= from) mine.removeFirst()
        if (mine.size >= perClient || all.size >= total) return false
        mine.addLast(now)
        all.addLast(now)
        if (byClient.size > 10_000) byClient.entries.removeIf { it.value.isEmpty() || it.value.last() <= from }
        return true
    }

    private fun digest(value: String) = MessageDigest.getInstance("SHA-256")
        .digest(value.toByteArray()).take(12).joinToString("") { "%02x".format(it) }
}
