//go:build integration

package persistent_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/pgtest"
	"github.com/frtank1/eventmap/backend/internal/repo/storage"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/media"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

func mediaUC(t *testing.T) (*media.UseCase, *persistent.EventRepo, *usecasetest.FakeMux) {
	pool := pgtest.Pool(t)
	ev := persistent.NewEventRepo(pool)
	mux := &usecasetest.FakeMux{On: true}
	return &media.UseCase{Storage: &storage.DB{Base: "http://api.test", Secret: "k", Now: time.Now}, Media: ev.Media(),
		Blobs: ev.Blobs(), Videos: ev.Videos(), Events: ev, Access: ev.MediaAccess(), Mux: mux, Uploads: ev.MuxUploads(),
		Secret: "k", MaxVideosPerDay: 3, MaxDurationSeconds: 120, Now: time.Now}, ev, mux
}

func file(key string) string { return "http://api.test/media/files/" + key }

func TestMediaAccessCoverAndBlobsOnPostgres(t *testing.T) {
	uc, ev, _ := mediaUC(t)
	pool := ev.Pool
	org, guest, approved, declined, stranger := user(t, pool, "org", "Орг"), user(t, pool, "guest", "Гость"),
		user(t, pool, "ok", "Одобрен"), user(t, pool, "no", "Отказ"), user(t, pool, "x", "Чужой")
	for _, q := range []string{
		`INSERT INTO events (id, title, category, organizer_id, cover) VALUES ('pub', 'Открытое', 'music', 'org', 'cover')`,
		`INSERT INTO events (id, title, category, organizer_id, visibility) VALUES ('priv', 'Свадьба', 'party', 'org', 'private')`,
		`INSERT INTO event_join_requests (event_id, user_id, status) VALUES ('priv', 'ok', 'approved'), ('priv', 'x', 'pending')`,
		`INSERT INTO invitations (id, event_id, template_id) VALUES ('inv', 'priv', 'classic')`,
		`INSERT INTO invitation_guests (id, invitation_id, user_id, rsvp) VALUES ('g1', 'inv', 'guest', NULL), ('g2', 'inv', 'no', 'no')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	access := ev.MediaAccess()
	for _, c := range []struct {
		event, user string
		want        bool
	}{
		{"pub", "", true}, {"priv", "", false}, {"priv", org, true}, {"priv", guest, true}, {"priv", approved, true},
		{"priv", declined, false}, {"priv", stranger, false}, {"nope", org, false},
	} {
		if got, err := access.CanView(ctx, c.event, c.user); err != nil || got != c.want {
			t.Errorf("%s by %q: %v %v", c.event, c.user, got, err)
		}
	}
	// The cover was uploaded before the event existed (no event id); events.cover links it.
	pub := "pub"
	at := func(ms int64) func() time.Time { return func() time.Time { return time.UnixMilli(ms) } }
	uc.Now = at(1000)
	_, _, _ = uc.Confirm(ctx, org, "cover", file("image/"+org+"/cover.png"), "image/png", "image", nil)
	uc.Now = at(2000)
	_, _, _ = uc.Confirm(ctx, guest, "older", file("image/"+guest+"/older.png"), "image/png", "image", &pub)
	uc.Now = at(3000)
	_, _, _ = uc.Confirm(ctx, stranger, "newer", file("image/"+stranger+"/newer.png"), "image/png", "image", &pub)
	if _, _, err := uc.Confirm(ctx, stranger, "newer", file("image/"+stranger+"/newer.png"), "image/png", "image", &pub); err == nil {
		t.Fatal("a repeated media id is refused")
	}
	list, err := uc.EventMedia(ctx, "pub", "")
	if err != nil || len(list) != 3 || list[0].ID != "cover" || list[1].ID != "newer" || list[2].ID != "older" {
		t.Fatalf("cover first, then newest: %+v %v", list, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE events SET cover = 'newer' WHERE id = 'pub'`); err != nil {
		t.Fatal(err)
	}
	if list, _ := uc.EventMedia(ctx, "pub", ""); len(list) != 2 || list[0].ID != "newer" {
		t.Fatalf("a cover by someone else than the organizer is not the cover: %+v", list)
	}
	data := make([]byte, 3<<20)
	for i := range data {
		data[i] = byte(i)
	}
	if err := uc.SaveBlob(ctx, "video/u/m.mp4", "video/mp4", data); err != nil {
		t.Fatal(err)
	}
	_ = uc.SaveBlob(ctx, "video/u/m.mp4", "video/mp4", data[:10]) // the same key again replaces it
	ct, got, found, err := uc.Blob(ctx, "video/u/m.mp4")
	if err != nil || !found || ct != "video/mp4" || len(got) != 10 {
		t.Fatalf("blob %s %d %v %v", ct, len(got), found, err)
	}
}

