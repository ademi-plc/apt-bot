package service

import (
	"apt-bot/internal/domain"
	"context"
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type ApartmentStorage interface {
	ApartmentSettings(context.Context) ([]domain.ApartmentSettings, error)
	ManagedFAQs(context.Context, int64) ([]domain.ManagedFAQ, error)
	ApartmentSession(context.Context, int64) (*domain.ApartmentSession, error)
	SaveApartmentSession(context.Context, domain.ApartmentSession) error
	ApplyApartmentSession(context.Context, domain.ApartmentSession, int64) error
	DeleteSession(context.Context, int64) error
}
type ApartmentAdmin struct {
	store      ApartmentStorage
	ownerID    int64
	production bool
	now        func() time.Time
}

func NewApartmentAdmin(store ApartmentStorage, ownerID int64, production bool) *ApartmentAdmin {
	return &ApartmentAdmin{store, ownerID, production, time.Now}
}

// Views contain no stored secret values or secret drafts.
type ApartmentView struct {
	Kind, Field, Nonce string
	ID                 int64
	Offset             int
	More               bool
	Apartments         []domain.Apartment
	Active             []bool
	FAQs               []domain.ManagedFAQ
}

// ApartmentValidationError exposes only a fixed field identifier and numeric ID.
type ApartmentValidationError struct {
	ID    int64
	Field string
}

func (e *ApartmentValidationError) Error() string {
	return fmt.Sprintf("apartment %d: configure %s before production", e.ID, e.Field)
}
func placeholder(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "" || strings.Contains(s, "test") || strings.Contains(s, "тестов") || strings.Contains(s, "placeholder") || strings.Contains(s, "change-me")
}
func ValidateApartments(ctx context.Context, store ApartmentStorage, production bool) error {
	apartments, err := store.ApartmentSettings(ctx)
	if err != nil {
		return err
	}
	active := 0
	for _, a := range apartments {
		if a.Active {
			active++
		}
		if !production {
			continue
		}
		if _, err := time.LoadLocation(a.Timezone); err != nil {
			return &ApartmentValidationError{a.ID, "timezone"}
		}
		for field, value := range map[string]string{"name": a.Name, "address": a.Address, "instructions": a.Instructions, "code": a.LockboxCode, "ssid": a.SSID, "password": a.Password, "rules": a.Rules} {
			if placeholder(value) {
				return &ApartmentValidationError{a.ID, field}
			}
		}
	}
	if active == 0 {
		return fmt.Errorf("at least one active apartment is required")
	}
	return nil
}
func validApartmentValue(field, value string, production bool) bool {
	limit := 1500
	if field == "name" {
		limit = 80
	}
	if field == "timezone" {
		limit = 100
	}
	if value == "" || utf8.RuneCountInString(value) > limit || strings.ContainsRune(value, 0) {
		return false
	}
	if field == "active" {
		return value == "0" || value == "1"
	}
	if field == "timezone" {
		_, err := time.LoadLocation(value)
		return err == nil
	}
	return !production || !placeholder(value)
}

// Handle returns handled=false for ordinary booking commands. Authorization precedes all reads.
func (s *ApartmentAdmin) Handle(ctx context.Context, user int64, input string) (ApartmentView, bool, error) {
	if user != s.ownerID {
		return ApartmentView{}, true, domain.ErrForbidden
	}
	input = strings.TrimSpace(input)
	now := s.now().Unix()
	d, err := s.store.ApartmentSession(ctx, user)
	if err != nil {
		return ApartmentView{}, true, err
	}
	if d != nil && d.ExpiresAt <= now {
		if err := s.store.DeleteSession(ctx, user); err != nil {
			return ApartmentView{}, true, err
		}
		d = nil
	}
	if input == "/cancel" || input == "Отмена" || input == "↩️ Отмена" {
		return ApartmentView{}, false, nil
	}
	if input == "🏠 Квартиры" || strings.HasPrefix(input, "/apt ") || strings.HasPrefix(input, "/apt_edit ") || strings.HasPrefix(input, "/faq ") {
		parts := strings.Fields(input)
		if input == "🏠 Квартиры" {
			if err := s.store.DeleteSession(ctx, user); err != nil {
				return ApartmentView{}, true, err
			}
			all, err := s.store.ApartmentSettings(ctx)
			v := ApartmentView{Kind: "list"}
			for _, a := range all {
				v.Apartments = append(v.Apartments, a.Apartment)
				v.Active = append(v.Active, a.Active)
			}
			return v, true, err
		}
		if len(parts) < 2 {
			return ApartmentView{}, true, domain.ErrChoice
		}
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id <= 0 {
			return ApartmentView{}, true, domain.ErrChoice
		}
		all, err := s.store.ApartmentSettings(ctx)
		if err != nil {
			return ApartmentView{}, true, err
		}
		var a *domain.ApartmentSettings
		for i := range all {
			if all[i].ID == id {
				a = &all[i]
				break
			}
		}
		if a == nil {
			return ApartmentView{}, true, domain.ErrNotFound
		}
		if parts[0] == "/apt" && len(parts) == 2 {
			if err := s.store.DeleteSession(ctx, user); err != nil {
				return ApartmentView{}, true, err
			}
			return ApartmentView{Kind: "card", ID: id, Apartments: []domain.Apartment{a.Apartment}, Active: []bool{a.Active}}, true, nil
		}
		d = &domain.ApartmentSession{UserID: user, ApartmentID: id, ExpiresAt: now + 1800, Step: "value", Nonce: rand.Text()}
		switch parts[0] {
		case "/apt_edit":
			if len(parts) != 3 {
				return ApartmentView{}, true, domain.ErrChoice
			}
			if _, ok := domain.ApartmentColumns[parts[2]]; !ok {
				return ApartmentView{}, true, domain.ErrChoice
			}
			d.Field = parts[2]
		case "/faq":
			items, err := s.store.ManagedFAQs(ctx, id)
			if err != nil {
				return ApartmentView{}, true, err
			}
			if len(parts) == 2 || (len(parts) == 4 && parts[2] == "page") {
				offset := 0
				if len(parts) == 4 {
					n, err := strconv.Atoi(parts[3])
					if err != nil || n < 0 || n > len(items) {
						return ApartmentView{}, true, domain.ErrChoice
					}
					offset = n
				}
				end := min(offset+10, len(items))
				more := end < len(items)
				items = items[offset:end]
				if err := s.store.DeleteSession(ctx, user); err != nil {
					return ApartmentView{}, true, err
				}
				// Questions are shown only individually; no answers leave this management boundary.
				for i := range items {
					items[i].Answer = ""
				}
				return ApartmentView{Kind: "faq", ID: id, FAQs: items, Offset: offset, More: more}, true, nil
			}
			if parts[2] == "add" && len(parts) == 3 {
				d.Field = "faq_add"
				d.Step = "question"
			} else {
				if len(parts) != 4 || (parts[2] != "edit" && parts[2] != "delete") {
					return ApartmentView{}, true, domain.ErrChoice
				}
				fid, err := strconv.ParseInt(parts[3], 10, 64)
				if err != nil {
					return ApartmentView{}, true, domain.ErrChoice
				}
				found := false
				for _, f := range items {
					if f.ID == fid {
						found = true
					}
				}
				if !found {
					return ApartmentView{}, true, domain.ErrNotFound
				}
				d.FAQID = fid
				d.Field = "faq_" + parts[2]
				d.Step = "question"
				if parts[2] == "delete" {
					d.Step = "confirm"
				}
			}
		default:
			return ApartmentView{}, true, domain.ErrChoice
		}
		if err := s.store.SaveApartmentSession(ctx, *d); err != nil {
			return ApartmentView{}, true, err
		}
		return adminPrompt(*d), true, nil
	}
	if strings.HasPrefix(input, "/apt_confirm ") {
		if d == nil || d.Step != "confirm" || input != "/apt_confirm "+d.Nonce {
			return ApartmentView{}, true, domain.ErrState
		}
		if d.Field != "faq_delete" && (!validApartmentValue(d.Field, d.Value, s.production) || (d.Question != "" && !validApartmentValue("question", d.Question, s.production))) {
			return ApartmentView{}, true, domain.ErrChoice
		}
		err := s.store.ApplyApartmentSession(ctx, *d, now)
		return ApartmentView{Kind: "saved", ID: d.ApartmentID}, true, err
	}
	// Activity buttons belong to one edit session; stale buttons cannot change another field.
	if strings.HasPrefix(input, "/apt_active ") {
		parts := strings.Fields(input)
		if len(parts) != 3 || d == nil || d.Step != "value" || d.Field != "active" || parts[1] != d.Nonce || (parts[2] != "0" && parts[2] != "1") {
			return ApartmentView{}, true, domain.ErrState
		}
		input = parts[2]
	}
	// Navigation out of the editor must not be persisted as a secret value.
	if input == "📅 Бронирования" || input == "🧹 Ожидают проверки" || input == "📚 История" || input == "Создать бронь" || input == "Бронирования" || input == "Ожидают проверки" || (strings.HasPrefix(input, "/") && input != "/start") {
		if d != nil {
			if err := s.store.DeleteSession(ctx, user); err != nil {
				return ApartmentView{}, true, err
			}
		}
		return ApartmentView{}, false, nil
	}
	if d == nil {
		return ApartmentView{}, false, nil
	}
	if input == "/start" {
		return adminPrompt(*d), true, nil
	}
	if d.Step == "confirm" {
		return ApartmentView{}, true, domain.ErrChoice
	}
	if !validApartmentValue(d.Field, input, s.production) {
		return ApartmentView{}, true, domain.ErrChoice
	}
	if d.Step == "question" {
		d.Question = input
		d.Step = "value"
	} else {
		d.Value = input
		d.Step = "confirm"
	}
	if err := s.store.SaveApartmentSession(ctx, *d); err != nil {
		return ApartmentView{}, true, err
	}
	return adminPrompt(*d), true, nil
}
func adminPrompt(d domain.ApartmentSession) ApartmentView {
	return ApartmentView{Kind: d.Step, ID: d.ApartmentID, Field: d.Field, Nonce: d.Nonce}
}
