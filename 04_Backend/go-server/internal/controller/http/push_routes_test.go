package http_test

import "testing"

func TestPushThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	reg := decode[authBody](t, s.do("POST", "/auth/register", `{"email":"push@x.kz","password":"secret1","name":"П"}`).body)
	tok, id := "Bearer "+reg.AccessToken, reg.User["id"].(string)
	if r := s.do("POST", "/push/register", `{"token":"t1"}`); r.code != 401 {
		t.Fatalf("register without login %d", r.code)
	}
	if r := s.do("POST", "/push/register", `{"token":"  "}`, "Authorization", tok); r.code != 400 || r.body != `{"error":{"code":"BAD_REQUEST","message":"token обязателен"}}` {
		t.Fatalf("blank token %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/push/register", `{"token":"t1","platform":"ios"}`, "Authorization", tok); r.code != 200 || r.body != "" {
		t.Fatalf("register %d %q", r.code, r.body)
	}
	if r := s.do("POST", "/admin/push/test", `{"userId":"`+id+`","title":"T","body":"B"}`); r.code != 403 {
		t.Fatalf("test without key %d", r.code)
	}
	if r := s.do("POST", "/admin/push/test", `{"userId":"`+id+`","title":"T","body":"B"}`, "X-Admin-Key", adminKey); r.code != 200 || r.body != `{"sent":1}` {
		t.Fatalf("test %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/admin/push/test", `{"userId":"x"}`, "X-Admin-Key", adminKey); r.code != 400 {
		t.Fatalf("test without title %d", r.code)
	}
}
