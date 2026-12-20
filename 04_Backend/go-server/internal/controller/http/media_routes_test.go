package http_test

import (
	"net/url"
	"strings"
	"testing"

	v1 "github.com/frtank1/eventmap/backend/internal/controller/http/v1"
)

func TestMediaThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	tok := "Bearer " + decode[authBody](t, s.do("POST", "/auth/register", `{"email":"m@x.kz","password":"secret1","name":"М"}`).body).AccessToken
	if r := s.do("POST", "/media/presign", `{"kind":"image","contentType":"image/png"}`); r.code != 401 {
		t.Fatalf("presign without login %d", r.code)
	}
	r := s.do("POST", "/media/presign", `{"kind":"image","contentType":"image/png"}`, "Authorization", tok)
	p := decode[map[string]string](t, r.body)
	if r.code != 200 || strings.Contains(r.body, "provider") || r.header.Get("Cache-Control") != "" {
		t.Fatalf("presign %d %s", r.code, r.body) // provider "storage" is Kotlin's default: left out
	}
	up, _ := url.Parse(p["uploadUrl"])
	path := up.Path + "?" + up.RawQuery
	png := "\x89PNG\r\n\x1a\n0123456789"
	if r := s.do("PUT", strings.Replace(path, "sig=", "sig=1", 1), png, "Content-Type", "image/png"); r.code != 403 {
		t.Fatalf("bad signature %d", r.code)
	}
	if r := s.do("PUT", path, "<html>", "Content-Type", "text/html; charset=utf-8"); r.code != 422 || !strings.Contains(r.body, "BAD_TYPE") {
		t.Fatalf("html %d %s", r.code, r.body)
	}
	if r := s.do("PUT", path, png, "Content-Type", "IMAGE/PNG"); r.code != 200 || r.body != "" {
		t.Fatalf("upload %d %s", r.code, r.body)
	}
	pub, _ := url.Parse(p["publicUrl"])
	f := s.do("GET", pub.Path, "")
	if f.code != 200 || f.body != png || f.header.Get("Content-Type") != "image/png" || f.header.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		f.header.Get("Accept-Ranges") != "bytes" || f.header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("file %d %q %v", f.code, f.body, f.header)
	}
	if f := s.do("GET", pub.Path, "", "Range", "bytes=-4"); f.code != 206 || f.body != "6789" || f.header.Get("Content-Range") != "bytes 14-17/18" {
		t.Fatalf("range %d %q %v", f.code, f.body, f.header)
	}
	if r := s.do("GET", "/media/files/image/x/none.png", ""); r.code != 404 {
		t.Fatalf("missing file %d", r.code)
	}
	r = s.do("POST", "/media/confirm", `{"mediaId":"`+p["mediaId"]+`","url":"`+p["publicUrl"]+`","contentType":"image/png","kind":"image","eventId":"ev"}`, "Authorization", tok)
	if r.code != 201 || !strings.Contains(r.body, `"eventId":"ev"`) || strings.Contains(r.body, "status") {
		t.Fatalf("confirm %d %s", r.code, r.body)
	}
	if r := s.do("GET", "/events/ev/media", ""); r.code != 200 || !strings.Contains(r.body, p["mediaId"]) || r.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("event media %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/media/confirm", `{"mediaId":"mux-1","url":"","contentType":"video/mp4","kind":"video"}`, "Authorization", tok); r.code != 422 ||
		r.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("mux confirm without event %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/videos", `{"mediaUrl":"https://x/v.mp4"}`, "Authorization", tok); r.code != 422 || !strings.Contains(r.body, "BAD_URL") {
		t.Fatalf("a foreign link %d %s", r.code, r.body)
	}
	vp := decode[map[string]string](t, s.do("POST", "/media/presign", `{"kind":"video","contentType":"video/mp4"}`, "Authorization", tok).body)
	vurl := vp["publicUrl"]
	r = s.do("POST", "/videos", `{"mediaUrl":"`+vurl+`","caption":" Танцы "}`, "Authorization", tok)
	if r.code != 201 || !strings.Contains(r.body, `"eventId":"","caption":"Танцы","mediaUrl":"`+vurl+`","thumb":"`+vurl+`"}`) {
		t.Fatalf("video %d %s", r.code, r.body)
	}
	vid := decode[map[string]any](t, r.body)["id"].(string)
	if r := s.do("POST", "/videos/"+vid+"/react", "{}", "Authorization", tok); r.body != `{"likeCount":1}` {
		t.Fatalf("react %s", r.body)
	}
	if r := s.do("GET", "/videos/now", "", "Authorization", tok); !strings.Contains(r.body, `"likes":1,"liked":true`) {
		t.Fatalf("feed %s", r.body)
	}
	if r := s.do("POST", "/webhooks/mux", strings.Repeat("a", 256*1024+1)); r.code != 413 {
		t.Fatalf("webhook too large %d", r.code)
	}
}

func TestByteRange(t *testing.T) {
	for _, c := range []struct {
		h        string
		from, to int
		ok       bool
	}{
		{"bytes=0-9", 0, 9, true}, {"bytes=5-", 5, 99, true}, {"bytes=5-500", 5, 99, true}, {"bytes=-10", 90, 99, true},
		{"bytes=-500", 0, 99, true}, {"bytes=5-x", 5, 99, true}, {"bytes=100-", 0, 0, false}, {"bytes=9-5", 0, 0, false},
		{"bytes=0-1,4-5", 0, 0, false}, {"bytes=-0", 0, 0, false}, {"items=0-1", 0, 0, false}, {"", 0, 0, false},
	} {
		from, to, ok := v1.ByteRange(c.h, 100)
		if ok != c.ok || (ok && (from != c.from || to != c.to)) {
			t.Errorf("%q: %d-%d %v", c.h, from, to, ok)
		}
	}
}

func TestAdminQueuesThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	if r := s.do("GET", "/admin/api/business", ""); r.code != 403 || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("without key %d %v", r.code, r.header)
	}
	if r := s.do("GET", "/admin/api/quests?status=", "", "X-Admin-Key", adminKey); r.code != 400 || !strings.Contains(r.body, "INVALID_STATUS") {
		t.Fatalf("empty status %d %s", r.code, r.body)
	}
	if r := s.do("GET", "/admin/api/business", "", "X-Admin-Key", adminKey); r.code != 200 || r.body != "[]" {
		t.Fatalf("empty queue %d %s", r.code, r.body)
	}
}
