package http_test

import (
	"context"
	"strings"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

func TestCommentsAttendAndTicketsThroughTheRouter(t *testing.T) {
	s := newServer(t, 5, 10)
	reg := decode[authBody](t, s.do("POST", "/auth/register", `{"email":"dina@astana.kz","password":"secret1","name":"Дина"}`).body)
	me := "Bearer " + reg.AccessToken
	org := decode[authBody](t, s.do("POST", "/auth/register", `{"email":"org@astana.kz","password":"secret1"}`).body)

	mk := func(price string) string {
		e := entity.NewEvent()
		e.Title, e.Status, e.OrganizerID = "Концерт", "soon", ptrTo(org.User["id"].(string))
		e.Price = entity.Money{Type: price, Amount: 2500, Currency: "KZT"}
		c, _ := s.events.Create(context.Background(), e)
		return c.ID
	}
	free, paid := mk("free"), mk("paid")

	r := s.do("POST", "/events/"+free+"/comments", `{"body":"  Круто "}`, "Authorization", me)
	if r.code != 201 || !strings.Contains(r.body, `"body":"Круто"`) || strings.Contains(r.body, "parentId") ||
		!strings.Contains(r.body, `"likeCount":0,"likedByMe":false`) {
		t.Fatalf("comment %d %s", r.code, r.body)
	}
	cid := decode[map[string]any](t, r.body)["id"].(string)
	if r = s.do("POST", "/events/ghost/comments", `{"body":"x"}`, "Authorization", me); r.code != 404 {
		t.Fatalf("unknown event %d", r.code)
	}
	if r = s.do("POST", "/events/"+free+"/comments", `{"body":" "}`, "Authorization", me); r.code != 400 || !strings.Contains(r.body, "Пустой комментарий") {
		t.Fatalf("empty %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/comments/"+cid+"/like", "", "Authorization", me); r.body != `{"likeCount":1}` {
		t.Fatalf("like %s", r.body)
	}
	if r = s.do("GET", "/events/"+free+"/comments", "", "Authorization", me); !strings.Contains(r.body, `"likedByMe":true`) {
		t.Fatalf("liked by me %s", r.body)
	}
	if r = s.do("GET", "/events/"+free+"/comments", ""); r.code != 200 || !strings.Contains(r.body, `"likedByMe":false`) {
		t.Fatalf("guest read %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/events/"+free+"/comments", "", "Authorization", "Bearer junk"); r.code != 401 {
		t.Fatalf("a bad token is refused even where a guest may read: %d", r.code)
	}
	if r = s.do("POST", "/events/"+free+"/remind", "", "Authorization", me); r.body != `{"enabled":true}` {
		t.Fatalf("bell %s", r.body)
	}

	if r = s.do("POST", "/events/"+free+"/attend", `{"action":"going"}`, "Authorization", me); r.body != `{"status":"going","goingCount":1}` {
		t.Fatalf("attend %s", r.body)
	}
	if r = s.do("POST", "/events/"+free+"/attend", `{"action":"cancel"}`, "Authorization", me); r.body != `{"goingCount":0}` {
		t.Fatalf("cancel %s", r.body)
	}
	if r = s.do("POST", "/events/"+paid+"/attend", `{"action":"going"}`, "Authorization", me); r.code != 422 ||
		r.body != `{"error":{"code":"PAID_ONLY","message":"Платное событие — отметка только через покупку билета"}}` {
		t.Fatalf("paid %d %s", r.code, r.body)
	}

	if r = s.do("GET", "/events/"+paid+"/ticket", "", "Authorization", me); r.body != `{}` {
		t.Fatalf("no ticket: %s (status none is the default and omitted)", r.body)
	}
	r = s.do("POST", "/events/"+paid+"/tickets/purchase", `{"guests":[{},{"userId":" "}]}`, "Authorization", me)
	if r.code != 201 || !strings.Contains(r.body, `"status":"paid","qty":3,"amount":7500,"currency":"KZT"`) {
		t.Fatalf("purchase %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/events/"+free+"/purchase", "", "Authorization", me); r.code != 422 || !strings.Contains(r.body, "FREE_EVENT") {
		t.Fatalf("free purchase %d %s", r.code, r.body)
	}
	if r = s.do("GET", "/events/"+paid+"/ticket", "", "Authorization", me); r.body != `{"status":"paid"}` {
		t.Fatalf("ticket status %s", r.body)
	}
	tickets := decode[[]map[string]any](t, s.do("GET", "/tickets/my", "", "Authorization", me).body)
	if len(tickets) != 1 || tickets[0]["eventTitle"] != "Концерт" && tickets[0]["eventTitle"] != "" {
		t.Fatalf("my tickets %v", tickets)
	}
	tid := tickets[0]["id"].(string)
	qr := decode[map[string]string](t, s.do("GET", "/tickets/"+tid+"/qr", "", "Authorization", me).body)["qrSecret"]
	if r = s.do("GET", "/tickets/"+tid+"/qr", "", "Authorization", "Bearer "+org.AccessToken); r.code != 403 {
		t.Fatalf("someone else's QR %d", r.code)
	}
	if r = s.do("POST", "/tickets/"+tid+"/checkin", `{"qrSecret":"`+qr+`"}`, "Authorization", me); r.code != 403 {
		t.Fatalf("buyer cannot scan %d", r.code)
	}
	if r = s.do("POST", "/tickets/"+tid+"/checkin", `{"qrSecret":"`+qr+`"}`, "Authorization", "Bearer "+org.AccessToken); r.code != 200 ||
		!strings.Contains(r.body, `"status":"used"`) {
		t.Fatalf("checkin %d %s", r.code, r.body)
	}
	if r = s.do("POST", "/tickets/"+tid+"/checkin", `{"qrSecret":"`+qr+`"}`, "Authorization", "Bearer "+org.AccessToken); r.code != 404 ||
		!strings.Contains(r.body, "TICKET_INVALID") {
		t.Fatalf("second scan %d %s", r.code, r.body)
	}
}

func ptrTo[T any](v T) *T { return &v }
