package persistent

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SeedDemo fills an empty dev database with a month of life, the same data as Kotlin's DemoSeed:
// 5 organizers, events for 30 days (2 live today, 1 ended yesterday), 4 users (demo1..4@eventmap.kz,
// password demo1234) who are friends and follow every organizer, ratings and comments, and 3 quests.
// It runs in one transaction and does nothing when events is not empty. hash is the bcrypt hash of
// the demo password. Kotlin's seed failed on PostgreSQL because the quests' business account
// pointed at a user it never created; here that owner exists (demo-biz@eventmap.kz).
func SeedDemo(ctx context.Context, pool *pgxpool.Pool, hash string, now time.Time) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Two instances starting at once: the second waits here and then finds the events.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7314002)"); err != nil {
		return false, err
	}
	var any bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM events)").Scan(&any); err != nil || any {
		return false, err
	}
	b := &pgx.Batch{}
	ms := now.UnixMilli()

	users := [][3]string{{"seed-user-1", "Аян", "ayan"}, {"seed-user-2", "Дана", "dana"}, {"seed-user-3", "Тимур", "timur"}, {"seed-user-4", "Айжан", "aizhan"}}
	for i, u := range users {
		b.Queue(`INSERT INTO users (id, email, name, password_hash, username, city, interests) VALUES ($1, $2, $3, $4, $5, 'Астана', 'Концерт,Спорт,Еда')`,
			u[0], fmt.Sprintf("demo%d@eventmap.kz", i+1), u[1], hash, u[2])
	}
	for a := range users {
		for c := a + 1; c < len(users); c++ { // ids are already in order: user_a < user_b
			b.Queue(`INSERT INTO friendships (user_a, user_b, status, requested_by) VALUES ($1, $2, 'accepted', $1)`, users[a][0], users[c][0])
		}
	}
	organizers := [][3]string{
		{"seed-org-rooftop", "Rooftop 360", "Крыша с видом на Байтерек · концерты и вечеринки"},
		{"seed-org-podval", "Бар «Подвал»", "Стендап по четвергам, квизы по вторникам"},
		{"seed-org-runclub", "Astana Run Club", "Забеги по набережной · вт, чт, вс"},
		{"seed-org-lectorium", "Лекторий Q", "Наука и технологии простым языком"},
		{"seed-org-artspace", "ArtSpace Astana", "Выставки, маркеты и мастер-классы"},
	}
	for _, o := range organizers {
		b.Queue(`INSERT INTO organizers (id, name, bio, is_verified, subscribers) VALUES ($1, $2, $3, TRUE, 4)`, o[0], o[1], o[2])
		for _, u := range users {
			b.Queue(`INSERT INTO organizer_subscriptions (user_id, organizer_id, created_at_ms) VALUES ($1, $2, $3)`, u[0], o[0], ms)
		}
	}

	for _, e := range demoEvents(now) {
		price := "free"
		if e.paid > 0 {
			price = "paid"
		}
		var org *string
		if e.org != "" {
			org = &e.org
		}
		day := e.day.Format(time.DateOnly)
		b.Queue(`INSERT INTO events (id, title, description, category, status, start_at, end_at, lat, lng, location_name,
			price_type, price_amount, currency, organizer_id, live_viewers, going_count)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'KZT', $13, $14, $15)`,
			e.id, e.title, e.desc, e.cat, e.status, fmt.Sprintf("%sT%02d:00", day, e.h), fmt.Sprintf("%sT%02d:00", day, min(e.h+e.dur, 23)),
			e.lat, e.lng, e.place, price, e.paid, org, e.viewers, e.going)
	}

	ratings := []struct {
		event, user, review, tags string
		value                     int
	}{
		{"seed-ev-past", "seed-user-1", "Лучший вечер месяца, звук топ!", "🔥 Атмосфера,🎶 Музыка топ", 5},
		{"seed-ev-past", "seed-user-2", "Классно, но тесновато у бара.", "🎶 Музыка топ,😕 Мало мест", 4},
		{"seed-ev-past", "seed-user-3", "", "🔥 Атмосфера", 5},
		{"seed-ev-nightbeats", "seed-user-4", "Вид на город — вау.", "🔥 Атмосфера,🍸 Бар", 5},
	}
	for _, r := range ratings {
		b.Queue(`INSERT INTO event_ratings (id, event_id, user_id, value, review, tags, created_at_ms) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			"seed-rt-"+r.event+"-"+r.user, r.event, r.user, r.value, r.review, r.tags, ms-3_600_000)
		b.Queue(`INSERT INTO attendance (user_id, event_id, type) VALUES ($1, $2, 'was')`, r.user, r.event)
	}
	b.Queue(`UPDATE events SET rating_avg = 4.7, rating_count = 3 WHERE id = 'seed-ev-past'`)
	b.Queue(`UPDATE events SET rating_avg = 5.0, rating_count = 1 WHERE id = 'seed-ev-nightbeats'`)

	for _, c := range []struct {
		event, user, body string
		likes, minAgo     int64
	}{
		{"seed-ev-nightbeats", "seed-user-4", "крыша просто 🔥 уже едем!", 12, 2},
		{"seed-ev-nightbeats", "seed-user-3", "лучший вид на город 🌃", 21, 8},
		{"seed-ev-nightbeats", "seed-user-2", "какой сет-лист сегодня?", 5, 5},
		{"seed-ev-standup", "seed-user-1", "открытый микрофон — топ, идите!", 9, 12},
		{"seed-ev-standup", "seed-user-2", "занимайте столики заранее", 4, 25},
	} {
		b.Queue(`INSERT INTO event_comments (id, event_id, author_id, body, like_count, created_at_ms) VALUES ($1, $2, $3, $4, $5, $6)`,
			"seed-cm-"+c.event+"-"+c.user, c.event, c.user, c.body, c.likes, ms-c.minAgo*60_000)
	}

	b.Queue(`INSERT INTO users (id, email, name, password_hash, city) VALUES ('seed-biz-user', 'demo-biz@eventmap.kz', 'Burger Bros', $1, 'Астана')`, hash)
	b.Queue(`INSERT INTO business_accounts (id, user_id, bin, legal_name, brand_name, category, status)
		VALUES ('seed-biz-burger', 'seed-biz-user', '000000000001', 'ТОО Burger Bros', 'Burger Bros', 'Еда', 'approved')`)
	ends := now.AddDate(0, 0, 30).Format(time.DateOnly) + "T23:59"
	type point struct {
		lat, lng    float64
		place, cond string
	}
	for _, q := range []struct {
		id, title, emoji, prize string
		chain                   bool
		points                  []point
	}{
		{"seed-quest-burgers", "Тур по бургерным", "🍔", "Бесплатный кофе в любом филиале", true, []point{
			{51.1283, 71.4380, "Burger Bros · Набережная", "geo"}, {51.1326, 71.4054, "Burger Bros · Хан Шатыр", "photo"},
			{51.0890, 71.4020, "Burger Bros · Mega", "purchase"}}},
		{"seed-quest-coffee", "5 кофеен за выходные", "☕", "Мерч Coffee Boom", false, []point{
			{51.1290, 71.4300, "Coffee Boom · Байтерек", "geo"}, {51.1440, 71.4310, "Coffee Boom · Кабанбай", "geo"},
			{51.1080, 71.4150, "Coffee Boom · Ботсад", "geo"}}},
		{"seed-quest-art", "Арт-маршрут центра", "🎨", "Проходка на выставку", true, []point{
			{51.1180, 71.4700, "Нацмузей", "photo"}, {51.1283, 71.4306, "Байтерек · смотровая", "photo"},
			{51.0894, 71.4104, "ЭКСПО · сфера", "photo"}}},
	} {
		b.Queue(`INSERT INTO quests (id, business_id, title, emoji, ordered_chain, ends_at, prize_title, status)
			VALUES ($1, 'seed-biz-burger', $2, $3, $4, $5, $6, 'active')`, q.id, q.title, q.emoji, q.chain, ends, q.prize)
		for i, p := range q.points {
			b.Queue(`INSERT INTO quest_points (id, quest_id, ord, lat, lng, place_name, condition) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				q.id+"-p"+strconv.Itoa(i+1), q.id, i+1, p.lat, p.lng, p.place, p.cond)
		}
	}
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

