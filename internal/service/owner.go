package service

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"apt-bot/internal/domain"
)

type OwnerStorage interface {
	CompleteInspection(context.Context, int64, int64, int64, int64) (domain.Booking, error)
	Apartments(context.Context) ([]domain.Apartment, error)
	Session(context.Context, int64) (*domain.Session, error)
	SaveSession(context.Context, domain.Session) error
	DeleteSession(context.Context, int64) error
	Create(context.Context, domain.Session, int64, string) (domain.Booking, error)
	IssueInvite(context.Context, int64, string, int64) (domain.Booking, error)
	Inspections(context.Context, int) ([]domain.Booking, error)
	Bookings(context.Context, int) ([]domain.Booking, error)
	History(context.Context, int) ([]domain.Booking, error)
	Booking(context.Context, int64) (domain.Booking, error)
	CancelBooking(context.Context, int64, int64, int64) error
}
type Owner struct {
	store       OwnerStorage
	ownerID     int64
	now         func() time.Time
	reviewDelay time.Duration
}

func NewOwner(store OwnerStorage, ownerID int64, options ...AccessOptions) *Owner {
	policy := accessOptions(options)
	return &Owner{store: store, ownerID: ownerID, now: policy.Now, reviewDelay: policy.ReviewRequestDelay}
}

type View struct {
	Kind        string
	Session     *domain.Session
	Apartments  []domain.Apartment
	Booking     domain.Booking
	Bookings    []domain.Booking
	Offset      int
	InviteToken string
}

const DateLayout = "02.01.2006 15:04"

