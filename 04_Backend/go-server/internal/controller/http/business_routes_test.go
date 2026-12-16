package http_test

import (
	"strings"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/usecase/business"
)

func TestBusinessAndQuestsThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	owner := "Bearer " + decode[authBody](t, s.do("POST", "/auth/register", `{"email":"biz@astana.kz","password":"secret1"}`).body).AccessToken
	guest := "Bearer " + decode[authBody](t, s.do("POST", "/auth/register", `{"email":"me@astana.kz","password":"secret1"}`).body).AccessToken

	if r := s.do("GET", "/business/me", "", "Authorization", owner); r.code != 404 || !strings.Contains(r.body, "NO_BUSINESS") {
		t.Fatalf("no business %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/business/apply", `{"bin":"123","legalName":"ТОО","brandName":"Кофе","category":"cafe"}`, "Authorization", owner); r.code != 422 || !strings.Contains(r.body, "BAD_BIN") {
		t.Fatalf("bad bin %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/business/apply", `{"bin":"123456789012"}`, "Authorization", owner); r.code != 400 {
		t.Fatalf("missing fields %d", r.code)
	}
	r := s.do("POST", "/business/apply", `{"bin":" 123456789012 ","legalName":"ТОО Кофе","brandName":"Кофейня","category":"cafe","documents":[{"kind":"registration","fileUrl":"https://x/doc.pdf"}]}`, "Authorization", owner)
	if r.code != 201 || !strings.Contains(r.body, `"status":"pending"`) || !strings.Contains(r.body, `"bin":"123456789012"`) ||
		!strings.Contains(r.body, `"pinColor":"#FF5C8A"`) || strings.Contains(r.body, "rejectReason") || strings.Contains(r.body, "documents") {
		t.Fatalf("apply %d %s", r.code, r.body)
	}
	bid := decode[map[string]any](t, r.body)["id"].(string)

	review := func(body string, key ...string) (int, string) {
		h := append([]string{}, key...)
		got := s.do("POST", "/admin/business/"+bid+"/review", body, h...)
		return got.code, got.body
	}
	if c, _ := review(`{"decision":"approved"}`); c != 403 {
		t.Fatalf("review without key %d", c)
	}
	if c, b := review(`{"decision":"maybe"}`, "X-Admin-Key", adminKey); c != 400 || !strings.Contains(b, "decision: approved | rejected") {
		t.Fatalf("bad decision %d %s", c, b)
	}
	if c, b := review(`{"decision":"rejected","reason":"  "}`, "X-Admin-Key", adminKey); c != 400 || !strings.Contains(b, "INVALID_REASON") {
		t.Fatalf("blank reason %d %s", c, b)
	}
	if c, b := review(`{"decision":"approved","reason":"ok"}`, "X-Admin-Key", adminKey); c != 200 || !strings.Contains(b, `"status":"approved"`) || strings.Contains(b, "rejectReason") {
		t.Fatalf("approve %d %s", c, b)
	}
	if got := s.do("POST", "/admin/business/nope/review", `{"decision":"approved"}`, "X-Admin-Key", adminKey); got.code != 404 {
		t.Fatalf("unknown application %d", got.code)
	}

	r = s.do("POST", "/admin/animation-sets", `{"category":"cafe","name":"Пар","lottieKey":"lottie/steam"}`, "X-Admin-Key", adminKey)
	if r.code != 201 {
		t.Fatalf("add animation %d %s", r.code, r.body)
	}
	anim := decode[map[string]any](t, r.body)["id"].(string)
	if r = s.do("GET", "/business/animations", "", "Authorization", owner); r.code != 200 || !strings.HasPrefix(r.body, `{"category":"cafe","animations":[{"id":"`+anim) {
		t.Fatalf("animations %d %s", r.code, r.body)
	}
	if r = s.do("PATCH", "/business/pin", `{"pinColor":"red"}`, "Authorization", owner); r.code != 422 || !strings.Contains(r.body, "BAD_COLOR") {
		t.Fatalf("bad color %d %s", r.code, r.body)
	}
	if r = s.do("PATCH", "/business/pin", `{"pinColor":"#112233","animationId":"`+anim+`"}`, "Authorization", owner); r.code != 200 || !strings.Contains(r.body, `"animationId":"`+anim) {
		t.Fatalf("pin %d %s", r.code, r.body)
	}

	r = s.do("POST", "/quests", `{"title":"Кофейный путь","prizeTitle":"Капучино","points":[{"lat":51.128,"lng":71.43,"condition":"purchase","placeName":"Кофейня"}]}`, "Authorization", owner)
	if r.code != 201 || !strings.Contains(r.body, `"status":"moderation"`) || !strings.Contains(r.body, `"ord":1`) ||
		strings.Contains(r.body, "myProgress") || strings.Contains(r.body, "checkedByMe") || !strings.Contains(r.body, `"finishersCount":0`) {
		t.Fatalf("create quest %d %s", r.code, r.body)
	}
	q := decode[struct {
		ID     string
		Points []struct{ ID string }
	}](t, r.body)
	if r = s.do("POST", "/quests", `{"title":"x","prizeTitle":"y","points":[]}`, "Authorization", guest); r.code != 422 || !strings.Contains(r.body, "NO_BUSINESS") {
		t.Fatalf("quest without business %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/quests/nearby", ""); r.body != "[]" {
		t.Fatalf("moderation quests are hidden: %s", r.body)
	}
	if r = s.do("POST", "/admin/quests/"+q.ID+"/review", `{"decision":"approved"}`, "X-Admin-Key", adminKey); r.code != 200 || !strings.Contains(r.body, `"status":"active"`) {
		t.Fatalf("quest review %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/quests/nearby?bbox=51,71,52,72", ""); !strings.Contains(r.body, q.ID) {
		t.Fatalf("nearby %s", r.body)
	}
	if r = s.do("GET", "/quests/nearby?bbox=43,76,44,77", ""); r.body != "[]" {
		t.Fatalf("other city %s", r.body)
	}
	if r = s.do("GET", "/quests/nope", ""); r.code != 404 || !strings.Contains(r.body, "QUEST_NOT_FOUND") {
		t.Fatalf("missing quest %d %s", r.code, r.body)
	}

	pid := q.Points[0].ID
	if r = s.do("GET", "/quests/"+q.ID+"/points/"+pid+"/receipt-code", "", "Authorization", guest); r.code != 403 {
		t.Fatalf("receipt code for a stranger %d", r.code)
	}
	r = s.do("GET", "/quests/"+q.ID+"/points/"+pid+"/receipt-code", "", "Authorization", owner)
	if want := `{"code":"` + business.ReceiptCode(pid, adminKey) + `"}`; r.body != want {
		t.Fatalf("receipt code %s", r.body)
	}
	if r = s.do("POST", "/quests/"+q.ID+"/points/"+pid+"/checkin", `{"qrPayload":"wrong"}`, "Authorization", guest); r.code != 422 || !strings.Contains(r.body, "QR_INVALID") {
		t.Fatalf("wrong qr %d %s", r.code, r.body)
	}
	r = s.do("POST", "/quests/"+q.ID+"/points/"+pid+"/checkin", `{"qrPayload":"`+business.ReceiptCode(pid, adminKey)+`"}`, "Authorization", guest)
	if r.code != 200 || !strings.Contains(r.body, `"checkedPoints":1,"totalPoints":1,"finished":true,"prizeQr":"`) || !strings.HasSuffix(r.body, `"xpGained":115}`) {
		t.Fatalf("checkin %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/quests/"+q.ID, "", "Authorization", guest); !strings.Contains(r.body, `"checkedByMe":true`) ||
		!strings.Contains(r.body, `"myProgress":1,"myFinished":true,"myPrizeQr":"`) || !strings.Contains(r.body, `"finishersCount":1`) {
		t.Fatalf("my progress %s", r.body)
	}
	if r = s.do("POST", "/quests/"+q.ID+"/points/nope/checkin", `{}`, "Authorization", guest); r.code != 404 {
		t.Fatalf("missing point %d", r.code)
	}
}
