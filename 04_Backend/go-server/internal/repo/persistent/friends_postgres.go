package persistent

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/frtank1/eventmap/backend/internal/entity"
	"github.com/frtank1/eventmap/backend/internal/repo/persistent/dbq"
	"github.com/frtank1/eventmap/backend/internal/usecase"
)

var (
	_ usecase.FriendRepo     = friendRepo{}
	_ usecase.InvitationRepo = invitationRepo{}
)

func (r *AccountRepo) Friends() usecase.FriendRepo         { return friendRepo{r} }
func (r *AccountRepo) Invitations() usecase.InvitationRepo { return invitationRepo{r} }

type friendRepo struct{ r *AccountRepo }

func (f friendRepo) Request(ctx context.Context, fromID, toID string) (bool, error) {
	a, b := entity.FriendPair(fromID, toID)
	n, err := f.r.Q.RequestFriend(ctx, dbq.RequestFriendParams{UserA: a, UserB: b, RequestedBy: fromID})
	if missingRef(err) {
		return false, usecase.ErrNotFound
	}
	return n > 0, err
}

func (f friendRepo) Respond(ctx context.Context, userID, otherID string, accept bool) (bool, error) {
	a, b := entity.FriendPair(userID, otherID)
	if accept {
		n, err := f.r.Q.AcceptFriend(ctx, dbq.AcceptFriendParams{UserA: a, UserB: b, Responder: userID})
		return n > 0, err
	}
	n, err := f.r.Q.DeclineFriend(ctx, dbq.DeclineFriendParams{UserA: a, UserB: b, Responder: userID})
	return n > 0, err
}

// ListFor keeps the row order of the friendships table, as Kotlin did; names come from a second query.
func (f friendRepo) ListFor(ctx context.Context, userID string) ([]entity.Friend, error) {
	rows, err := f.r.Q.FriendshipsOf(ctx, userID)
	if err != nil {
		return nil, err
	}
	others := make([]string, len(rows))
	for i, r := range rows {
		others[i] = r.UserA
		if r.UserA == userID {
			others[i] = r.UserB
		}
	}
	names := map[string]string{}
	if len(others) > 0 {
		users, err := f.r.Q.UsersByIDs(ctx, others)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			names[u.ID] = u.Name
		}
	}
	out := make([]entity.Friend, len(rows))
	for i, r := range rows {
		status := "pending_in"
		switch {
		case r.Status == "accepted":
			status = "accepted"
		case r.RequestedBy == userID:
			status = "pending_out"
		}
		out[i] = entity.Friend{UserID: others[i], Name: names[others[i]], Status: status}
	}
	return out, nil
}

func (f friendRepo) AreFriends(ctx context.Context, x, y string) (bool, error) {
	a, b := entity.FriendPair(x, y)
	return f.r.Q.AreFriends(ctx, dbq.AreFriendsParams{UserA: a, UserB: b})
}

func (f friendRepo) Share(ctx context.Context, userID string, lat, lng float64) error {
	return f.r.Q.ShareLocation(ctx, dbq.ShareLocationParams{UserID: userID, Lat: lat, Lng: lng, UpdatedAtMs: f.r.Now().UnixMilli()})
}

func (f friendRepo) Stop(ctx context.Context, userID string) error {
	return f.r.Q.StopSharing(ctx, userID)
}

