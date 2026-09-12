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
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

func TestInspectionTelegramFlow(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "inspection.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC)
	if _, err := db.Exec(`INSERT INTO bookings(apartment_id,guest_telegram_id,guest_chat_id,check_in_at,check_out_at,amount_cents,currency,status) VALUES(1,99,99,?,?,650000,'RUB','awaiting_inspection')`, now.Add(-48*time.Hour).Unix(), now.Add(-24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	policy := service.AccessOptions{ReviewRequestDelay: 30 * time.Second, Now: func() time.Time { return now }}
	h := handler{ownerID: 42, owner: service.NewOwner(sqlite.NewOwnerStore(db), 42, policy), guest: service.NewGuest(sqlite.NewOwnerStore(db), 42, policy), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	sender := &fakeSender{}
	send := func(user int64, input string) *bot.SendMessageParams {
		h.respond(t.Context(), sender, user, user, input)
		return sender.messages[len(sender.messages)-1]
	}
	list := send(42, "Ожидают проверки")
	menu := list.ReplyMarkup.(*models.InlineKeyboardMarkup)
	if len(menu.InlineKeyboard[0]) != 2 {
		t.Fatal("inspection action missing from list")
	}
	card := send(42, "/booking 1")
	menu = card.ReplyMarkup.(*models.InlineKeyboardMarkup)
	prompt := send(42, menu.InlineKeyboard[0][0].CallbackData)
	if !strings.Contains(prompt.Text, "Подтвердить проверку квартиры?") {
		t.Fatal("confirmation not shown")
	}
	menu = prompt.ReplyMarkup.(*models.InlineKeyboardMarkup)
	confirm := menu.InlineKeyboard[0][0].CallbackData
	send(99, confirm)
	var status string
	if err := db.QueryRow("SELECT status FROM bookings").Scan(&status); err != nil || status != "awaiting_inspection" {
		t.Fatal("guest completed booking")
	}
	done := send(42, confirm)
	if !strings.Contains(done.Text, "Бронь #1 завершена") {
		t.Fatal("missing completion response")
	}
	if !strings.Contains(send(42, "Ожидают проверки").Text, "нет") {
		t.Fatal("completed remains in inspection list")
	}
	card = send(42, "/booking 1")
	if !strings.Contains(card.Text, "Завершена") {
		t.Fatal("owner status incorrect")
	}
	if _, ok := card.ReplyMarkup.(*models.InlineKeyboardMarkup); ok {
		t.Fatal("inspection button remains")
	}
	guest := send(99, "/start")
	if !strings.Contains(guest.Text, "Статус: Завершено") || !strings.Contains(guest.Text, "Спасибо, что выбрали нас!") || guest.ReplyMarkup != nil {
		t.Fatal("completed guest card incorrect")
	}
	notifier := jobNotifier{sender: sender}
	if err := notifier.Notify(t.Context(), domain.JobNotification{Type: domain.ReviewRequestJob, ChatID: 99}); err != nil {
		t.Fatal(err)
	}
	review := sender.messages[len(sender.messages)-1]
	if !strings.Contains(review.Text, "💗 Спасибо за проживание!") || !strings.Contains(review.Text, "Авито") || review.ReplyMarkup != nil {
		t.Fatal("invalid review message")
	}
}
