package telegram

import (
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"apt-bot/internal/payment/mock"
	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
	"github.com/go-telegram/bot/models"
)

func TestTelegramMockPayment(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "payment.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	store := sqlite.NewOwnerStore(db)
	h := handler{ownerID: 42, username: "test_bot", owner: service.NewOwner(store, 42), guest: service.NewGuest(store, 42), payments: service.NewPayments(store, mock.Provider{}, 42), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var view service.View
	for _, input := range []string{"Создать бронь", "Квартира 1 [1]", "18.09.2099 14:00", "20.09.2099 12:00", "6500", "1 час", "Создать"} {
		view, err = h.owner.Handle(t.Context(), 42, input)
		if err != nil {
			t.Fatal("booking failed")
		}
	}
	sender := &fakeSender{}
	h.respond(t.Context(), sender, 99, 99, "/start "+view.InviteToken)
	last := sender.messages[len(sender.messages)-1]
	markup, ok := last.ReplyMarkup.(*models.InlineKeyboardMarkup)
	if !ok || markup.InlineKeyboard[0][0].Text != "Оплатить" {
		t.Fatal("missing pay button")
	}
	callback := markup.InlineKeyboard[0][0].CallbackData
	h.respond(t.Context(), sender, 99, 99, callback)
	h.respond(t.Context(), sender, 99, 99, callback)
	if !strings.Contains(sender.messages[len(sender.messages)-1].Text, "Ожидается подтверждение владельцем") {
		t.Fatal("missing mock message")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM payments").Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate payment")
	}
	h.respond(t.Context(), sender, 42, 42, "/booking 1")
	markup = sender.messages[len(sender.messages)-1].ReplyMarkup.(*models.InlineKeyboardMarkup)
	confirm := ""
	for _, row := range markup.InlineKeyboard {
		for _, button := range row {
			if button.Text == "Подтвердить тестовую оплату" {
				confirm = button.CallbackData
			}
		}
	}
	if confirm == "" {
		t.Fatal("missing confirmation button")
	}
	h.respond(t.Context(), sender, 99, 99, confirm)
	var status string
	if err := db.QueryRow("SELECT status FROM bookings WHERE id=1").Scan(&status); err != nil || status != "pending_payment" {
		t.Fatal("guest confirmed")
	}
	before := len(sender.messages)
	h.respond(t.Context(), sender, 42, 42, confirm)
	if len(sender.messages) != before+2 {
		t.Fatal("guest and owner should be notified")
	}
	guestMessage := sender.messages[before]
	if guestMessage.ChatID != int64(99) || !strings.Contains(guestMessage.Text, "✅ Оплата подтверждена") || !strings.Contains(guestMessage.Text, "Статус: Оплачено") || !strings.Contains(guestMessage.Text, "Инструкции по заселению станут доступны позднее.") {
		t.Fatal("wrong guest confirmation")
	}
	if guestMessage.ReplyMarkup != nil {
		t.Fatal("paid notification has payment button")
	}
	for _, secret := range []string{"Тестовый адрес", "TEST-CODE", "TEST-WIFI", "TEST-PASSWORD", "Тестовая инструкция"} {
		if strings.Contains(guestMessage.Text, secret) {
			t.Fatal("secret leaked")
		}
	}
	before = len(sender.messages)
	h.respond(t.Context(), sender, 42, 42, confirm)
	if len(sender.messages) != before+1 {
		t.Fatal("replay duplicated guest notification")
	}
	// Paid access must not expire when the former payment deadline passes.
	if _, err := db.Exec("UPDATE bookings SET payment_expires_at=1"); err != nil {
		t.Fatal(err)
	}
	h.respond(t.Context(), sender, 99, 99, "/start")
	last = sender.messages[len(sender.messages)-1]
	if !strings.Contains(last.Text, "Статус: Оплачено") || last.ReplyMarkup != nil {
		t.Fatal("paid /start shows wrong status or pay button")
	}
	h.respond(t.Context(), sender, 42, 42, "/booking 1")
	last = sender.messages[len(sender.messages)-1]
	if !strings.Contains(last.Text, "Статус: Оплачено") {
		t.Fatal("owner status not updated")
	}
	if _, ok := last.ReplyMarkup.(*models.InlineKeyboardMarkup); ok {
		t.Fatal("confirmation button remains on paid card")
	}
}
