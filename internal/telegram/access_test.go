package telegram

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

type failedStaySender struct{}

func (failedStaySender) SendMessage(_ context.Context, p *bot.SendMessageParams) (*models.Message, error) {
	return nil, errors.New(p.Text)
}

func TestTimedStayTelegram(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "stay.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	openAt := time.Date(2026, 9, 20, 9, 0, 0, 0, time.UTC)
	checkout := openAt.Add(26 * time.Hour)
	_, err = db.Exec(`INSERT INTO bookings(apartment_id,guest_telegram_id,guest_chat_id,check_in_at,check_out_at,amount_cents,currency,status,paid_at,access_available_at)
 VALUES(1,99,99,?,?,650000,'RUB','paid',?,?)`, openAt.Add(2*time.Hour).Unix(), checkout.Unix(), openAt.Add(-time.Hour).Unix(), openAt.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO apartment_faq(apartment_id,question,answer) VALUES(1,'Тестовый вопрос','Ответ своей квартиры'),(2,'Другой вопрос','Ответ чужой квартиры')"); err != nil {
		t.Fatal(err)
	}
	now := openAt.Add(-time.Second)
	var logs bytes.Buffer
	h := handler{ownerID: 42, guest: service.NewGuest(sqlite.NewOwnerStore(db), 42, service.AccessOptions{BeforeCheckin: 2 * time.Hour, Now: func() time.Time { return now }}), logger: slog.New(slog.NewTextHandler(&logs, nil))}
	sender := &fakeSender{}
	send := func(user int64, input string) *bot.SendMessageParams {
		t.Helper()
		h.respond(t.Context(), sender, user, user, input)
		return sender.messages[len(sender.messages)-1]
	}
	before := send(99, "/start")
	if !strings.Contains(before.Text, "Статус: Оплачено") || !strings.Contains(before.Text, "Данные для заселения станут доступны:\n20.09.2026 12:00") || before.ReplyMarkup != nil {
		t.Fatal("incorrect pre-access card")
	}
	for _, section := range []string{"address", "checkin", "wifi", "rules", "faq"} {
		if r := send(99, "/stay 1 "+section); !strings.Contains(r.Text, "недоступны") || r.ReplyMarkup != nil {
			t.Fatal("premature secret response")
		}
	}
	now = openAt
	opened := send(99, "/start")
	menu, ok := opened.ReplyMarkup.(*models.InlineKeyboardMarkup)
	if !ok || len(menu.InlineKeyboard) != 5 {
		t.Fatal("missing stay menu")
	}
	expected := []string{"Тестовый адрес 1", "TEST-CODE", "TEST-PASSWORD", "Тестовые правила", "Ответ своей квартиры"}
	for i, row := range menu.InlineKeyboard {
		data := row[0].CallbackData
		if r := send(99, data); !strings.Contains(r.Text, expected[i]) || strings.Contains(r.Text, "Ответ чужой квартиры") {
			t.Fatal("incorrect apartment details")
		}
		if r := send(100, data); !strings.Contains(r.Text, "недоступны") {
			t.Fatal("foreign guest received details")
		}
		if r := send(99, strings.Replace(data, "/stay 1 ", "/stay 2 ", 1)); !strings.Contains(r.Text, "недоступны") {
			t.Fatal("forged booking ID accepted")
		}
	}
	// Even errors that contain the outgoing message must not expose it in logs.
	h.respond(t.Context(), failedStaySender{}, 99, 99, "/stay 1 checkin")
	if logs.Len() == 0 {
		t.Fatal("expected delivery error log")
	}
	for _, secret := range append(expected, "Тестовая инструкция") {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("secret leaked into logs")
		}
	}
	now = checkout
	for _, row := range menu.InlineKeyboard {
		if r := send(99, row[0].CallbackData); !strings.Contains(r.Text, "недоступны") || r.ReplyMarkup != nil {
			t.Fatal("old button grants access after checkout")
		}
	}
	var status string
	if err := db.QueryRow("SELECT status FROM bookings WHERE id=1").Scan(&status); err != nil || status != "access_available" {
		t.Fatal("unexpected checkout transition")
	}
}
