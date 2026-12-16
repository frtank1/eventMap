package http_test

import (
	"context"
	"strings"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

func TestFriendsAndInvitationsThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	reg := func(email, name string) (string, string) {
		b := decode[authBody](t, s.do("POST", "/auth/register", `{"email":"`+email+`","password":"secret1","name":"`+name+`"}`).body)
		return "Bearer " + b.AccessToken, b.User["id"].(string)
	}
	a, aid := reg("a@x.kz", "Аня")
	b, bid := reg("b@x.kz", "Боря")

	if r := s.do("GET", "/friends", "", "Authorization", a); r.code != 200 || r.body != "[]" {
		t.Fatalf("no friends %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/friends/request", `{"userId":"`+bid+`"}`, "Authorization", a); r.code != 201 || r.body != "" {
		t.Fatalf("request %d %q", r.code, r.body)
	}
	if r := s.do("POST", "/friends/request", `{"userId":"`+aid+`"}`, "Authorization", b); r.code != 422 || !strings.Contains(r.body, "ALREADY") {
		t.Fatalf("again %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/friends/respond", `{"userId":"`+bid+`","accept":true}`, "Authorization", a); r.code != 404 || !strings.Contains(r.body, "NO_REQUEST") {
		t.Fatalf("sender responds %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/friends/"+bid+"/wave", "", "Authorization", a); r.code != 403 || !strings.Contains(r.body, "NOT_FRIENDS") {
		t.Fatalf("wave before %d %s", r.code, r.body)
	}
	if r := s.do("POST", "/friends/respond", `{"userId":"`+aid+`","accept":true}`, "Authorization", b); r.code != 200 {
		t.Fatalf("accept %d %s", r.code, r.body)
	}
	if r := s.do("GET", "/friends", "", "Authorization", a); r.body != `[{"userId":"`+bid+`","name":"Боря","status":"accepted"}]` {
		t.Fatalf("friends %s", r.body)
	}
	if r := s.do("POST", "/friends/location", `{"lat":51.1,"lng":71.4}`, "Authorization", b); r.code != 202 || r.body != "" {
		t.Fatalf("share %d %q", r.code, r.body)
	}
	if r := s.do("GET", "/friends/locations", "", "Authorization", a); r.body != `[{"userId":"`+bid+`","name":"Боря","lat":51.1,"lng":71.4,"agoLabel":"только что"}]` {
		t.Fatalf("locations %s", r.body)
	}
	if r := s.do("DELETE", "/friends/location", "", "Authorization", b); r.code != 200 {
		t.Fatalf("stop %d", r.code)
	}
	if r := s.do("POST", "/friends/"+bid+"/wave", "", "Authorization", a); r.code != 200 {
		t.Fatalf("wave %d", r.code)
	}

	e := entity.NewEvent()
	e.Title, e.OrganizerID = "Свадьба", &aid
	ev, _ := s.events.Create(context.Background(), e)
	_ = s.accounts.Attendance().Set(context.Background(), bid, ev.ID, "going")
	if r := s.do("GET", "/events/"+ev.ID+"/friends-going", "", "Authorization", a); r.body != `{"count":1,"names":["Боря"]}` {
		t.Fatalf("friends going %s", r.body)
	}
	if r := s.do("GET", "/events/"+ev.ID+"/rsvp", "", "Authorization", a); r.code != 404 {
		t.Fatalf("no invitation yet %d", r.code)
	}
	if r := s.do("POST", "/invitations", `{"eventId":"nope"}`, "Authorization", a); r.code != 404 || !strings.Contains(r.body, "EVENT_NOT_FOUND") {
		t.Fatalf("unknown event %d %s", r.code, r.body)
	}
	r := s.do("POST", "/invitations", `{"eventId":"`+ev.ID+`","guestUserIds":["`+bid+`"]}`, "Authorization", a)
	if r.code != 201 || !strings.Contains(r.body, `"templateId":"classic","link":"/i/`) ||
		!strings.Contains(r.body, `"guests":[{"id":"`) || !strings.Contains(r.body, `"userId":"`+bid+`","name":"Боря"}],"silent":1}`) {
		t.Fatalf("invitation %d %s", r.code, r.body)
	}
	inv := decode[struct{ ID, Link string }](t, r.body)
	if r = s.do("GET", "/invitations/"+inv.ID, "", "Authorization", a); r.code != 404 {
		t.Fatalf("the organizer is not a guest %d", r.code)
	}
	if r = s.do("GET", "/invitations/"+inv.ID, "", "Authorization", b); r.code != 200 || strings.Contains(r.body, "guests") || !strings.HasSuffix(r.body, `"silent":1}`) {
		t.Fatalf("guest card %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/invitations/"+inv.ID+"/rsvp", `{"answer":"yes","plusOne":1}`, "Authorization", b); r.code != 200 {
		t.Fatalf("rsvp %d %s", r.code, r.body)
	}
	if r = s.do("POST", inv.Link+"/rsvp", `{"answer":"no","guestName":" Тётя "}`); r.code != 200 {
		t.Fatalf("rsvp by link %d %s", r.code, r.body)
	}
	if r = s.do("POST", inv.Link+"/rsvp", `{"answer":"yes"}`); r.code != 422 || !strings.Contains(r.body, "NAME_REQUIRED") {
		t.Fatalf("nameless %d %s", r.code, r.body)
	}
	if r = s.do("GET", inv.Link, ""); r.code != 200 || !strings.HasSuffix(r.body, `"going":2,"declined":1}`) || strings.Contains(r.body, "guests") {
		t.Fatalf("web card %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/i/nope", ""); r.code != 404 {
		t.Fatalf("unknown token %d", r.code)
	}
	if r = s.do("GET", "/events/"+ev.ID+"/rsvp", "", "Authorization", b); r.code != 403 {
		t.Fatalf("dashboard for a guest %d", r.code)
	}
	if r = s.do("GET", "/events/"+ev.ID+"/rsvp", "", "Authorization", a); !strings.Contains(r.body, `"name":"Тётя","rsvp":"no"}`) ||
		!strings.Contains(r.body, `"rsvp":"yes","plusOne":1}`) {
		t.Fatalf("dashboard %s", r.body)
	}
}
