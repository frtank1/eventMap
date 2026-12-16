package http_test

import (
	"strings"
	"testing"
)

func TestGameThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	reg := decode[authBody](t, s.do("POST", "/auth/register", `{"email":"g@x.kz","password":"secret1","name":"Игрок"}`).body)
	me, id := "Bearer "+reg.AccessToken, reg.User["id"].(string)

	if r := s.do("GET", "/districts/leaderboard", ""); r.code != 200 || r.body != "[]" {
		t.Fatalf("districts %d %s", r.code, r.body)
	}
	if r := s.do("GET", "/game/profile", ""); r.code != 401 {
		t.Fatalf("profile without token %d", r.code)
	}
	if r := s.do("GET", "/game/profile", "", "Authorization", me); r.body != `{"xp":0,"level":1,"levelTitle":"Новичок","nextLevelXp":100,"badges":[],"districtsVisited":0,"districtsTotal":0}` {
		t.Fatalf("profile %s", r.body)
	}
	if r := s.do("GET", "/game/missions", "", "Authorization", me); r.body != "[]" {
		t.Fatalf("missions %s", r.body)
	}
	if r := s.do("GET", "/map/fog", "", "Authorization", me); r.body != `{"visitedDistrictIds":[]}` {
		t.Fatalf("fog %s", r.body)
	}
	if r := s.do("GET", "/game/leaderboard/users?scope=friends", "", "Authorization", me); r.body != `[{"userId":"`+id+`","name":"Игрок","xp":0,"level":1,"rank":1,"isMe":true}]` {
		t.Fatalf("friends board %s", r.body)
	}
	if r := s.do("POST", "/capsules", `{"lat":51.128,"lng":71.43,"recipientType":"public"}`, "Authorization", me); r.code != 422 || !strings.Contains(r.body, "EMPTY") {
		t.Fatalf("empty capsule %d %s", r.code, r.body)
	}
	r := s.do("POST", "/capsules", `{"lat":51.128,"lng":71.43,"bodyText":"Привет","recipientType":"self_1y"}`, "Authorization", me)
	if r.code != 201 || !strings.Contains(r.body, `"recipientType":"self_1y","opened":false,"mine":true,"bodyText":"Привет","opensAtMs":`) {
		t.Fatalf("capsule %d %s", r.code, r.body)
	}
	cid := decode[map[string]any](t, r.body)["id"].(string)
	if r = s.do("GET", "/capsules/nearby?bbox=51,71,52,72", "", "Authorization", me); !strings.Contains(r.body, cid) {
		t.Fatalf("nearby %s", r.body)
	}
	if r = s.do("POST", "/capsules/"+cid+"/open", `{"lat":51.128,"lng":71.43}`, "Authorization", me); r.code != 422 || !strings.Contains(r.body, "TOO_EARLY") {
		t.Fatalf("too early %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/capsules/nope/open", `{}`, "Authorization", me); r.code != 404 {
		t.Fatalf("unknown capsule %d", r.code)
	}
	if r = s.do("POST", "/capsules", `{"lat":51.1}`, "Authorization", me); r.code != 400 {
		t.Fatalf("missing fields %d", r.code)
	}
}