func TestReelsAndLikesOnPostgres(t *testing.T) {
	uc, ev, _ := mediaUC(t)
	pool := ev.Pool
	me := user(t, pool, "me", "Я")
	if _, err := pool.Exec(ctx, `INSERT INTO events (id, title, category) VALUES ('pub', 'Концерт', 'music');
		INSERT INTO events (id, title, category, visibility) VALUES ('priv', 'Свадьба', 'party', 'private')`); err != nil {
		t.Fatal(err)
	}
	pub, priv := "pub", "priv"
	v, _, err := uc.CreateVideo(ctx, me, &pub, file("video/"+me+"/v.mp4"), nil, " Танцы ", "", nil)
	if err != nil || v.Category != "music" {
		t.Fatalf("%+v %v", v, err)
	}
	_, _, _ = uc.CreateVideo(ctx, me, &priv, file("video/"+me+"/p.mp4"), nil, "", "", nil)
	_, _, _ = uc.CreateVideo(ctx, me, nil, file("video/"+me+"/n.mp4"), nil, "", "", nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ { // a burst of taps: the count ends even and never fails on the key
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := uc.React(ctx, v.ID, me); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	n, _ := uc.React(ctx, v.ID, me)
	if *n != 1 {
		t.Fatalf("after 9 taps one like: %d", *n)
	}
	feed, err := uc.Feed(ctx, me)
	if err != nil || len(feed) != 2 {
		t.Fatalf("a private event's reel stays out: %+v %v", feed, err)
	}
	var mine entity.Video
	for _, f := range feed {
		if f.ID == v.ID {
			mine = f
		}
	}
	if !mine.Liked || mine.Likes != 1 || mine.EventTitle != "Концерт" || mine.AuthorName != "Я" || mine.Caption != "Танцы" || *mine.Thumb != file("video/"+me+"/v.mp4") {
		t.Fatalf("%+v", mine)
	}
	if n, _ := uc.React(ctx, "nope", me); n != nil {
		t.Fatal("unknown video")
	}
}

func TestMuxUploadLifecycleOnPostgres(t *testing.T) {
	uc, ev, mux := mediaUC(t)
	uc.MuxOn = true
	pool := ev.Pool
	me, other := user(t, pool, "me", "Я"), user(t, pool, "other", "Другой")
	if _, err := pool.Exec(ctx, `INSERT INTO events (id, title, category) VALUES ('ev', 'Концерт', 'music')`); err != nil {
		t.Fatal(err)
	}
	evID, size := "ev", int64(1000)
	// Five uploads at once against a quota of three: the user row lock lets exactly three through.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var ids []string
	limited := 0
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, _, err := uc.BeginMux(ctx, me, &evID, "video/mp4", &size)
			mu.Lock()
			defer mu.Unlock()
			var f *usecase.MediaFailure
			switch {
			case err == nil:
				ids = append(ids, id)
			case errors.As(err, &f) && f.Code == "VIDEO_LIMIT":
				limited++
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(ids) != 3 || limited != 2 || mux.Uploads != 3 {
		t.Fatalf("quota: %d started, %d limited, %d at Mux", len(ids), limited, mux.Uploads)
	}
	id := ids[0]
	var upload *string
	_ = pool.QueryRow(ctx, "SELECT upload_id FROM mux_uploads WHERE media_id = $1", id).Scan(&upload)
	if upload == nil || *upload != "up-"+id {
		t.Fatal("the Mux upload id is stored")
	}
	var f *usecase.MediaFailure
	if _, _, err := uc.CreateVideo(ctx, me, &evID, "", nil, "", "", &id); !errors.As(err, &f) || f.Code != "UPLOAD_INCOMPLETE" {
		t.Fatal(err)
	}
	if _, _, err := uc.Confirm(ctx, other, id, "", "video/mp4", "video", &evID); !errors.As(err, &f) || f.Code != "MEDIA_FORBIDDEN" {
		t.Fatal(err)
	}
	m, _, err := uc.Confirm(ctx, me, id, "", "video/mp4", "video", &evID)
	if err != nil || m.Status != "processing" {
		t.Fatalf("%+v %v", m, err)
	}
	// The same publish twice (a retry): one reel.
	v1, _, err := uc.CreateVideo(ctx, me, &evID, "", nil, " Финал ", "", &id)
	v2, _, _ := uc.CreateVideo(ctx, me, &evID, "", nil, "другая подпись", "", &id)
	var reels int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM videos WHERE id = $1", id).Scan(&reels)
	if err != nil || reels != 1 || v1.Caption != "Финал" || v2.Caption != "Финал" || v1.EventTitle != "Концерт" || v1.Status != "processing" {
		t.Fatalf("%+v %+v %v %d", v1, v2, err, reels)
	}
	if feed, _ := uc.Feed(ctx, ""); len(feed) != 0 {
		t.Fatal("not in the feed until ready")
	}
	pb, d, asset, other2 := "pb1", 30.0, "as1", "as2"
	apply := func(e entity.MuxEvent) {
		mux.Event = e
		if err := uc.Webhook(ctx, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	upID := "up-" + id
	apply(entity.MuxEvent{ID: "e1", Type: "video.upload.asset_created", UploadID: &upID, AssetID: &asset})
	apply(entity.MuxEvent{ID: "e2", Type: "video.asset.ready", AssetID: &other2, PlaybackID: &pb, Duration: &d}) // another asset: ignored
	apply(entity.MuxEvent{ID: "e3", Type: "video.asset.ready", AssetID: &asset, PlaybackID: &pb, Duration: &d})
	feed, _ := uc.Feed(ctx, "")
	if len(feed) != 1 || feed[0].Status != "ready" || feed[0].MediaURL != "https://stream.test/pb1" {
		t.Fatalf("ready: %+v", feed)
	}
	apply(entity.MuxEvent{ID: "e4", Type: "video.asset.deleted", AssetID: &asset})
	apply(entity.MuxEvent{ID: "e3", Type: "video.asset.ready", AssetID: &asset, PlaybackID: &pb, Duration: &d}) // a replay
	apply(entity.MuxEvent{ID: "e5", Type: "video.asset.ready", AssetID: &asset, PlaybackID: &pb, Duration: &d}) // no resurrection
	var status string
	var playback, code *string
	_ = pool.QueryRow(ctx, "SELECT m.status, m.playback_id, u.error_code FROM media m JOIN mux_uploads u ON u.media_id = m.id WHERE m.id = $1",
		id).Scan(&status, &playback, &code)
	if status != "errored" || playback != nil || code == nil || *code != "PROCESSING_FAILED" {
		t.Fatalf("deleted: %s %v %v", status, playback, code)
	}
	long := 600.0
	second := ids[1]
	apply(entity.MuxEvent{ID: "e6", Type: "video.asset.ready", MediaID: &second, AssetID: &other2, PlaybackID: &pb, Duration: &long})
	_ = pool.QueryRow(ctx, "SELECT u.error_code FROM mux_uploads u WHERE u.media_id = $1", second).Scan(&code)
	if code == nil || *code != "DURATION_LIMIT" {
		t.Fatalf("too long: %v", code)
	}
}
