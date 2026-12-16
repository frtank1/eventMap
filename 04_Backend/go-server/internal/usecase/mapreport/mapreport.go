// Package mapreport: «Неточность на карте» — sent without an account, closed by a moderator.
package mapreport

import (
	"context"
	"regexp"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

const QueueLimit = 1000

type Outcome int

const (
	Accepted Outcome = iota
	QueueFull
	Invalid
)

type UseCase struct{ Repo usecase.MapReportRepo }

func New(repo usecase.MapReportRepo) *UseCase { return &UseCase{Repo: repo} }

var (
	controlRe = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]`)
	releaseRe = textx.MustFull(`[a-zA-Z0-9._-]{1,64}`)
)

func clean(s string, max int) string {
	return textx.Take16(textx.Trim(controlRe.ReplaceAllString(s, "")), max)
}

// Submit accepts only a point in the pilot city, a kind and a short note.
func (u *UseCase) Submit(ctx context.Context, in entity.MapReport) (Outcome, string, error) {
	if !entity.MapReportKinds[in.Kind] {
		return Invalid, "Выберите, что не так", nil
	}
	if !finite(in.Lat) || !finite(in.Lng) || !entity.InPilotCity(in.Lat, in.Lng) {
		return Invalid, "Пока принимаем сообщения только по Астане", nil
	}
	if textx.Len16(in.Comment) > 1000 || (in.Contact != nil && textx.Len16(*in.Contact) > 200) {
		return Invalid, "Комментарий до 1000 символов, контакт до 200", nil
	}
	comment := clean(in.Comment, 1000)
	if (in.Kind == "other" || in.Kind == "wrong_address") && textx.IsBlank(comment) {
		if in.Kind == "other" {
			return Invalid, "Опишите, что не так", nil
		}
		return Invalid, "Напишите правильный адрес", nil
	}
	r := in
	if r.BuildingID != nil && !entity.ValidBuildingID(*r.BuildingID) {
		r.BuildingID = nil
	}
	r.PlaceTitle, r.ShownAddress, r.Comment = clean(in.PlaceTitle, 120), clean(in.ShownAddress, 202), comment
	r.Contact = nil
	if in.Contact != nil {
		if c := clean(*in.Contact, 200); c != "" {
			r.Contact = &c
		}
	}
	if !textx.Full(releaseRe, r.DataRelease) {
		r.DataRelease = ""
	}
	open, err := u.Repo.ByStatus(ctx, "open", QueueLimit+1)
	if err != nil {
		return Accepted, "", err
	}
	// The same problem at the same spot is one item for the moderator, however many people saw it.
	for _, o := range open {
		sameBuilding := o.BuildingID != nil && r.BuildingID != nil && *o.BuildingID == *r.BuildingID
		if o.Kind == r.Kind && (sameBuilding || entity.DistanceMeters(o.Lat, o.Lng, r.Lat, r.Lng) <= 15) {
			return Accepted, "", nil
		}
	}
	if len(open) >= QueueLimit {
		return QueueFull, "", nil
	}
	_, err = u.Repo.Create(ctx, r)
	return Accepted, "", err
}

func (u *UseCase) List(ctx context.Context, status string) ([]entity.MapReport, error) {
	return u.Repo.ByStatus(ctx, status, 200)
}

func (u *UseCase) Resolve(ctx context.Context, id string, fixed bool, note *string) (*entity.MapReport, error) {
	if t := textx.NonEmptyTrimmed(note); t != nil {
		v := textx.Take16(*t, 1000)
		note = &v
	} else {
		note = nil
	}
	return u.Repo.Resolve(ctx, id, fixed, note)
}

func finite(f float64) bool { return f == f && f-f == 0 }