func ParseDate(text, zone string) (int64, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return 0, fmt.Errorf("load apartment timezone: %w", err)
	}
	t, err := time.ParseInLocation(DateLayout, text, loc)
	if err != nil || t.Format(DateLayout) != text {
		return 0, domain.ErrDate
	}
	return t.Unix(), nil
}
func ParseAmount(text string) (int64, error) {
	if text == "" || strings.IndexFunc(text, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, domain.ErrAmount
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n <= 0 || n > math.MaxInt64/100 {
		return 0, domain.ErrAmount
	}
	return n * 100, nil
}
func ApartmentChoice(a domain.Apartment) string { return fmt.Sprintf("%s [%d]", a.Name, a.ID) }
func (s *Owner) sessionView(ctx context.Context, d *domain.Session) (View, error) {
	apartments, err := s.store.Apartments(ctx)
	return View{Kind: "dialog", Session: d, Apartments: apartments}, err
}

// Handle is the owner application boundary. Even forged commands must pass authorization here.
func (s *Owner) Handle(ctx context.Context, user int64, input string) (View, error) {
	if user != s.ownerID {
		return View{}, domain.ErrForbidden
	}
	input = strings.TrimSpace(input)
	switch input {
	case "📅 Бронирования":
		input = "Бронирования"
	case "🧹 Ожидают проверки":
		input = "Ожидают проверки"
	}
	now := s.now().Unix()
	if input == "/cancel" || input == "Отмена" || input == "↩️ Отмена" {
		return View{Kind: "cancelled_dialog"}, s.store.DeleteSession(ctx, user)
	}
	if input == "Ожидают проверки" || strings.HasPrefix(input, "/inspections ") {
		offset := 0
		if input != "Ожидают проверки" {
			n, err := strconv.Atoi(strings.TrimPrefix(input, "/inspections "))
			if err != nil || n < 0 {
				return View{}, domain.ErrChoice
			}
			offset = n
		}
		items, err := s.store.Inspections(ctx, offset)
		return View{Kind: "inspections", Bookings: items, Offset: offset}, err
	}
	if strings.HasPrefix(input, "/inspect ") || strings.HasPrefix(input, "/confirm_inspection ") {
		parts := strings.Fields(input)
		if len(parts) != 2 {
			return View{}, domain.ErrChoice
		}
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id <= 0 {
			return View{}, domain.ErrChoice
		}
		if parts[0] == "/confirm_inspection" {
			b, err := s.store.CompleteInspection(ctx, user, id, now, int64(s.reviewDelay/time.Second))
			return View{Kind: "inspection_done", Booking: b}, err
		}
		b, err := s.store.Booking(ctx, id)
		if err != nil {
			return View{}, err
		}
		if b.Status == domain.Completed && b.InspectedAt != nil {
			return View{Kind: "inspection_done", Booking: b}, nil
		}
		if b.Status != domain.AwaitingInspection || b.CheckOut > now {
			return View{}, domain.ErrState
		}
		d := domain.Session{UserID: user, Step: "inspect", Draft: domain.Draft{BookingID: id}, ExpiresAt: now + 86400}
		if err := s.store.SaveSession(ctx, d); err != nil {
			return View{}, err
		}
		return View{Kind: "inspection_confirm", Booking: b}, nil
	}
	if input == "📚 История" || strings.HasPrefix(input, "/history ") {
		offset := 0
		if input != "📚 История" {
			n, err := strconv.Atoi(strings.TrimPrefix(input, "/history "))
			if err != nil || n < 0 {
				return View{}, domain.ErrChoice
			}
			offset = n
		}
		list, err := s.store.History(ctx, offset)
		return View{Kind: "history", Bookings: list, Offset: offset}, err
	}
	if input == "Бронирования" || strings.HasPrefix(input, "/bookings ") {
		offset := 0
		if input != "Бронирования" {
			n, err := strconv.Atoi(strings.TrimPrefix(input, "/bookings "))
			if err != nil || n < 0 {
				return View{}, domain.ErrChoice
			}
			offset = n
		}
		list, err := s.store.Bookings(ctx, offset)
		return View{Kind: "list", Bookings: list, Offset: offset}, err
	}
	if strings.HasPrefix(input, "/booking ") {
		id, err := strconv.ParseInt(strings.TrimPrefix(input, "/booking "), 10, 64)
		if err != nil || id <= 0 {
			return View{}, domain.ErrChoice
		}
		b, err := s.store.Booking(ctx, id)
		return View{Kind: "card", Booking: b}, err
	}
	if strings.HasPrefix(input, "/invite ") {
		id, err := strconv.ParseInt(strings.TrimPrefix(input, "/invite "), 10, 64)
		if err != nil || id <= 0 {
			return View{}, domain.ErrChoice
		}
		token, hash, err := newInvite()
		if err != nil {
			return View{}, err
		}
		b, err := s.store.IssueInvite(ctx, id, hash, now)
		if err != nil {
			return View{}, err
		}
		return View{Kind: "invite", Booking: b, InviteToken: token}, nil
	}
	if strings.HasPrefix(input, "/cancel_booking ") {
		id, err := strconv.ParseInt(strings.TrimPrefix(input, "/cancel_booking "), 10, 64)
		if err != nil || id <= 0 {
			return View{}, domain.ErrChoice
		}
		b, err := s.store.Booking(ctx, id)
		if err != nil {
			return View{}, err
		}
		if b.Status != domain.PendingPayment {
			return View{}, domain.ErrState
		}
		d := domain.Session{UserID: user, Step: "cancel_booking", Draft: domain.Draft{BookingID: id}, ExpiresAt: now + 86400}
		if err := s.store.SaveSession(ctx, d); err != nil {
			return View{}, err
		}
		return View{Kind: "cancel_booking", Booking: b}, nil
	}
	d, err := s.store.Session(ctx, user)
	if err != nil {
		return View{}, err
	}
	if d != nil && d.ExpiresAt <= now {
		if err := s.store.DeleteSession(ctx, user); err != nil {
			return View{}, err
		}
		d = nil
	}
	if input == "Создать бронь" {
		d = &domain.Session{UserID: user, Step: "apartment", ExpiresAt: now + 86400}
		if err := s.store.SaveSession(ctx, *d); err != nil {
			return View{}, err
		}
		return s.sessionView(ctx, d)
	}
	if input == "/start" {
		if d != nil {
			if d.Step == "inspect" {
				b, err := s.store.Booking(ctx, d.Draft.BookingID)
				return View{Kind: "inspection_confirm", Booking: b}, err
			}
			if d.Step == "cancel_booking" {
				b, err := s.store.Booking(ctx, d.Draft.BookingID)
				return View{Kind: "cancel_booking", Booking: b}, err
			}
			return s.sessionView(ctx, d)
		}
		return View{Kind: "menu"}, nil
	}
	if d == nil {
		return View{Kind: "menu"}, nil
	}
	if d.Step == "cancel_booking" {
		if input != "Да, отменить бронь" {
			return View{}, domain.ErrChoice
		}
		if err := s.store.CancelBooking(ctx, user, d.Draft.BookingID, now); err != nil {
			return View{}, err
		}
		b, err := s.store.Booking(ctx, d.Draft.BookingID)
		return View{Kind: "booking_cancelled", Booking: b}, err
	}
	apartments, err := s.store.Apartments(ctx)
	if err != nil {
		return View{}, err
	}
	var a domain.Apartment
	for _, item := range apartments {
		if item.ID == d.Draft.ApartmentID {
			a = item
		}
	}
	if d.Step != "apartment" && a.ID == 0 {
		return View{}, domain.ErrNotFound
	}
	switch d.Step {
	case "apartment":
		for _, item := range apartments {
			if input == ApartmentChoice(item) {
				a = item
			}
		}
		if a.ID == 0 {
			return View{}, domain.ErrChoice
		}
		d.Draft.ApartmentID = a.ID
		d.Step = "checkin"
	case "checkin":
		value, err := ParseDate(input, a.Timezone)
		if err != nil {
			return View{}, err
		}
		if value < now {
			return View{}, domain.ErrPast
		}
		d.Draft.CheckIn = value
		d.Step = "checkout"
	case "checkout":
		value, err := ParseDate(input, a.Timezone)
		if err != nil {
			return View{}, err
		}
		if value <= d.Draft.CheckIn {
			return View{}, domain.ErrOrder
		}
		d.Draft.CheckOut = value
		d.Step = "amount"
	case "amount":
		value, err := ParseAmount(input)
		if err != nil {
			return View{}, err
		}
		d.Draft.AmountCents = value
		d.Step = "payment"
	case "payment":
		minutes, ok := map[string]int64{"30 минут": 30, "1 час": 60, "3 часа": 180, "Без ограничения": 0}[input]
		if !ok {
			return View{}, domain.ErrChoice
		}
		d.Draft.PaymentMinutes = minutes
		d.Step = "confirm"
	case "confirm":
		if input != "Создать" {
			return View{}, domain.ErrChoice
		}
		if d.Draft.CheckIn < now {
			return View{}, domain.ErrPast
		}
		if d.Draft.CheckOut <= d.Draft.CheckIn {
			return View{}, domain.ErrOrder
		}
		if d.Draft.AmountCents <= 0 {
			return View{}, domain.ErrAmount
		}
		switch d.Draft.PaymentMinutes {
		case 0, 30, 60, 180:
		default:
			return View{}, domain.ErrChoice
		}
		token, hash, err := newInvite()
		if err != nil {
			return View{}, err
		}
		b, err := s.store.Create(ctx, *d, now, hash)
		if err != nil {
			return View{}, err
		}
		return View{Kind: "created", Booking: b, InviteToken: token}, nil
	default:
		return View{}, domain.ErrState
	}
	d.ExpiresAt = now + 86400
	if err := s.store.SaveSession(ctx, *d); err != nil {
		return View{}, err
	}
	return View{Kind: "dialog", Session: d, Apartments: apartments}, nil
}
