package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"apt-bot/internal/domain"
)

// Raw invitations are never passed to storage or included in errors.
func newInvite() (string, string, error) {
	var bytes [32]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", "", errors.New("cannot generate invitation")
	}
	token := base64.RawURLEncoding.EncodeToString(bytes[:])
	return token, inviteHash(token), nil
}
func inviteHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func validInvite(token string) bool {
	if len(token) != 43 {
		return false
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(data) == 32 && base64.RawURLEncoding.EncodeToString(data) == token
}

type GuestStorage interface {
	BindGuest(context.Context, string, int64, int64, int64) (domain.Booking, error)
	AccessBooking(context.Context, int64, int64, int64, int64) (domain.Booking, error)
	StayDetails(context.Context, int64, int64, int64, int64, domain.AccessSection) (domain.StayDetails, error)
}
type Guest struct {
	store        GuestStorage
	now          func() time.Time
	ownerID      int64
	accessBefore time.Duration
}

func NewGuest(store GuestStorage, ownerID int64, options ...AccessOptions) *Guest {
	policy := accessOptions(options)
	return &Guest{store: store, now: policy.Now, ownerID: ownerID, accessBefore: policy.BeforeCheckin}
}
func (g *Guest) Bind(ctx context.Context, user, chat int64, token string) (domain.Booking, error) {
	if user <= 0 || chat != user || user == g.ownerID || !validInvite(token) {
		return domain.Booking{}, domain.ErrInvite
	}
	now := g.now().Unix()
	b, err := g.store.BindGuest(ctx, inviteHash(token), user, chat, now)
	if err != nil {
		return domain.Booking{}, err
	}
	return g.store.AccessBooking(ctx, user, b.ID, now, int64(g.accessBefore/time.Second))
}

// id=0 selects the account's current booking. A supplied ID is always scoped to user.
func (g *Guest) Booking(ctx context.Context, user, id int64) (domain.Booking, error) {
	if user <= 0 || id < 0 || user == g.ownerID {
		return domain.Booking{}, domain.ErrGuestAccess
	}
	return g.store.AccessBooking(ctx, user, id, g.now().Unix(), int64(g.accessBefore/time.Second))
}

func (g *Guest) Details(ctx context.Context, user, id int64, section domain.AccessSection) (domain.StayDetails, error) {
	if user <= 0 || id <= 0 || user == g.ownerID {
		return domain.StayDetails{}, domain.ErrGuestAccess
	}
	switch section {
	case domain.AddressSection, domain.CheckinSection, domain.WiFiSection, domain.RulesSection, domain.FAQSection:
	default:
		return domain.StayDetails{}, domain.ErrGuestAccess
	}
	return g.store.StayDetails(ctx, user, id, g.now().Unix(), int64(g.accessBefore/time.Second), section)
}
