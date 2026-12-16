package mapreport_test

import (
	"context"
	"testing"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase/mapreport"
	"github.com/frtank1/eventmap/backend/internal/usecase/usecasetest"
)

// Ported from the Kotlin MapReportsTest.rulesForKindsPlacesAndDuplicates.

func ptr[T any](v T) *T { return &v }

func point() entity.MapReport {
	return entity.MapReport{Kind: "wrong_address", Lat: 51.128, Lng: 71.43, Comment: "ул. Достык, 7", BuildingID: ptr("osm:way:123")}
}

func TestRulesForKindsPlacesAndDuplicates(t *testing.T) {
	ctx := context.Background()
	repo := &usecasetest.Reports{}
	uc := mapreport.New(repo)
	submit := func(r entity.MapReport) mapreport.Outcome {
		out, _, err := uc.Submit(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	open := func() []entity.MapReport { l, _ := repo.ByStatus(ctx, "open", 100); return l }

	if submit(point()) != mapreport.Accepted {
		t.Fatal("first report refused")
	}
	same := point()
	same.Lat = 51.12801
	submit(same)
	if len(open()) != 1 {
		t.Fatalf("same building twice: %d items", len(open()))
	}
	nonsense, empty, almaty := point(), point(), point()
	nonsense.Kind, empty.Comment = "nonsense", ""
	almaty.Lat, almaty.Lng = 43.2, 76.9
	for name, r := range map[string]entity.MapReport{"kind": nonsense, "no address": empty, "almaty": almaty} {
		if submit(r) != mapreport.Invalid {
			t.Errorf("%s accepted", name)
		}
	}
	demolished := point()
	demolished.Kind, demolished.Comment, demolished.BuildingID = "demolished", "", ptr("../x")
	if submit(demolished) != mapreport.Accepted {
		t.Fatal("demolished refused")
	}
	var d entity.MapReport
	for _, r := range open() {
		if r.Kind == "demolished" {
			d = r
		}
	}
	if d.BuildingID != nil {
		t.Fatalf("an invalid building id was kept: %v", *d.BuildingID)
	}
	fixed, _ := uc.Resolve(ctx, d.ID, true, ptr(" исправлено в OSM "))
	if fixed == nil || fixed.Status != "fixed" || *fixed.Resolution != "исправлено в OSM" {
		t.Fatalf("resolve: %+v", fixed)
	}
	if again, _ := uc.Resolve(ctx, d.ID, false, nil); again != nil {
		t.Fatal("closed twice")
	}

	withContact := point()
	withContact.Kind, withContact.Comment, withContact.Contact, withContact.Lat = "other", "x", ptr(" @me\x07 "), 51.2
	submit(withContact)
	var o entity.MapReport
	for _, r := range open() {
		if r.Kind == "other" {
			o = r
		}
	}
	if o.Contact == nil || *o.Contact != "@me" {
		t.Fatalf("contact: %v", o.Contact)
	}
	if r, _ := uc.Resolve(ctx, o.ID, false, nil); r == nil || r.Contact != nil {
		t.Fatalf("the contact outlived the decision: %+v", r)
	}
}

func TestQueueIsBounded(t *testing.T) {
	ctx := context.Background()
	repo := &usecasetest.Reports{}
	for i := 0; i < mapreport.QueueLimit; i++ {
		r := point()
		r.Lat = 51.0 + float64(i)*0.0003
		r.BuildingID = nil
		_, _ = repo.Create(ctx, r)
	}
	r := point()
	r.Kind, r.Comment = "other", "ещё"
	if out, _, _ := mapreport.New(repo).Submit(ctx, r); out != mapreport.QueueFull {
		t.Fatalf("full queue: %v", out)
	}
}