type demoEvent struct {
	id, title, desc, cat, status string
	day                          time.Time
	h, dur                       int
	lat, lng                     float64
	place                        string
	paid                         int
	org                          string
	viewers, going               int
}

// demoEvents is yesterday's party, two live events today and a weekly schedule for 30 days ahead.
func demoEvents(now time.Time) []demoEvent {
	today := now
	ev := []demoEvent{
		{"seed-ev-past", "Vinyl Night · ретро-вечер", "Пластинки, диджеи, старая школа.", "Концерт", "ended", today.AddDate(0, 0, -1), 20, 3, 51.1230, 71.4240, "Rooftop 360", 2500, "seed-org-rooftop", 0, 96},
		{"seed-ev-nightbeats", "Night Beats · DJ-сет на крыше", "Атмосфера, музыка и вид на ночной город. Снимай момент — он попадёт в галерею.", "Концерт", "live", today, 20, 4, 51.1283, 71.4306, "Rooftop 360", 3000, "seed-org-rooftop", 230, 118},
		{"seed-ev-standup", "Стендап-вечер · Open Mic", "Открытый микрофон: новички и хедлайнеры.", "Стендап", "live", today, 19, 3, 51.1326, 71.4054, "Бар «Подвал», Хан Шатыр", 2000, "seed-org-podval", 85, 64},
	}
	for off := 1; off <= 30; off++ {
		d := today.AddDate(0, 0, off)
		id := func(slug string) string { return "seed-ev-" + slug + "-" + strconv.Itoa(off) }
		switch d.Weekday() {
		case time.Monday:
			ev = append(ev, demoEvent{id("quiz"), "Квиз «Мозгобойня»", "7 раундов, призы от бара.", "Квиз", "soon", d, 19, 2, 51.1450, 71.4300, "Бар «Подвал»", 2500, "seed-org-podval", 0, 18 + off%20})
		case time.Tuesday:
			ev = append(ev, demoEvent{id("run"), "Вечерний забег 5К", "Лёгкий темп, любой уровень.", "Спорт", "soon", d, 19, 1, 51.1580, 71.4350, "Триатлон-парк", 0, "seed-org-runclub", 0, 25 + off%30})
		case time.Wednesday:
			ev = append(ev, demoEvent{id("lecture"), "Лекция: технологии и город", "Разбор трендов простым языком.", "Лекция", "soon", d, 20, 2, 51.0890, 71.4020, "Mega Silk Way, лекторий", 0, "seed-org-lectorium", 0, 30 + off%15})
		case time.Thursday:
			ev = append(ev, demoEvent{id("standup"), "Стендап-четверг", "Проверка нового материала.", "Стендап", "soon", d, 20, 2, 51.1326, 71.4054, "Бар «Подвал»", 2000, "seed-org-podval", 0, 40 + off%25})
		case time.Friday:
			ev = append(ev, demoEvent{id("dj"), "DJ-сет на крыше", "Пятничный сет и вид на город.", "Концерт", "soon", d, 21, 4, 51.1283, 71.4306, "Rooftop 360", 3000, "seed-org-rooftop", 0, 60 + off%40})
		case time.Saturday:
			ev = append(ev,
				demoEvent{id("market"), "Арт-маркет выходного дня", "Локальные бренды и мастер-классы.", "Выставки", "soon", d, 12, 6, 51.0894, 71.4104, "Парк ЭКСПО", 0, "seed-org-artspace", 0, 45 + off%30},
				demoEvent{id("kids"), "Детский день в парке", "Аниматоры и мороженое.", "Детям", "soon", d, 11, 3, 51.1060, 71.4160, "Ботанический сад", 0, "", 0, 35})
		case time.Sunday:
			ev = append(ev, demoEvent{id("yoga"), "Йога на рассвете", "Утренняя практика на траве.", "Йога", "soon", d, 8, 1, 51.1060, 71.4160, "Ботанический сад", 0, "seed-org-runclub", 0, 20 + off%10})
		}
	}
	return ev
}
