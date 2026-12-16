package persistent

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

var (
	_ usecase.BusinessRepo = businessRepo{}
	_ usecase.QuestRepo    = questRepo{}
	_ usecase.XPRepo       = xpRepo{}
)

func (r *AccountRepo) BusinessAccounts() usecase.BusinessRepo { return businessRepo{r} }
func (r *AccountRepo) Quests() usecase.QuestRepo              { return questRepo{r} }
func (r *AccountRepo) XP() usecase.XPRepo                     { return xpRepo{r} }

type businessRepo struct{ r *AccountRepo }

func businessFrom(b dbq.BusinessAccount, docs []dbq.BusinessDocument) entity.Business {
	out := entity.Business{ID: b.ID, UserID: b.UserID, BIN: b.Bin, LegalName: b.LegalName, BrandName: b.BrandName, Category: b.Category,
		Phone: b.Phone, Social: b.Social, Status: b.Status, RejectReason: b.RejectReason, LogoURL: b.LogoUrl, PinColor: b.PinColor,
		AnimationID: b.AnimationID, Documents: []entity.BusinessDocument{}}
	for _, d := range docs {
		out.Documents = append(out.Documents, entity.BusinessDocument{ID: d.ID, Kind: d.Kind, FileURL: d.FileUrl})
	}
	return out
}

func (s businessRepo) ListByStatus(ctx context.Context, status string) ([]entity.Business, error) {
	rows, err := s.r.Q.BusinessesByStatus(ctx, status)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Business, 0, len(rows))
	for _, b := range rows {
		docs, err := s.r.Q.BusinessDocs(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, businessFrom(b, docs))
	}
	return out, nil
}

func (s businessRepo) ByUser(ctx context.Context, userID string) (*entity.Business, error) {
	b, err := s.r.Q.BusinessByUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := businessFrom(b, nil)
	return &out, nil
}

// Apply answers what Kotlin answered: the submitted fields with the defaults of a fresh application
// (logo, colour and animation are not re-read, even when a re-filed row keeps them).
func (s businessRepo) Apply(ctx context.Context, b entity.Business) (entity.Business, error) {
	out := entity.NewBusiness()
	out.UserID, out.BIN, out.LegalName, out.BrandName, out.Category, out.Phone, out.Social =
		b.UserID, b.BIN, b.LegalName, b.BrandName, b.Category, b.Phone, b.Social
	err := pgx.BeginFunc(ctx, s.r.Pool, func(tx pgx.Tx) error {
		q := s.r.Q.WithTx(tx)
		cur, err := q.BusinessByUser(ctx, b.UserID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			out.ID = uuid.NewString()
			err = q.InsertBusiness(ctx, dbq.InsertBusinessParams{ID: out.ID, UserID: b.UserID, Bin: b.BIN, LegalName: b.LegalName,
				BrandName: b.BrandName, Category: b.Category, Phone: b.Phone, Social: b.Social})
		case err == nil:
			out.ID = cur.ID
			if err = q.ReapplyBusiness(ctx, dbq.ReapplyBusinessParams{ID: cur.ID, Bin: b.BIN, LegalName: b.LegalName,
				BrandName: b.BrandName, Category: b.Category, Phone: b.Phone, Social: b.Social}); err == nil {
				err = q.DeleteBusinessDocs(ctx, cur.ID)
			}
		}
		if err != nil {
			return err
		}
		out.Documents = []entity.BusinessDocument{}
		for _, d := range b.Documents {
			doc := entity.BusinessDocument{ID: uuid.NewString(), Kind: d.Kind, FileURL: d.FileURL}
			if err := q.InsertBusinessDoc(ctx, dbq.InsertBusinessDocParams{ID: doc.ID, BusinessID: out.ID, Kind: d.Kind, FileUrl: d.FileURL}); err != nil {
				return err
			}
			out.Documents = append(out.Documents, doc)
		}
		return nil
	})
	return out, err
}

func (s businessRepo) Review(ctx context.Context, id string, approved bool, reason *string) (*entity.Business, error) {
	status := "rejected"
	if approved {
		status, reason = "approved", nil
	}
	n, err := s.r.Q.ReviewBusiness(ctx, dbq.ReviewBusinessParams{ID: id, Status: status, RejectReason: reason})
	if err != nil || n == 0 {
		return nil, err
	}
	b, err := s.r.Q.BusinessByID(ctx, id)
	if err != nil {
		return nil, err
	}
	out := businessFrom(b, nil)
	return &out, nil
}

