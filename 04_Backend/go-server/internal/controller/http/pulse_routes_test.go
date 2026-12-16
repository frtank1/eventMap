package http_test

import "testing"

func TestPulseThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	tok := "Bearer " + decode[authBody](t, s.do("POST", "/auth/register", `{"email":"p@x.kz","password":"secret1","name":"П"}`).body).AccessToken
	if r := s.do("GET", "/map/pulse?bbox=1,2,3", ""); r.code != 200 || r.body != `{"events":[],"anomalies":[]}` {
		t.Fatalf("pulse %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/map/ping", `{"lat":51.1,"lng":71.4}`); r.code != 401 {
		t.Fatalf("ping without token %d", r.code)
	}
	if r := s.do("POST", "/map/ping", `{"lat":51.1}`, "Authorization", tok); r.code != 400 {
		t.Fatalf("ping without lng %d", r.code)
	}
	if r := s.do("POST", "/map/ping", `{"lat":51.1,"lng":71.4}`, "Authorization", tok); r.code != 202 || r.body != "" {
		t.Fatalf("ping %d %q", r.code, r.body)
	}
}
