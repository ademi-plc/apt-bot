package service

import (
	"apt-bot/internal/domain"
	"apt-bot/internal/storage/sqlite"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func adminAct(t *testing.T, s *ApartmentAdmin, input string) ApartmentView {
	t.Helper()
	v, handled, err := s.Handle(t.Context(), ownerID, input)
	if err != nil || !handled {
		t.Fatal("admin operation failed", err)
	}
	return v
}
func TestApartmentManagement(t *testing.T) {
	_, db, _ := fixture(t)
	store := sqlite.NewOwnerStore(db)
	s := NewApartmentAdmin(store, ownerID, false)
	for _, input := range []string{"🏠 Квартиры", "/apt 1", "/apt_edit 1 code", "secret", "/faq 1 add", "/apt_confirm forged"} {
		if _, _, err := s.Handle(t.Context(), 99, input); !errors.Is(err, domain.ErrForbidden) {
			t.Fatal("guest accepted")
		}
	}
	adminAct(t, s, "/apt_edit 1 code")
	v := adminAct(t, s, "unique-sensitive-code")
	all, _ := store.ApartmentSettings(t.Context())
	if all[0].LockboxCode == "unique-sensitive-code" {
		t.Fatal("changed before confirmation")
	}
	if strings.Contains(fmt.Sprintf("%+v", v), "unique-sensitive-code") {
		t.Fatal("secret in view")
	}
	s = NewApartmentAdmin(store, ownerID, false)
	recovered := adminAct(t, s, "/start")
	if recovered.Nonce != v.Nonce {
		t.Fatal("confirmation lost on restart")
	}
	adminAct(t, s, "/apt_confirm "+v.Nonce)
	all, _ = store.ApartmentSettings(t.Context())
	if all[0].LockboxCode != "unique-sensitive-code" {
		t.Fatal("not saved")
	}
	if _, _, err := s.Handle(t.Context(), ownerID, "/apt_confirm "+v.Nonce); !errors.Is(err, domain.ErrState) {
		t.Fatal("confirmation repeated")
	}
	adminAct(t, s, "/apt_edit 1 timezone")
	if _, _, err := s.Handle(t.Context(), ownerID, "not-a-zone"); !errors.Is(err, domain.ErrChoice) {
		t.Fatal("bad timezone accepted")
	}
	adminAct(t, s, "/apt_edit 1 password")
	v = adminAct(t, s, "draft-password")
	o := NewOwner(store, ownerID)
	act(t, o, "/cancel")
	if _, _, err := s.Handle(t.Context(), ownerID, "/apt_confirm "+v.Nonce); !errors.Is(err, domain.ErrState) {
		t.Fatal("cancelled change applied")
	}
}
func TestFAQCRUDAndApartmentScope(t *testing.T) {
	_, db, _ := fixture(t)
	store := sqlite.NewOwnerStore(db)
	s := NewApartmentAdmin(store, ownerID, false)
	adminAct(t, s, "/faq 1 add")
	adminAct(t, s, "Where?")
	v := adminAct(t, s, "Here.")
	adminAct(t, s, "/apt_confirm "+v.Nonce)
	items, err := store.ManagedFAQs(t.Context(), 1)
	if err != nil || len(items) != 1 || items[0].Question != "Where?" || items[0].Answer != "Here." {
		t.Fatal("FAQ insert failed", err)
	}
	id := items[0].ID
	for _, action := range []string{"edit", "delete"} {
		if _, _, err := s.Handle(t.Context(), ownerID, fmt.Sprintf("/faq 2 %s %d", action, id)); !errors.Is(err, domain.ErrNotFound) {
			t.Fatal("cross apartment FAQ accepted")
		}
	}
	adminAct(t, s, fmt.Sprintf("/faq 1 edit %d", id))
	adminAct(t, s, "When?")
	v = adminAct(t, s, "Now.")
	adminAct(t, s, "/apt_confirm "+v.Nonce)
	items, _ = store.ManagedFAQs(t.Context(), 1)
	if items[0].Question != "When?" || items[0].Answer != "Now." {
		t.Fatal("edit failed")
	}
	v = adminAct(t, s, fmt.Sprintf("/faq 1 delete %d", id))
	items, _ = store.ManagedFAQs(t.Context(), 1)
	if len(items) != 1 {
		t.Fatal("deleted without confirm")
	}
	adminAct(t, s, "/apt_confirm "+v.Nonce)
	items, _ = store.ManagedFAQs(t.Context(), 1)
	if len(items) != 0 {
		t.Fatal("delete failed")
	}
}
func TestProductionApartmentValidation(t *testing.T) {
	_, db, _ := fixture(t)
	store := sqlite.NewOwnerStore(db)
	if err := ValidateApartments(t.Context(), store, false); err != nil {
		t.Fatal(err)
	}
	if err := ValidateApartments(t.Context(), store, true); err == nil {
		t.Fatal("production accepted seeds")
	}
	if _, err := db.Exec(`UPDATE apartments SET address='Street 4',check_in_instructions='Open door',lockbox_code='9147',wifi_ssid='Home',wifi_password='long-password',house_rules='No smoking'`); err != nil {
		t.Fatal(err)
	}
	if err := ValidateApartments(t.Context(), store, true); err != nil {
		t.Fatal(err)
	}
	s := NewApartmentAdmin(store, ownerID, true)
	adminAct(t, s, "/apt_edit 1 code")
	if _, _, err := s.Handle(t.Context(), ownerID, "TEST-CODE"); !errors.Is(err, domain.ErrChoice) {
		t.Fatal("production edit accepted placeholder")
	}
	for _, field := range []string{"address", "code", "password", "instructions"} {
		if validApartmentValue(field, "TEST-ADDRESS", true) {
			t.Fatal("placeholder accepted")
		}
	}
	if _, err := db.Exec(`UPDATE apartments SET is_active=0`); err != nil {
		t.Fatal(err)
	}
	if err := ValidateApartments(t.Context(), store, true); err == nil {
		t.Fatal("no active apartments accepted")
	}
}
func TestInactiveKeepsExistingBookingAndBlocksStorageBypass(t *testing.T) {
	o, db, _ := fixture(t)
	store := sqlite.NewOwnerStore(db)
	standard(t, o)
	created := act(t, o, "Создать").Booking
	draft(t, o, "Квартира 1 [1]", "21.09.2026 14:00", "23.09.2026 12:00", "6500", "Без ограничения")
	d, err := store.Session(t.Context(), ownerID)
	if err != nil {
		t.Fatal(err)
	}
	s := NewApartmentAdmin(store, ownerID, false)
	// Deactivate via the real admin confirmation, then restore the stale booking draft to exercise storage validation.
	adminAct(t, s, "/apt_edit 1 active")
	v := adminAct(t, s, "0")
	adminAct(t, s, "/apt_confirm "+v.Nonce)
	if err := store.SaveSession(t.Context(), *d); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(t.Context(), *d, o.now().Unix(), strings.Repeat("b", 64)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("storage bypass succeeded", err)
	}
	b, err := store.Booking(t.Context(), created.ID)
	if err != nil || b.Status != domain.PendingPayment {
		t.Fatal("existing booking broken")
	}
	if _, err := o.Handle(t.Context(), ownerID, "Создать"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("service bypass succeeded")
	}
}

func TestApartmentNavigationDiscardsSecretDraft(t *testing.T) {
	_, db, _ := fixture(t)
	store := sqlite.NewOwnerStore(db)
	s := NewApartmentAdmin(store, ownerID, false)
	adminAct(t, s, "/apt_edit 1 code")
	v := adminAct(t, s, "draft-code")
	if _, handled, err := s.Handle(t.Context(), ownerID, "Бронирования"); err != nil || handled {
		t.Fatal("navigation failed")
	}
	if _, _, err := s.Handle(t.Context(), ownerID, "/apt_confirm "+v.Nonce); !errors.Is(err, domain.ErrState) {
		t.Fatal("old draft survived navigation")
	}
}