func (s businessRepo) UpdatePin(ctx context.Context, userID string, logoURL, pinColor, animationID *string) (*entity.Business, error) {
	b, err := s.r.Q.BusinessByUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.r.Q.UpdateBusinessPin(ctx, dbq.UpdateBusinessPinParams{ID: b.ID, LogoUrl: logoURL, PinColor: pinColor, AnimationID: animationID}); err != nil {
		return nil, err
	}
	return s.ByUser(ctx, userID)
}

func animFrom(a dbq.PinAnimation) entity.PinAnimation {
	return entity.PinAnimation{ID: a.ID, Category: a.Category, Name: a.Name, LottieKey: a.LottieKey}
}

func (s businessRepo) Animations(ctx context.Context, category string) ([]entity.PinAnimation, error) {
	rows, err := s.r.Q.AnimationsByCategory(ctx, category)
	out := make([]entity.PinAnimation, len(rows))
	for i, a := range rows {
		out[i] = animFrom(a)
	}
	return out, err
}

func (s businessRepo) Animation(ctx context.Context, id string) (*entity.PinAnimation, error) {
	a, err := s.r.Q.AnimationByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := animFrom(a)
	return &out, nil
}

func (s businessRepo) AddAnimation(ctx context.Context, category, name, lottieKey string) (entity.PinAnimation, error) {
	a := entity.PinAnimation{ID: uuid.NewString(), Category: category, Name: name, LottieKey: lottieKey}
	return a, s.r.Q.AddAnimation(ctx, dbq.AddAnimationParams{ID: a.ID, Category: category, Name: name, LottieKey: lottieKey})
}

// ---------- quests ----------

type questRepo struct{ r *AccountRepo }