func (f friendRepo) Locations(ctx context.Context, userID string, maxAgeMs int64) ([]entity.FriendLocation, error) {
	list, err := f.ListFor(ctx, userID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, fr := range list {
		if fr.Status == "accepted" {
			ids = append(ids, fr.UserID)
		}
	}
	out := []entity.FriendLocation{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := f.r.Q.FriendLocations(ctx, dbq.FriendLocationsParams{Ids: ids, FreshAfter: f.r.Now().UnixMilli() - maxAgeMs})
	for _, l := range rows {
		out = append(out, entity.FriendLocation{UserID: l.UserID, Name: l.Name, Lat: l.Lat, Lng: l.Lng, UpdatedAtMs: l.UpdatedAtMs})
	}
	return out, err
}

type invitationRepo struct{ r *AccountRepo }

func (s invitationRepo) Create(ctx context.Context, eventID, templateID string, guests []string, token *string) (entity.Invitation, error) {
	id := uuid.NewString()
	err := pgx.BeginFunc(ctx, s.r.Pool, func(tx pgx.Tx) error {
		q := s.r.Q.WithTx(tx)
		if err := q.InsertInvitation(ctx, dbq.InsertInvitationParams{ID: id, EventID: eventID, TemplateID: templateID, LinkToken: token}); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, g := range guests {
			if seen[g] {
				continue
			}
			seen[g] = true
			if err := q.InsertInvitationGuest(ctx, dbq.InsertInvitationGuestParams{ID: uuid.NewString(), InvitationID: id, UserID: &g}); err != nil {
				return err
			}
		}
		return nil
	})
	if missingRef(err) {
		return entity.Invitation{}, usecase.ErrNotFound
	}
	if err != nil {
		return entity.Invitation{}, err
	}
	inv, err := s.ByID(ctx, id)
	if err != nil {
		return entity.Invitation{}, err
	}
	return *inv, nil
}

func (s invitationRepo) ByID(ctx context.Context, id string) (*entity.Invitation, error) {
	row, err := s.r.Q.InvitationByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	guests, err := s.r.Q.InvitationGuests(ctx, id)
	if err != nil {
		return nil, err
	}
	var userIDs []string
	for _, g := range guests {
		if g.UserID != nil {
			userIDs = append(userIDs, *g.UserID)
		}
	}
	names := map[string]string{}
	if len(userIDs) > 0 {
		users, err := s.r.Q.UsersByIDs(ctx, userIDs)
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			names[u.ID] = u.Name
		}
	}
	inv := entity.Invitation{ID: row.ID, EventID: row.EventID, EventTitle: row.EventTitle, TemplateID: row.TemplateID,
		LinkToken: row.LinkToken, Guests: make([]entity.InvitationGuest, len(guests))}
	for i, g := range guests {
		name, known := "", false
		if g.UserID != nil {
			name, known = names[*g.UserID]
		}
		if !known {
			name = "Гость"
			if g.GuestName != nil {
				name = *g.GuestName
			}
		}
		inv.Guests[i] = entity.InvitationGuest{ID: g.ID, UserID: g.UserID, Name: name, RSVP: g.Rsvp, PlusOne: int(g.PlusOne)}
	}
	return &inv, nil
}

// ByEvent: Kotlin's singleOrNull — two invitations of one event read as none.
func (s invitationRepo) ByEvent(ctx context.Context, eventID string) (*entity.Invitation, error) {
	ids, err := s.r.Q.InvitationIDsByEvent(ctx, eventID)
	if err != nil || len(ids) != 1 {
		return nil, err
	}
	return s.ByID(ctx, ids[0])
}

func (s invitationRepo) ByLinkToken(ctx context.Context, token string) (*entity.Invitation, error) {
	id, err := s.r.Q.InvitationIDByToken(ctx, &token)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.ByID(ctx, id)
}

func (s invitationRepo) RSVPByUser(ctx context.Context, invitationID, userID, answer string, plusOne int) (bool, error) {
	now := s.r.Now().UnixMilli()
	n, err := s.r.Q.RsvpByUser(ctx, dbq.RsvpByUserParams{InvitationID: invitationID, UserID: &userID, Rsvp: &answer,
		PlusOne: int32(plusOne), RespondedAtMs: &now})
	return n > 0, err
}

func (s invitationRepo) RSVPByLink(ctx context.Context, invitationID, guestName, answer string, plusOne int) error {
	now := s.r.Now().UnixMilli()
	return s.r.Q.InsertInvitationGuest(ctx, dbq.InsertInvitationGuestParams{ID: uuid.NewString(), InvitationID: invitationID,
		GuestName: &guestName, Rsvp: &answer, PlusOne: int32(plusOne), RespondedAtMs: &now})
}
