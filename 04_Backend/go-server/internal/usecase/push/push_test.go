package push_test

import (
	"context"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/usecase/push"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

func TestRegisterMovesTheTokenAndDefaultsToAndroid(t *testing.T) {
	ctx := context.Background()
	d, p := usecasetest.NewDevices(), &usecasetest.Pushes{}
	uc := &push.UseCase{Tokens: d, Pusher: p}
	_ = uc.Register(ctx, "u1", "tok", " ")
	if d.Owner["tok"] != "u1" || d.Kind["tok"] != "android" {
		t.Fatalf("%v %v", d.Owner, d.Kind)
	}
	_ = uc.Register(ctx, "u2", "tok", "ios") // the phone changed hands
	if d.Owner["tok"] != "u2" || d.Kind["tok"] != "ios" {
		t.Fatalf("%v %v", d.Owner, d.Kind)
	}
	if n, _ := uc.Test(ctx, "u2", "T", "B"); n != 1 || p.Log[0] != (usecasetest.Sent{User: "u2", Title: "T", Body: "B"}) {
		t.Fatalf("%d %+v", n, p.Log)
	}
}