func (s questRepo) Create(ctx context.Context, q entity.Quest) (entity.Quest, error) {
	id := uuid.NewString()
	err := pgx.BeginFunc(ctx, s.r.Pool, func(tx pgx.Tx) error {
		dq := s.r.Q.WithTx(tx)
		if err := dq.InsertQuest(ctx, dbq.InsertQuestParams{ID: id, BusinessID: q.BusinessID, Title: q.Title, Emoji: q.Emoji,
			OrderedChain: q.OrderedChain, StartsAt: q.StartsAt, EndsAt: q.EndsAt, PrizeTitle: q.PrizeTitle,
			PrizeCount: int32p(q.PrizeCount), ParticipantLimit: int32p(q.ParticipantLimit)}); err != nil {
			return err
		}
		for i, p := range q.Points {
			if err := dq.InsertQuestPoint(ctx, dbq.InsertQuestPointParams{ID: uuid.NewString(), QuestID: id, Ord: int32(i + 1),
				Lat: p.Lat, Lng: p.Lng, PlaceName: p.PlaceName, Condition: p.Condition}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return entity.Quest{}, err
	}
	out, err := s.ByID(ctx, id, "")
	if err != nil {
		return entity.Quest{}, err
	}
	return *out, nil
}

func (s questRepo) runOf(ctx context.Context, q *dbq.Queries, r dbq.QuestRun) (entity.QuestRun, error) {
	ids, err := q.CheckedPoints(ctx, r.ID)
	checked := map[string]bool{}
	for _, id := range ids {
		checked[id] = true
	}
	return entity.QuestRun{ID: r.ID, QuestID: r.QuestID, UserID: r.UserID, Finished: r.FinishedAtMs != nil, PrizeQR: r.PrizeQr,
		Checked: checked}, err
}

func (s questRepo) ByID(ctx context.Context, id, viewerID string) (*entity.Quest, error) {
	row, err := s.r.Q.QuestByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	q := entity.Quest{ID: row.ID, BusinessID: row.BusinessID, BusinessBrand: row.Brand, Title: row.Title, Emoji: row.Emoji,
		OrderedChain: row.OrderedChain, StartsAt: row.StartsAt, EndsAt: row.EndsAt, PrizeTitle: row.PrizeTitle,
		PrizeCount: intp(row.PrizeCount), ParticipantLimit: intp(row.ParticipantLimit), Status: row.Status, FinishersCount: row.Finishers}
	if viewerID != "" {
		r, err := s.r.Q.QuestRunOf(ctx, dbq.QuestRunOfParams{QuestID: id, UserID: viewerID})
		switch {
		case err == nil:
			run, err := s.runOf(ctx, s.r.Q, r)
			if err != nil {
				return nil, err
			}
			q.MyRun = &run
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, err
		}
	}
	points, err := s.r.Q.QuestPoints(ctx, id)
	if err != nil {
		return nil, err
	}
	q.Points = make([]entity.QuestPoint, len(points))
	for i, p := range points {
		q.Points[i] = entity.QuestPoint{ID: p.ID, Ord: int(p.Ord), Lat: p.Lat, Lng: p.Lng, PlaceName: p.PlaceName, Condition: p.Condition,
			CheckedByMe: q.MyRun != nil && q.MyRun.Checked[p.ID]}
	}
	return &q, nil
}

func (s questRepo) ListByStatus(ctx context.Context, status string) ([]entity.Quest, error) {
	ids, err := s.r.Q.QuestIDsByStatus(ctx, status)
	if err != nil {
		return nil, err
	}
	return s.byIDs(ctx, ids, "")
}

func (s questRepo) byIDs(ctx context.Context, ids []string, viewerID string) ([]entity.Quest, error) {
	out := []entity.Quest{}
	for _, id := range ids {
		q, err := s.ByID(ctx, id, viewerID)
		if err != nil {
			return nil, err
		}
		if q != nil {
			out = append(out, *q)
		}
	}
	return out, nil
}

func (s questRepo) Nearby(ctx context.Context, bbox *entity.Bbox, viewerID string) ([]entity.Quest, error) {
	var ids []string
	var err error
	if bbox == nil {
		ids, err = s.r.Q.ActiveQuestIDs(ctx)
	} else {
		ids, err = s.r.Q.ActiveQuestIDsInBox(ctx, dbq.ActiveQuestIDsInBoxParams{SwLat: bbox.SwLat, NeLat: bbox.NeLat, SwLng: bbox.SwLng, NeLng: bbox.NeLng})
	}
	if err != nil {
		return nil, err
	}
	return s.byIDs(ctx, ids, viewerID)
}

// Join is idempotent: two first check-ins at once share one run.
func (s questRepo) Join(ctx context.Context, questID, userID string) (entity.QuestRun, error) {
	if _, err := s.r.Q.InsertQuestRun(ctx, dbq.InsertQuestRunParams{ID: uuid.NewString(), QuestID: questID, UserID: userID,
		StartedAtMs: s.r.Now().UnixMilli()}); err != nil {
		return entity.QuestRun{}, err
	}
	r, err := s.r.Q.QuestRunOf(ctx, dbq.QuestRunOfParams{QuestID: questID, UserID: userID})
	if err != nil {
		return entity.QuestRun{}, err
	}
	return s.runOf(ctx, s.r.Q, r)
}

func (s questRepo) Checkin(ctx context.Context, runID, pointID, proof string, mediaURL *string) (entity.QuestRun, bool, error) {
	var out entity.QuestRun
	fresh := false
	err := pgx.BeginFunc(ctx, s.r.Pool, func(tx pgx.Tx) error {
		q := s.r.Q.WithTx(tx)
		now := s.r.Now().UnixMilli()
		n, err := q.InsertQuestCheckin(ctx, dbq.InsertQuestCheckinParams{RunID: runID, PointID: pointID, ProofType: proof,
			MediaUrl: mediaURL, CreatedAtMs: now})
		if err != nil {
			return err
		}
		fresh = n > 0
		run, err := q.QuestRunByID(ctx, runID)
		if err != nil {
			return err
		}
		total, err := q.CountQuestPoints(ctx, run.QuestID)
		if err != nil {
			return err
		}
		checked, err := q.CheckedPoints(ctx, runID)
		if err != nil {
			return err
		}
		if int64(len(checked)) >= total && run.FinishedAtMs == nil {
			prize := strings.ReplaceAll(uuid.NewString(), "-", "")
			if err := q.FinishQuestRun(ctx, dbq.FinishQuestRunParams{ID: runID, FinishedAtMs: &now, PrizeQr: &prize}); err != nil {
				return err
			}
			if run, err = q.QuestRunByID(ctx, runID); err != nil {
				return err
			}
		}
		out, err = s.runOf(ctx, q, run)
		return err
	})
	return out, fresh, err
}

func (s questRepo) Review(ctx context.Context, id string, approved bool) (*entity.Quest, error) {
	status := "rejected"
	if approved {
		status = "active"
	}
	n, err := s.r.Q.ReviewQuest(ctx, dbq.ReviewQuestParams{ID: id, Status: status})
	if err != nil || n == 0 {
		return nil, err
	}
	return s.ByID(ctx, id, "")
}

type xpRepo struct{ r *AccountRepo }

func (x xpRepo) Add(ctx context.Context, userID, source string, sourceID *string, amount int) error {
	return x.r.Q.AddXP(ctx, dbq.AddXPParams{ID: uuid.NewString(), UserID: userID, Source: source, SourceID: sourceID, Amount: int32(amount)})
}
