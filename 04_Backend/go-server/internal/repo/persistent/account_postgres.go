package persistent

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/pkg/textx"
)

// AccountRepo implements the account ports on PostgreSQL with the Kotlin statements.
type AccountRepo struct {
	Pool *pgxpool.Pool
	Q    *dbq.Queries
	Now  func() time.Time
}

func NewAccountRepo(pool *pgxpool.Pool) *AccountRepo {
	return &AccountRepo{Pool: pool, Q: dbq.New(pool), Now: time.Now}
}

var (
	_ usecase.UserRepo         = (*AccountRepo)(nil)
	_ usecase.RefreshTokenRepo = refreshTokens{}
	_ usecase.OrganizerRepo    = organizers{}
	_ usecase.SubscriptionRepo = subscriptions{}
	_ usecase.NotificationRepo = notifications{}
	_ usecase.RatingRepo       = ratings{}
	_ usecase.AttendanceRepo   = attendance{}
	_ usecase.BusinessStatus   = businessStatus{}
)

// Views of the same repository for each port (the ports share method names such as ByID).
func (r *AccountRepo) RefreshTokens() usecase.RefreshTokenRepo { return refreshTokens{r} }
func (r *AccountRepo) Organizers() usecase.OrganizerRepo       { return organizers{r} }
func (r *AccountRepo) Subscriptions() usecase.SubscriptionRepo { return subscriptions{r} }
func (r *AccountRepo) Notifications() usecase.NotificationRepo { return notifications{r} }
func (r *AccountRepo) Ratings() usecase.RatingRepo             { return ratings{r} }
func (r *AccountRepo) Attendance() usecase.AttendanceRepo      { return attendance{r} }
func (r *AccountRepo) Business() usecase.BusinessStatus        { return businessStatus{r} }

