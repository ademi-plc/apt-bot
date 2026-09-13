package telegram

import (
	"apt-bot/internal/domain"
	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

type sensitiveFailure struct{ panics bool }

func (s sensitiveFailure) SendMessage(context.Context, *bot.SendMessageParams) (*models.Message, error) {
	if s.panics {
		panic("private-address lockbox-password invite-token bot-token")
	}
	return nil, errors.New("private-address lockbox-password invite-token bot-token")
}
func TestApartmentUIAndSafeFailures(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	store := sqlite.NewOwnerStore(db)
	var logs bytes.Buffer
	h := handler{ownerID: 42, owner: service.NewOwner(store, 42), apartments: service.NewApartmentAdmin(store, 42, false), logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	sender := &fakeSender{}
	for _, input := range []string{"/start", "🏠 Квартиры", "/apt 1", "/apt_edit 1 password", "private-address lockbox-password invite-token bot-token"} {
		h.respond(t.Context(), sender, 42, 42, input)
	}
	for _, m := range sender.messages {
		if strings.Contains(fmt.Sprintf("%+v %+v", m.Text, m.ReplyMarkup), "lockbox-password") {
			t.Fatal("secret echoed")
		}
	}
	last := sender.messages[len(sender.messages)-1]
	markup, ok := last.ReplyMarkup.(*models.InlineKeyboardMarkup)
	if !ok {
		t.Fatal("confirmation missing")
	}
	confirm := markup.InlineKeyboard[0][0].CallbackData
	h.respond(t.Context(), sender, 99, 99, confirm)
	var password string
	if err := db.QueryRow("SELECT wifi_password FROM apartments WHERE id=1").Scan(&password); err != nil || password != "TEST-PASSWORD" {
		t.Fatal("guest edited password")
	}
	h.respond(t.Context(), sender, 42, 42, confirm)
	for _, panics := range []bool{false, true} {
		h.respond(t.Context(), sensitiveFailure{panics}, 42, 42, "/apt 1")
	}
	for _, secret := range []string{"private-address", "lockbox-password", "invite-token", "bot-token"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("secret logged")
		}
	}
	if !strings.Contains(logs.String(), "panic recovered") || !strings.Contains(logs.String(), "telegram reply failed") {
		t.Fatal("missing error diagnostics")
	}
	h.respond(t.Context(), sender, 42, 42, "/start") // Handler remains usable after panic.
}
func TestFAQManagementPageIsBounded(t *testing.T) {
	// Even long stored questions produce short management button labels.
	v := service.ApartmentView{Kind: "faq", ID: 1}
	for i := 0; i < 10; i++ {
		v.FAQs = append(v.FAQs, domain.ManagedFAQ{ID: int64(i + 1), Question: strings.Repeat("Question", 100)})
	}
	_, markup := renderApartment(v)
	if len(markup.(*models.InlineKeyboardMarkup).InlineKeyboard) > 25 {
		t.Fatal("unbounded FAQ page")
	}
}

func TestGuestLargeFAQIsSplit(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "faq.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO bookings(apartment_id,guest_telegram_id,guest_chat_id,check_in_at,check_out_at,amount_cents,currency,status,access_available_at) VALUES(1,99,99,2000,3000,100,'RUB','access_available',1900)`); err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("🔑", 5000)
	if _, err := db.Exec(`INSERT INTO apartment_faq(apartment_id,question,answer) VALUES(1,'Question',?)`, want); err != nil {
		t.Fatal(err)
	}
	h := handler{ownerID: 42, guest: service.NewGuest(sqlite.NewOwnerStore(db), 42, service.AccessOptions{Now: func() time.Time { return time.Unix(2100, 0) }}), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	sender := &fakeSender{}
	h.respond(t.Context(), sender, 99, 99, "/stay 1 faq")
	var joined strings.Builder
	for i, m := range sender.messages {
		if len(utf16.Encode([]rune(m.Text))) > 4096 {
			t.Fatal("message too large")
		}
		if i < len(sender.messages)-1 && m.ReplyMarkup != nil {
			t.Fatal("premature markup")
		}
		joined.WriteString(m.Text)
	}
	if len(sender.messages) < 3 || !strings.Contains(joined.String(), want) {
		t.Fatal("FAQ truncated")
	}
}
