package media_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/storage"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/media"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// The rules of the Kotlin media, reel and Mux code (the Kotlin server tested only the Mux state machine).

var ctx = context.Background()

type world struct {
	uc     *media.UseCase
	store  *usecasetest.MediaStore
	mux    *usecasetest.FakeMux
	events *usecasetest.Events
	now    time.Time
}

func setup() *world {
	w := &world{store: usecasetest.NewMediaStore(), mux: &usecasetest.FakeMux{}, events: usecasetest.NewEvents(),
		now: time.UnixMilli(1_800_000_000_000)}
	now := func() time.Time { return w.now }
	w.uc = &media.UseCase{Storage: &storage.DB{Base: "https://api.test", Secret: "k", Now: now}, Media: w.store.MediaRepo(),
		Blobs: w.store.BlobRepo(), Videos: w.store.VideoRepo(), Events: w.events, Access: w.store.Access(), Mux: w.mux,
		Uploads: w.store.UploadRepo(), Secret: "k", MaxVideosPerDay: 2, MaxDurationSeconds: 120, Now: now}
	return w
}

func code(t *testing.T, err error) (int, string) {
	t.Helper()
	var f *usecase.MediaFailure
	if !errors.As(err, &f) {
		t.Fatalf("want a media failure, got %v", err)
	}
	return f.Status, f.Code
}

func TestPresignAndTheFallbackUpload(t *testing.T) {
	w := setup()
	if _, err := w.uc.Presign(ctx, "u1", "audio", "audio/mp3", nil, nil); func() string { _, c := code(t, err); return c }() != "BAD_KIND" {
		t.Fatal(err)
	}
	if _, err := w.uc.Presign(ctx, "u1", "image", "video/mp4", nil, nil); func() string { _, c := code(t, err); return c }() != "BAD_TYPE" {
		t.Fatal(err)
	}
	p, err := w.uc.Presign(ctx, "u1", "video", "video/quicktime", nil, nil)
	if err != nil || p.Provider != "storage" || !strings.HasPrefix(p.PublicURL, "https://api.test/media/files/video/u1/"+p.MediaID+".mov") {
		t.Fatalf("%+v %v", p, err)
	}
	key := "video/u1/" + p.MediaID + ".mov"
	exp := w.now.Add(media.UploadTTL).UnixMilli()
	sig := media.SignUpload(key, exp, "k")
	if !strings.HasSuffix(p.UploadURL, "?exp="+itoa(exp)+"&sig="+sig) {
		t.Fatal(p.UploadURL)
	}
	if !w.uc.ValidUpload(key, exp, strings.ToUpper(sig)) || w.uc.ValidUpload(key+"x", exp, sig) || w.uc.ValidUpload("", exp, sig) {
		t.Fatal("the signature covers the key; hex case does not matter")
	}
	w.now = w.now.Add(16 * time.Minute)
	if w.uc.ValidUpload(key, exp, sig) {
		t.Fatal("links expire")
	}
	if media.UploadLimit(key) != 64<<20 || media.UploadLimit("image/u1/a.jpg") != 8<<20 {
		t.Fatal("limits")
	}
	if _, c := code(t, w.uc.SaveBlob(ctx, key, "text/html", []byte("<html>"))); c != "BAD_TYPE" {
		t.Fatal(c)
	}
	_ = w.uc.SaveBlob(ctx, key, "video/quicktime", []byte("mov"))
	if ct, data, found, _ := w.uc.Blob(ctx, key); !found || ct != "video/quicktime" || string(data) != "mov" {
		t.Fatal("blob")
	}
}

func own(key string) string { return "https://api.test/media/files/" + key }

