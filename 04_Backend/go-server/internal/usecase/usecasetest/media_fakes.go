package usecasetest

import (
	"context"
	"sort"
	"sync"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

// MediaStore keeps media, blobs, reels and Mux uploads in memory. Hidden lists the events only
// their organizer may see; every other event is public.
type MediaStore struct {
	mu        sync.Mutex
	Items     map[string]entity.Media
	BlobData  map[string][]byte
	BlobType  map[string]string
	Reels     []entity.Video
	Likes     map[string]map[string]bool
	Hidden    map[string]string // event → organizer
	Confirmed map[string]bool
	Seen      map[string]bool // webhook deliveries
}

func NewMediaStore() *MediaStore {
	return &MediaStore{Items: map[string]entity.Media{}, BlobData: map[string][]byte{}, BlobType: map[string]string{},
		Likes: map[string]map[string]bool{}, Hidden: map[string]string{}, Confirmed: map[string]bool{}, Seen: map[string]bool{}}
}

type (
	mediaView  struct{ *MediaStore }
	blobView   struct{ *MediaStore }
	videoView  struct{ *MediaStore }
	accessView struct{ *MediaStore }
	muxView    struct{ *MediaStore }
)

func (s *MediaStore) MediaRepo() usecase.MediaRepo      { return mediaView{s} }
func (s *MediaStore) BlobRepo() usecase.BlobRepo        { return blobView{s} }
func (s *MediaStore) VideoRepo() usecase.VideoRepo      { return videoView{s} }
func (s *MediaStore) Access() usecase.MediaAccess       { return accessView{s} }
func (s *MediaStore) UploadRepo() usecase.MuxUploadRepo { return muxView{s} }

func (v mediaView) Create(_ context.Context, m entity.Media) (entity.Media, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.Items[m.ID]; ok {
		return m, usecase.ErrConflict
	}
	v.Items[m.ID] = m
	return m, nil
}

func (v mediaView) ByID(_ context.Context, id string) (*entity.Media, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if m, ok := v.Items[id]; ok {
		return &m, nil
	}
	return nil, nil
}

func (v mediaView) ByEvent(_ context.Context, eventID string) ([]entity.Media, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Media{}
	for _, m := range v.Items {
		if m.EventID != nil && *m.EventID == eventID {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

func (b blobView) Save(_ context.Context, key, ct string, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.BlobData[key], b.BlobType[key] = data, ct
	return nil
}

func (b blobView) Get(_ context.Context, key string) (string, []byte, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	d, ok := b.BlobData[key]
	return b.BlobType[key], d, ok, nil
}

func (a accessView) CanView(_ context.Context, eventID, userID string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	org, hidden := a.Hidden[eventID]
	return !hidden || (userID != "" && userID == org), nil
}

func (v videoView) FeedNow(_ context.Context, viewer string) ([]entity.Video, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []entity.Video{}
	for i := len(v.Reels) - 1; i >= 0; i-- {
		r := v.Reels[i]
		r.Liked = v.Likes[r.ID][viewer]
		out = append(out, r)
	}
	return out, nil
}

func (v videoView) Create(_ context.Context, id, author string, eventID *string, url string, thumb *string, caption, category string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := entity.Video{ID: id, MediaURL: url, Thumb: thumb, Caption: caption, Category: category, Status: "ready"}
	if eventID != nil {
		r.EventID = *eventID
	}
	if r.Thumb == nil {
		r.Thumb = &r.MediaURL
	}
	v.Reels = append(v.Reels, r)
	return nil
}

func (v videoView) ToggleReaction(_ context.Context, videoID, userID string) (*int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i := range v.Reels {
		if v.Reels[i].ID != videoID {
			continue
		}
		if v.Likes[videoID] == nil {
			v.Likes[videoID] = map[string]bool{}
		}
		if v.Likes[videoID][userID] {
			delete(v.Likes[videoID], userID)
			v.Reels[i].Likes--
		} else {
			v.Likes[videoID][userID] = true
			v.Reels[i].Likes++
		}
		n := v.Reels[i].Likes
		return &n, nil
	}
	return nil, nil
}

func (m muxView) Reserve(_ context.Context, id, owner, eventID, ct string, limit int, now int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, x := range m.Items {
		if x.OwnerUserID == owner && x.Provider == "mux" && x.CreatedAt >= now-86_400_000 {
			n++
		}
	}
	if n >= limit {
		return usecase.Fail(429, "VIDEO_LIMIT", "Лимит загрузок за 24 часа исчерпан")
	}
	ev := eventID
	m.Items[id] = entity.Media{ID: id, OwnerUserID: owner, EventID: &ev, ContentType: ct, Kind: "video", Provider: "mux",
		Status: "uploading", CreatedAt: now}
	return nil
}

func (m muxView) AttachUpload(context.Context, string, string) error { return nil }

func (m muxView) owned(id, owner, eventID string) (entity.Media, error) {
	x, ok := m.Items[id]
	if !ok {
		return x, usecase.Fail(404, "MEDIA_NOT_FOUND", "Медиа не найдено")
	}
	if x.Provider != "mux" || x.OwnerUserID != owner || x.EventID == nil || *x.EventID != eventID {
		return x, usecase.Fail(403, "MEDIA_FORBIDDEN", "Загрузка принадлежит другому автору или событию")
	}
	return x, nil
}

func (m muxView) Confirm(_ context.Context, id, owner, eventID, ct string) (entity.Media, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	x, err := m.owned(id, owner, eventID)
	if err != nil {
		return x, err
	}
	if x.ContentType != ct {
		return x, usecase.Fail(422, "BAD_REQUEST", "Тип файла не совпадает")
	}
	m.Confirmed[id] = true
	if x.Status == "uploading" {
		x.Status = "processing"
	}
	m.Items[id] = x
	return x, nil
}

func (m muxView) Publish(_ context.Context, id, owner, eventID, caption string, _ int64) (entity.Video, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	x, err := m.owned(id, owner, eventID)
	if err != nil {
		return entity.Video{}, err
	}
	if !m.Confirmed[id] {
		return entity.Video{}, usecase.Fail(409, "UPLOAD_INCOMPLETE", "Сначала завершите загрузку")
	}
	if x.Status == "errored" {
		return entity.Video{}, usecase.Fail(422, "VIDEO_ERRORED", "Не удалось обработать ролик. Загрузите другой файл")
	}
	for _, r := range m.Reels {
		if r.ID == id {
			return r, nil
		}
	}
	mid := id
	v := entity.Video{ID: id, EventID: eventID, Caption: caption, Status: x.Status, MediaID: &mid}
	m.Reels = append(m.Reels, v)
	return v, nil
}

func (m muxView) Apply(_ context.Context, e entity.MuxEvent, next func(string) (string, *string), _ int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Seen[e.ID] {
		return nil
	}
	m.Seen[e.ID] = true
	if e.MediaID == nil {
		return nil
	}
	x, ok := m.Items[*e.MediaID]
	if !ok {
		return nil
	}
	x.Status, _ = next(x.Status)
	if x.Status == "ready" && e.Type == "video.asset.ready" {
		x.PlaybackID = e.PlaybackID
	}
	if x.Status == "errored" {
		x.PlaybackID = nil
	}
	m.Items[x.ID] = x
	return nil
}

// FakeMux is a provider that opens uploads and signs nothing: Playback marks ready media with a fake URL.
type FakeMux struct {
	On      bool
	Uploads int
	Event   entity.MuxEvent
	Err     error
}

func (f *FakeMux) Configured() bool { return f.On }

func (f *FakeMux) CreateUpload(_ context.Context, id string) (entity.MuxUpload, error) {
	f.Uploads++
	return entity.MuxUpload{ID: "up-" + id, URL: "https://storage.mux.test/" + id}, nil
}

func (f *FakeMux) Playback(m entity.Media) entity.Media {
	if m.Provider != "mux" {
		return m
	}
	if m.Status != "ready" || m.PlaybackID == nil {
		m.URL, m.ThumbnailURL = "", nil
		return m
	}
	t := "https://image.test/" + *m.PlaybackID
	m.URL, m.ThumbnailURL = "https://stream.test/"+*m.PlaybackID, &t
	return m
}

func (f *FakeMux) VerifyWebhook([]byte, string) (entity.MuxEvent, error) { return f.Event, f.Err }