func csv(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func userFrom(u dbq.User) entity.User {
	return entity.User{ID: u.ID, Email: u.Email, Name: u.Name, PasswordHash: u.PasswordHash, Username: u.Username,
		Bio: u.Bio, City: u.City, AvatarURL: u.AvatarUrl, Interests: csv(u.Interests)}
}

func usersFrom(rows []dbq.User) []entity.User {
	out := make([]entity.User, len(rows))
	for i, u := range rows {
		out[i] = userFrom(u)
	}
	return out
}

// ---------- users ----------

// ByEmail: like Kotlin's List.singleOrNull, two accounts with one email find nobody.
func (r *AccountRepo) ByEmail(ctx context.Context, email string) (*entity.User, error) {
	rows, err := r.Q.UserByEmail(ctx, email)
	if err != nil || len(rows) != 1 {
		return nil, err
	}
	u := userFrom(rows[0])
	return &u, nil
}

func (r *AccountRepo) ByID(ctx context.Context, id string) (*entity.User, error) {
	row, err := r.Q.UserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u := userFrom(row)
	return &u, nil
}

func (r *AccountRepo) ByIDs(ctx context.Context, ids []string) ([]entity.User, error) {
	if len(ids) == 0 {
		return []entity.User{}, nil
	}
	rows, err := r.Q.UsersByIDs(ctx, ids)
	return usersFrom(rows), err
}

func (r *AccountRepo) Create(ctx context.Context, email, name, passwordHash string) (entity.User, error) {
	id := uuid.NewString()
	local, _, _ := strings.Cut(email, "@")
	username := textx.Take16(local, 64)
	err := r.Q.CreateUser(ctx, dbq.CreateUserParams{ID: id, Email: email, Name: name, PasswordHash: passwordHash, Username: username})
	return entity.User{ID: id, Email: email, Name: name, PasswordHash: passwordHash, Username: username, Interests: []string{}}, err
}

func (r *AccountRepo) SearchByName(ctx context.Context, q string, limit int) ([]entity.User, error) {
	rows, err := r.Q.SearchUsers(ctx, dbq.SearchUsersParams{Pattern: "%" + strings.ToLower(q) + "%", Lim: int32(limit)})
	return usersFrom(rows), err
}

func (r *AccountRepo) UpdateProfile(ctx context.Context, id string, name, bio *string) (*entity.User, error) {
	n, err := r.Q.UpdateUserProfile(ctx, dbq.UpdateUserProfileParams{ID: id, Name: name, Bio: bio})
	if err != nil || n == 0 {
		return nil, err
	}
	return r.ByID(ctx, id)
}

func (r *AccountRepo) SaveInterests(ctx context.Context, id string, interests []string) (bool, error) {
	trimmed := make([]string, len(interests))
	for i, s := range interests {
		trimmed[i] = strings.TrimSpace(s)
	}
	n, err := r.Q.SaveInterests(ctx, dbq.SaveInterestsParams{ID: id, Interests: textx.Take16(strings.Join(trimmed, ","), 2000)})
	return n > 0, err
}

// ---------- refresh tokens ----------

type refreshTokens struct{ r *AccountRepo }

func (t refreshTokens) Save(ctx context.Context, hash, userID string, expiresAtMs int64) error {
	return t.r.Q.SaveRefreshToken(ctx, dbq.SaveRefreshTokenParams{TokenHash: hash, UserID: userID, ExpiresAtMs: expiresAtMs})
}

func (t refreshTokens) Find(ctx context.Context, hash string) (*entity.RefreshToken, error) {
	row, err := t.r.Q.FindRefreshToken(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &entity.RefreshToken{Hash: row.TokenHash, UserID: row.UserID, ExpiresAtMs: row.ExpiresAtMs, Revoked: row.Revoked}, nil
}

func (t refreshTokens) Revoke(ctx context.Context, hash string) error {
	return t.r.Q.RevokeRefreshToken(ctx, hash)
}

// ---------- organizers and subscriptions ----------

type organizers struct{ r *AccountRepo }

func organizerFrom(o dbq.Organizer, events int) entity.Organizer {
	return entity.Organizer{ID: o.ID, Name: o.Name, Bio: o.Bio, AvatarURL: o.AvatarUrl, IsVerified: o.IsVerified,
		EventsCount: events, Subscribers: int(o.Subscribers)}
}

func (o organizers) ByID(ctx context.Context, id string) (*entity.Organizer, error) {
	row, err := o.r.Q.OrganizerByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	n, err := o.r.Q.CountOrganizerEvents(ctx, &id)
	if err != nil {
		return nil, err
	}
	org := organizerFrom(row, int(n))
	return &org, nil
}

func (o organizers) SearchByName(ctx context.Context, q string, limit int) ([]entity.Organizer, error) {
	rows, err := o.r.Q.SearchOrganizers(ctx, dbq.SearchOrganizersParams{Name: "%" + strings.ToLower(q) + "%", Limit: int32(limit)})
	out := make([]entity.Organizer, len(rows))
	for i, row := range rows {
		out[i] = organizerFrom(row, 0)
	}
	return out, err
}

type subscriptions struct{ r *AccountRepo }

func (s subscriptions) Subscribe(ctx context.Context, userID, organizerID string) (bool, error) {
	created := false
	err := pgx.BeginFunc(ctx, s.r.Pool, func(tx pgx.Tx) error {
		q := s.r.Q.WithTx(tx)
		n, err := q.Subscribe(ctx, dbq.SubscribeParams{UserID: userID, OrganizerID: organizerID, CreatedAtMs: s.r.Now().UnixMilli()})
		if err != nil || n == 0 {
			return err
		}
		created = true
		return q.SyncSubscriberCount(ctx, organizerID)
	})
	return created, err
}

func (s subscriptions) Unsubscribe(ctx context.Context, userID, organizerID string) error {
	return pgx.BeginFunc(ctx, s.r.Pool, func(tx pgx.Tx) error {
		q := s.r.Q.WithTx(tx)
		if err := q.Unsubscribe(ctx, dbq.UnsubscribeParams{UserID: userID, OrganizerID: organizerID}); err != nil {
			return err
		}
		return q.SyncSubscriberCount(ctx, organizerID)
	})
}

func (s subscriptions) OrganizersOf(ctx context.Context, userID string) ([]entity.Organizer, error) {
	rows, err := s.r.Q.SubscribedOrganizers(ctx, userID)
	out := make([]entity.Organizer, len(rows))
	for i, row := range rows {
		out[i] = organizerFrom(row, 0)
	}
	return out, err
}

func (s subscriptions) CountFor(ctx context.Context, userID string) (int, error) {
	n, err := s.r.Q.CountSubscriptions(ctx, userID)
	return int(n), err
}

func (s subscriptions) OrganizerIDsOf(ctx context.Context, userID string) ([]string, error) {
	return s.r.Q.SubscribedOrganizerIDs(ctx, userID)
}

func (s subscriptions) RequestsFor(ctx context.Context, userID string) ([]entity.SubscriptionRequest, error) {
	rows, err := s.r.Q.SubscriptionRequestsFor(ctx, userID)
	out := make([]entity.SubscriptionRequest, len(rows))
	for i, row := range rows {
		out[i] = entity.SubscriptionRequest{ID: row.ID, FromUserID: row.FromUserID, FromName: row.FromName, CreatedAtMs: row.CreatedAtMs}
	}
	return out, err
}

func (s subscriptions) RespondRequest(ctx context.Context, id, targetUserID string, approve bool) (bool, error) {
	status := "rejected"
	if approve {
		status = "approved"
	}
	n, err := s.r.Q.RespondSubscriptionRequest(ctx, dbq.RespondSubscriptionRequestParams{ID: id, TargetUserID: targetUserID, Status: status})
	return n > 0, err
}

// ---------- notifications ----------

type notifications struct{ r *AccountRepo }

func (n notifications) Add(ctx context.Context, userID, typ, text string) error {
	return n.r.Q.AddNotification(ctx, dbq.AddNotificationParams{ID: uuid.NewString(), UserID: userID, Type: typ, Text: text,
		CreatedAtMs: n.r.Now().UnixMilli()})
}

func (n notifications) ListFor(ctx context.Context, userID string, limit int) ([]entity.Notification, error) {
	rows, err := n.r.Q.NotificationsFor(ctx, dbq.NotificationsForParams{UserID: userID, Limit: int32(limit)})
	out := make([]entity.Notification, len(rows))
	for i, row := range rows {
		out[i] = entity.Notification{ID: row.ID, UserID: row.UserID, Type: row.Type, Text: row.Text, CreatedAtMs: row.CreatedAtMs, Read: row.Read}
	}
	return out, err
}

func (n notifications) MarkAllRead(ctx context.Context, userID string) error {
	return n.r.Q.MarkNotificationsRead(ctx, userID)
}

// ---------- ratings ----------

type ratings struct{ r *AccountRepo }

// avg2 is Exposed's avg(): the exact mean, rounded to two decimals half-to-even.
func avg2(values []int32) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum int64
	for _, v := range values {
		sum += int64(v)
	}
	x100 := new(big.Rat).SetFrac64(sum*100, int64(len(values)))
	q, rem := new(big.Int).QuoRem(x100.Num(), x100.Denom(), new(big.Int))
	twice := new(big.Int).Mul(rem, big.NewInt(2))
	switch twice.Cmp(x100.Denom()) {
	case 1:
		q.Add(q, big.NewInt(1))
	case 0:
		if q.Bit(0) == 1 {
			q.Add(q, big.NewInt(1))
		}
	}
	f, _ := new(big.Rat).SetFrac(q, big.NewInt(100)).Float64()
	return f
}

func (rt ratings) Rate(ctx context.Context, eventID, userID string, value int, review string, tags []string) (*entity.EventRating, error) {
	var out *entity.EventRating
	err := pgx.BeginFunc(ctx, rt.r.Pool, func(tx pgx.Tx) error {
		q := rt.r.Q.WithTx(tx)
		ok, err := q.EventExists(ctx, eventID)
		if err != nil || !ok {
			return err
		}
		now := rt.r.Now().UnixMilli()
		clean := []string{}
		for _, t := range tags {
			if t = strings.TrimSpace(t); t != "" && len(clean) < 10 {
				clean = append(clean, t)
			}
		}
		csvTags := strings.Join(clean, ",")
		n, err := q.UpdateRating(ctx, dbq.UpdateRatingParams{EventID: eventID, UserID: userID, Value: int32(value), Review: review, Tags: csvTags, CreatedAtMs: now})
		if err != nil {
			return err
		}
		id := uuid.NewString()
		if n == 0 {
			err = q.InsertRating(ctx, dbq.InsertRatingParams{ID: id, EventID: eventID, UserID: userID, Value: int32(value), Review: review, Tags: csvTags, CreatedAtMs: now})
		} else {
			id, err = q.RatingID(ctx, dbq.RatingIDParams{EventID: eventID, UserID: userID})
		}
		if err != nil {
			return err
		}
		values, err := q.RatingValues(ctx, eventID)
		if err != nil {
			return err
		}
		if err := q.SetRatingCache(ctx, dbq.SetRatingCacheParams{ID: eventID, RatingAvg: avg2(values), RatingCount: int32(len(values))}); err != nil {
			return err
		}
		author := ""
		if u, err := q.UserByID(ctx, userID); err == nil {
			author = u.Name
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		out = &entity.EventRating{ID: id, EventID: eventID, UserID: userID, AuthorName: author, Value: value, Review: review, Tags: clean, CreatedAtMs: now}
		return nil
	})
	return out, err
}

func (rt ratings) ByEvent(ctx context.Context, eventID string, limit int) ([]entity.EventRating, error) {
	rows, err := rt.r.Q.RatingsByEvent(ctx, dbq.RatingsByEventParams{EventID: eventID, Limit: int32(limit)})
	out := make([]entity.EventRating, len(rows))
	for i, row := range rows {
		out[i] = entity.EventRating{ID: row.ID, EventID: row.EventID, UserID: row.UserID, AuthorName: row.AuthorName,
			Value: int(row.Value), Review: row.Review, Tags: csv(row.Tags), CreatedAtMs: row.CreatedAtMs}
	}
	return out, err
}

// ---------- attendance ----------

type attendance struct{ r *AccountRepo }

func (a attendance) Set(ctx context.Context, userID, eventID, typ string) error {
	return pgx.BeginFunc(ctx, a.r.Pool, func(tx pgx.Tx) error {
		q := a.r.Q.WithTx(tx)
		n, err := q.SetAttendanceType(ctx, dbq.SetAttendanceTypeParams{UserID: userID, EventID: eventID, Type: typ})
		if err != nil || n > 0 {
			return err
		}
		return q.InsertAttendance(ctx, dbq.InsertAttendanceParams{UserID: userID, EventID: eventID, Type: typ})
	})
}

func (a attendance) Remove(ctx context.Context, userID, eventID string) error {
	return a.r.Q.RemoveAttendance(ctx, dbq.RemoveAttendanceParams{UserID: userID, EventID: eventID})
}

func (a attendance) Get(ctx context.Context, userID, eventID string) (*entity.Attendance, error) {
	row, err := a.r.Q.GetAttendance(ctx, dbq.GetAttendanceParams{UserID: userID, EventID: eventID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &entity.Attendance{UserID: row.UserID, EventID: row.EventID, Type: row.Type}, nil
}

func (a attendance) CountGoing(ctx context.Context, eventID string) (int64, error) {
	n, err := a.r.Q.CountGoing(ctx, eventID)
	if err != nil {
		return 0, err
	}
	return int64(n), a.r.Q.SetGoingCount(ctx, dbq.SetGoingCountParams{ID: eventID, GoingCount: n})
}

func (a attendance) EventIDsOf(ctx context.Context, userID, typ string) ([]string, error) {
	return a.r.Q.AttendanceEventIDs(ctx, dbq.AttendanceEventIDsParams{UserID: userID, Type: typ})
}

func (a attendance) UserIDsOf(ctx context.Context, eventID, typ string) ([]string, error) {
	return a.r.Q.AttendanceUserIDs(ctx, dbq.AttendanceUserIDsParams{EventID: eventID, Type: typ})
}

// ---------- business ----------

type businessStatus struct{ r *AccountRepo }

func (b businessStatus) StatusOf(ctx context.Context, userID string) (string, error) {
	s, err := b.r.Q.BusinessStatusByUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return s, err
}
