package com.eventmap.sdk.contracts

/**
 * Astana is UTC+5 all year. Dates people type and see are Astana wall-clock time,
 * whatever the phone's own time zone is.
 */
object AstanaTime {
    const val OFFSET_MS = 5 * 3_600_000L
    private const val DAY_MS = 86_400_000L
    private val iso = Regex("""^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?(?:\.\d+)?(Z|[+-]\d{2}:\d{2})$""")
    private val MONTHS = listOf("января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря")

    /** Epoch ms of an ISO-8601 time with an offset, or null. */
    fun parseIso(value: String): Long? {
        val g = iso.matchEntire(value)?.groupValues ?: return null
        val month = g[2].toInt(); val day = g[3].toInt(); val hour = g[4].toInt(); val minute = g[5].toInt()
        val second = g[6].ifEmpty { "0" }.toInt()
        if (month !in 1..12 || day !in 1..31 || hour > 23 || minute > 59 || second > 59) return null
        val offset = if (g[7] == "Z") 0L else {
            val sign = if (g[7][0] == '-') -1 else 1
            sign * (g[7].substring(1, 3).toLong() * 60 + g[7].substring(4, 6).toLong()) * 60_000L
        }
        return daysFromCivil(g[1].toInt(), month, day) * DAY_MS + (hour * 3600L + minute * 60L + second) * 1000L - offset
    }

    /** "2026-11-22" + "19:00" in Astana → epoch ms, or null (also for 31 February). */
    fun local(date: String, time: String): Long? {
        val d = Regex("""^(\d{4})-(\d{2})-(\d{2})$""").matchEntire(date)?.groupValues ?: return null
        val t = Regex("""^(\d{2}):(\d{2})$""").matchEntire(time)?.groupValues ?: return null
        val (y, m, day) = Triple(d[1].toInt(), d[2].toInt(), d[3].toInt())
        val (h, min) = t[1].toInt() to t[2].toInt()
        if (m !in 1..12 || day !in 1..31 || h > 23 || min > 59) return null
        val days = daysFromCivil(y, m, day)
        if (civilFromDays(days) != Triple(y, m, day)) return null
        return days * DAY_MS + (h * 60L + min) * 60_000L - OFFSET_MS
    }

    /** UTC ISO string the server parses everywhere ("2026-11-22T14:00:00Z"). */
    fun toIsoUtc(ms: Long): String {
        val days = ms.floorDiv(DAY_MS)
        val (y, m, d) = civilFromDays(days)
        val sec = (ms - days * DAY_MS) / 1000
        fun p(v: Long) = v.toString().padStart(2, '0')
        return "${y.toString().padStart(4, '0')}-${p(m.toLong())}-${p(d.toLong())}T${p(sec / 3600)}:${p(sec / 60 % 60)}:${p(sec % 60)}Z"
    }

    /** Today's Astana date as "YYYY-MM-DD". */
    fun today(nowMs: Long): String {
        val (y, m, d) = civilFromDays((nowMs + OFFSET_MS).floorDiv(DAY_MS))
        return "$y-${m.toString().padStart(2, '0')}-${d.toString().padStart(2, '0')}"
    }

    /** "5 декабря · 19:00". */
    fun label(ms: Long): String {
        val local = ms + OFFSET_MS
        val days = local.floorDiv(DAY_MS)
        val (_, month, day) = civilFromDays(days)
        val minutes = (local - days * DAY_MS) / 60_000L
        return "$day ${MONTHS[month - 1]} · ${(minutes / 60).toString().padStart(2, '0')}:${(minutes % 60).toString().padStart(2, '0')}"
    }

    fun isNight(nowMs: Long): Boolean {
        val hour = (nowMs + OFFSET_MS).floorDiv(3_600_000L).mod(24)
        return hour < 8 || hour >= 18
    }

    private fun daysFromCivil(year: Int, month: Int, day: Int): Long {
        val y = (if (month <= 2) year - 1 else year).toLong()
        val era = (if (y >= 0) y else y - 399) / 400
        val yoe = y - era * 400
        val doy = (153 * (month + (if (month > 2) -3 else 9)) + 2) / 5 + day - 1
        val doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
        return era * 146097 + doe - 719468
    }

    private fun civilFromDays(days: Long): Triple<Int, Int, Int> {
        val z = days + 719468
        val era = (if (z >= 0) z else z - 146096) / 146097
        val doe = z - era * 146097
        val yoe = (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365
        val doy = doe - (365 * yoe + yoe / 4 - yoe / 100)
        val mp = (5 * doy + 2) / 153
        val day = (doy - (153 * mp + 2) / 5 + 1).toInt()
        val month = (if (mp < 10) mp + 3 else mp - 9).toInt()
        val year = (yoe + era * 400 + (if (month <= 2) 1 else 0)).toInt()
        return Triple(year, month, day)
    }
}
