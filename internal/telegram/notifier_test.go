package telegram

import (
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
	"github.com/go-telegram/bot/models"
)

func TestJobMessages(t *testing.T) {
	sender := &fakeSender{}
	n := jobNotifier{sender: sender}
	b := domain.Booking{ID: 1, Apartment: domain.Apartment{Name: "Квартира 1", Timezone: "Europe/Moscow"}, CheckIn: time.Date(2026, 9, 20, 9, 0, 0, 0, time.UTC).Unix(), CheckOut: time.Date(2026, 9, 21, 9, 0, 0, 0, time.UTC).Unix()}
	for _, kind := range []domain.JobType{domain.AccessOpenJob, domain.CheckoutReminderJob, domain.CheckoutReachedJob} {
		if err := n.Notify(t.Context(), domain.JobNotification{Type: kind, Booking: b, ChatID: 99}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(sender.messages[0].Text, "Данные для заселения доступны") {
		t.Fatal("access text missing")
	}
	if menu, ok := sender.messages[0].ReplyMarkup.(*models.InlineKeyboardMarkup); !ok || len(menu.InlineKeyboard) != 5 {
		t.Fatal("access menu missing")
	}
	if !strings.Contains(sender.messages[1].Text, "21.09.2026 12:00") {
		t.Fatal("incorrect reminder timezone")
	}
	menu, ok := sender.messages[2].ReplyMarkup.(*models.InlineKeyboardMarkup)
	if !ok || menu.InlineKeyboard[0][0].Text != "✅ Квартира проверена" {
		t.Fatal("inspection entry missing")
	}
}
func TestGuestStartAfterCheckout(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "ended.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC)
	if _, err := db.Exec(`INSERT INTO bookings(apartment_id,guest_telegram_id,guest_chat_id,check_in_at,check_out_at,amount_cents,currency,status) VALUES(1,99,99,?,?,650000,'RUB','awaiting_inspection')`, now.Add(-time.Hour).Unix(), now.Unix()); err != nil {
		t.Fatal(err)
	}
	h := handler{ownerID: 42, guest: service.NewGuest(sqlite.NewOwnerStore(db), 42, service.AccessOptions{BeforeCheckin: 2 * time.Hour, Now: func() time.Time { return now }}), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	sender := &fakeSender{}
	h.respond(t.Context(), sender, 99, 99, "/start")
	r := sender.messages[0]
	if !strings.Contains(r.Text, "Проживание завершено") || !strings.Contains(r.Text, "Ожидает проверки") || r.ReplyMarkup != nil {
		t.Fatal("wrong ended-stay card")
	}
	h.respond(t.Context(), sender, 100, 100, "/start")
	if strings.Contains(sender.messages[1].Text, "Квартира 1") {
		t.Fatal("ended stay leaked")
	}
}