func TestOnlyOwnUploadsAreAccepted(t *testing.T) {
	w := setup()
	for _, url := range []string{"https://evil.test/a.png", own("image/u2/m1.png"), own("image/u1/m1.jpg"), own("video/u1/m1.png"),
		own("image/u1/other.png"), own("image/u1/m1.png") + "?x=1", ""} {
		if _, _, err := w.uc.Confirm(ctx, "u1", "m1", url, "image/png", "image", nil); func() string { _, c := code(t, err); return c }() != "BAD_URL" {
			t.Errorf("confirm accepted %q", url)
		}
	}
	if _, _, err := w.uc.Confirm(ctx, "u1", "a/b", own("image/u1/a/b.png"), "image/png", "image", nil); func() string { _, c := code(t, err); return c }() != "BAD_URL" {
		t.Error("an id with a slash")
	}
	for _, c := range []struct{ url, thumb string }{
		{"https://cdn.test/v.mp4", ""}, {own("video/u2/v.mp4"), ""}, {own("video/u1/"), ""}, {own("video/u1/a/v.mp4"), ""},
		{own("image/u1/p.png"), ""}, {own("video/u1/v.mp4"), "https://evil.test/p.png"}, {own("video/u1/v.mp4"), own("image/u2/p.png")},
	} {
		var thumb *string
		if c.thumb != "" {
			thumb = &c.thumb
		}
		if _, _, err := w.uc.CreateVideo(ctx, "u1", nil, c.url, thumb, "", "", nil); func() string { _, code := code(t, err); return code }() != "BAD_URL" {
			t.Errorf("reel accepted %q / %q", c.url, c.thumb)
		}
	}
	poster := own("image/u1/p.png")
	if _, _, err := w.uc.CreateVideo(ctx, "u1", nil, own("video/u1/v.mp4"), &poster, "", "", nil); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestConfirmAndWhoSeesMedia(t *testing.T) {
	w := setup()
	pub, hidden := "pub", "hid"
	w.store.Hidden[hidden] = "org"
	m, viaMux, err := w.uc.Confirm(ctx, "u1", "m1", own("image/u1/m1.png"), "image/png", "image", &pub)
	if err != nil || viaMux || m.Provider != "storage" || m.Status != "ready" || m.CreatedAt != w.now.UnixMilli() {
		t.Fatalf("%+v %v", m, err)
	}
	if _, _, err := w.uc.Confirm(ctx, "u1", "m1", own("image/u1/m1.png"), "image/png", "image", &pub); func() int { s, _ := code(t, err); return s }() != 409 {
		t.Fatal("a repeated id is a conflict, not a 500")
	}
	_, _, _ = w.uc.Confirm(ctx, "org", "m2", own("image/org/m2.png"), "image/png", "image", &hidden)
	_, _, _ = w.uc.Confirm(ctx, "u1", "loose", own("image/u1/loose.png"), "image/png", "image", nil)

	if list, err := w.uc.EventMedia(ctx, pub, ""); err != nil || len(list) != 1 {
		t.Fatalf("a guest sees a public event: %v %v", list, err)
	}
	if _, err := w.uc.EventMedia(ctx, hidden, "u1"); func() int { s, _ := code(t, err); return s }() != 403 {
		t.Fatal(err)
	}
	if list, _ := w.uc.EventMedia(ctx, hidden, "org"); len(list) != 1 {
		t.Fatal("the organizer sees a hidden event")
	}
	if _, err := w.uc.Get(ctx, "m2", "u1"); func() string { _, c := code(t, err); return c }() != "MEDIA_FORBIDDEN" {
		t.Fatal(err)
	}
	if _, err := w.uc.Get(ctx, "loose", "u2"); func() string { _, c := code(t, err); return c }() != "MEDIA_FORBIDDEN" {
		t.Fatal(err)
	}
	if _, err := w.uc.Get(ctx, "loose", "u1"); err != nil {
		t.Fatal("the owner sees an unattached upload")
	}
	if _, err := w.uc.Get(ctx, "nope", "u1"); func() int { s, _ := code(t, err); return s }() != 404 {
		t.Fatal(err)
	}
}

func TestStorageReels(t *testing.T) {
	w := setup()
	vid := own("video/u1/v.mp4")
	e := entity.NewEvent()
	e.Title, e.Category = "Концерт", "music"
	ev, _ := w.events.Create(ctx, e)
	if _, _, err := w.uc.CreateVideo(ctx, "u1", nil, " ", nil, "", "", nil); func() int { s, _ := code(t, err); return s }() != 400 {
		t.Fatal(err)
	}
	nope := "nope"
	if _, _, err := w.uc.CreateVideo(ctx, "u1", &nope, vid, nil, "", "", nil); func() string { _, c := code(t, err); return c }() != "EVENT_NOT_FOUND" {
		t.Fatal(err)
	}
	v, _, err := w.uc.CreateVideo(ctx, "u1", &ev.ID, vid, nil, "  Танцы ", "", nil)
	if err != nil || v.Caption != "Танцы" || v.Category != "music" || *v.Thumb != vid || v.EventID != ev.ID {
		t.Fatalf("%+v %v", v, err)
	}
	blank := "  "
	if v2, _, _ := w.uc.CreateVideo(ctx, "u1", &blank, vid, nil, "", "sport", nil); v2.EventID != "" || v2.Category != "sport" {
		t.Fatalf("a blank event id is dropped: %+v", v2)
	}
	if _, _, err := w.uc.CreateVideo(ctx, "u1", nil, vid, nil, strings.Repeat("я", 501), "", nil); func() int { s, _ := code(t, err); return s }() != 400 {
		t.Fatal("too long a caption is a 400, not a database 500")
	}
	if n, _ := w.uc.React(ctx, v.ID, "u2"); *n != 1 {
		t.Fatal("like")
	}
	feed, _ := w.uc.Feed(ctx, "u2")
	if len(feed) != 2 || feed[1].ID != v.ID || !feed[1].Liked {
		t.Fatalf("feed %+v", feed)
	}
	if n, _ := w.uc.React(ctx, v.ID, "u2"); *n != 0 {
		t.Fatal("a second tap takes the like back")
	}
	if n, _ := w.uc.React(ctx, "nope", "u2"); n != nil {
		t.Fatal("unknown video")
	}
	w.uc.MuxOn = true
	if _, _, err := w.uc.CreateVideo(ctx, "u1", nil, vid, nil, "", "", nil); func() int { s, _ := code(t, err); return s }() != 422 {
		t.Fatal("with Mux on, a bare URL is an old app")
	}
}

func TestMuxUploadToPlayback(t *testing.T) {
	w := setup()
	w.uc.MuxOn = true
	ev, hidden := "ev", "hid"
	w.store.Hidden[hidden] = "org"
	size := int64(1000)
	if _, _, err := w.uc.BeginMux(ctx, "u1", &ev, "video/mp4", &size); func() string { _, c := code(t, err); return c }() != "VIDEO_OFF" {
		t.Fatal(err)
	}
	w.mux.On = true
	big := int64(64<<20 + 1)
	if _, _, err := w.uc.BeginMux(ctx, "u1", &ev, "video/mp4", &big); func() int { s, _ := code(t, err); return s }() != 422 {
		t.Fatal(err)
	}
	if _, _, err := w.uc.BeginMux(ctx, "u1", nil, "video/mp4", &size); func() int { s, _ := code(t, err); return s }() != 422 {
		t.Fatal("an event first")
	}
	if _, _, err := w.uc.BeginMux(ctx, "u1", &hidden, "video/mp4", &size); func() int { s, _ := code(t, err); return s }() != 403 {
		t.Fatal(err)
	}
	p, err := w.uc.Presign(ctx, "u1", "video", "video/mp4", &ev, &size)
	if err != nil || p.Provider != "mux" || p.PublicURL != "" || !strings.HasPrefix(p.MediaID, "mux-") || w.mux.Uploads != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	id := p.MediaID
	_, _, _ = w.uc.BeginMux(ctx, "u1", &ev, "video/mp4", &size)
	if _, _, err := w.uc.BeginMux(ctx, "u1", &ev, "video/mp4", &size); func() int { s, _ := code(t, err); return s }() != 429 {
		t.Fatal("two a day")
	}
	if _, _, err := w.uc.CreateVideo(ctx, "u1", &ev, "", nil, "", "", &id); func() int { s, _ := code(t, err); return s }() != 409 {
		t.Fatal("publish before the upload is confirmed")
	}
	if _, _, err := w.uc.Confirm(ctx, "u2", id, "", "video/mp4", "video", &ev); func() int { s, _ := code(t, err); return s }() != 403 {
		t.Fatal("someone else's upload")
	}
	if _, _, err := w.uc.Confirm(ctx, "u1", id, "", "video/webm", "video", &ev); func() int { s, _ := code(t, err); return s }() != 422 {
		t.Fatal("type mismatch")
	}
	m, viaMux, err := w.uc.Confirm(ctx, "u1", id, "", "video/mp4", "video", &ev)
	if err != nil || !viaMux || m.Status != "processing" || m.URL != "" {
		t.Fatalf("%+v %v", m, err)
	}
	v, _, err := w.uc.CreateVideo(ctx, "u1", &ev, "", nil, " Финал ", "", &id)
	if err != nil || v.Status != "processing" || v.Caption != "Финал" || v.MediaURL != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if feed, _ := w.uc.Feed(ctx, ""); feed[0].MediaURL != "" || feed[0].Status != "processing" {
		t.Fatalf("processing: %+v", feed[0])
	}
	pb, d := "pb1", 30.0
	w.mux.Event = entity.MuxEvent{ID: "e1", Type: "video.asset.ready", MediaID: &id, PlaybackID: &pb, Duration: &d}
	if err := w.uc.Webhook(ctx, nil, ""); err != nil {
		t.Fatal(err)
	}
	feed, _ := w.uc.Feed(ctx, "")
	if feed[0].Status != "ready" || feed[0].MediaURL != "https://stream.test/pb1" || *feed[0].Thumb != "https://image.test/pb1" {
		t.Fatalf("ready: %+v", feed[0])
	}
	w.mux.Err = usecase.Fail(401, "BAD_SIGNATURE", "x")
	if err := w.uc.Webhook(ctx, nil, "bad"); func() int { s, _ := code(t, err); return s }() != 401 {
		t.Fatal(err)
	}
}

func TestNextStatus(t *testing.T) {
	pb, short, long, zero := "pb", 10.0, 121.0, 0.0
	ev := func(typ string, pb *string, d *float64) entity.MuxEvent {
		return entity.MuxEvent{Type: typ, PlaybackID: pb, Duration: d}
	}
	for _, c := range []struct {
		cur  string
		e    entity.MuxEvent
		want string
	}{
		{"processing", ev("video.asset.ready", &pb, &short), "ready"},
		{"processing", ev("video.asset.ready", &pb, &long), "errored"},
		{"processing", ev("video.asset.ready", &pb, &zero), "errored"},
		{"processing", ev("video.asset.ready", nil, &short), "errored"},
		{"processing", ev("video.asset.ready", &pb, nil), "errored"},
		{"errored", ev("video.asset.ready", &pb, &short), "errored"},
		{"ready", ev("video.asset.deleted", nil, nil), "errored"},
		{"ready", ev("video.upload.errored", nil, nil), "ready"},
		{"uploading", ev("video.upload.cancelled", nil, nil), "errored"},
		{"uploading", ev("video.upload.timed_out", nil, nil), "errored"},
		{"uploading", ev("video.upload.asset_created", nil, nil), "processing"},
		{"uploading", ev("video.asset.created", nil, nil), "uploading"},
	} {
		if got := media.NextStatus(c.cur, c.e, 120); got != c.want {
			t.Errorf("%s + %s = %s, want %s", c.cur, c.e.Type, got, c.want)
		}
	}
}
