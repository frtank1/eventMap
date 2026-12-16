package storage_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/frtank1/eventmap/backend/internal/repo/storage"
	"github.com/frtank1/eventmap/backend/internal/usecase/media"
)

// The query-string example of the AWS Signature V4 documentation ("Authenticating Requests: Using
// Query Parameters"), which uses GET and a virtual-hosted bucket; S3.PresignPut uses the same code.
func TestPresignMatchesTheAWSExample(t *testing.T) {
	got := storage.Presign("GET", "https://examplebucket.s3.amazonaws.com", "/test.txt", "us-east-1",
		"AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", 86400, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "https://examplebucket.s3.amazonaws.com/test.txt?X-Amz-Algorithm=AWS4-HMAC-SHA256" +
		"&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20130524T000000Z" +
		"&X-Amz-Expires=86400&X-Amz-SignedHeaders=host" +
		"&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestS3LinksArePathStyle(t *testing.T) {
	if storage.NewS3("", "", "b", "a", "s", "") != nil {
		t.Fatal("no endpoint: S3 is off")
	}
	s := storage.NewS3("https://acc.r2.cloudflarestorage.com/", "", "media", "AK", "SK", "")
	s.Now = func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }
	put := s.PresignPut("image/u1/m 1.jpg", "image/jpeg")
	if !strings.HasPrefix(put, "https://acc.r2.cloudflarestorage.com/media/image/u1/m%201.jpg?X-Amz-Algorithm=AWS4-HMAC-SHA256") ||
		!strings.Contains(put, "X-Amz-Credential=AK%2F20261216%2Fauto%2Fs3%2Faws4_request") || !strings.Contains(put, "X-Amz-Expires=900") {
		t.Fatal(put)
	}
	if s.PublicURL("image/u1/m.jpg") != "https://acc.r2.cloudflarestorage.com/media/image/u1/m.jpg" {
		t.Fatal(s.PublicURL("image/u1/m.jpg"))
	}
	s.PublicBase = "https://cdn.example"
	if s.PublicURL("image/u1/m.jpg") != "https://cdn.example/image/u1/m.jpg" {
		t.Fatal("public base")
	}
}

func TestDBLinksAreSignedForFifteenMinutes(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	d := &storage.DB{Base: "https://api.example/", Secret: "k", Now: func() time.Time { return now }}
	put, _ := url.Parse(d.PresignPut("video/u1/m.mp4", "video/mp4"))
	if put.Path != "/media/upload/video/u1/m.mp4" || put.Query().Get("exp") != "1800000900000" ||
		put.Query().Get("sig") != media.SignUpload("video/u1/m.mp4", 1_800_000_900_000, "k") {
		t.Fatal(put)
	}
	if d.PublicURL("video/u1/m.mp4") != "https://api.example/media/files/video/u1/m.mp4" {
		t.Fatal(d.PublicURL("video/u1/m.mp4"))
	}
}
