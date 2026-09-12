package telegram

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

type fakeSender struct{ messages []*bot.SendMessageParams }

func (s *fakeSender) SendMessage(_ context.Context, p *bot.SendMessageParams) (*models.Message, error) {
	s.messages = append(s.messages, p)
	return &models.Message{}, nil
}

func TestOwnerTelegramFlowAndGuestCommands(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "telegram.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	h := handler{ownerID: 42, owner: service.NewOwner(sqlite.NewOwnerStore(db), 42), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	sender := &fakeSender{}
	for _, input := range []string{"Создать бронь", "/booking 1", "/cancel_booking 1", "Создать", "/cancel"} {
		h.respond(t.Context(), sender, 99, 99, input)
		if sender.messages[len(sender.messages)-1].Text != "Используйте персональную ссылку бронирования" {
			t.Fatal("guest received owner response")
		}
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM dialog_sessions").Scan(&n); err != nil || n != 0 {
		t.Fatal("guest created session", err)
	}
	for _, input := range []string{"/start", "Создать бронь", "Квартира 4 [4]", "18.09.2099 14:00", "20.09.2099 12:00", "6500", "1 час", "Создать"} {
		h.respond(t.Context(), sender, 42, 42, input)
	}
	last := sender.messages[len(sender.messages)-1]
	if !strings.Contains(last.Text, "✅ Бронь создана") || !strings.Contains(last.Text, "6500 ₽") {
		t.Fatalf("creation response: %s", last.Text)
	}
	h.respond(t.Context(), sender, 42, 42, "Бронирования")
	last = sender.messages[len(sender.messages)-1]
	markup, ok := last.ReplyMarkup.(*models.InlineKeyboardMarkup)
	if !ok || len(markup.InlineKeyboard) == 0 {
		t.Fatal("missing booking button")
	}
	h.respond(t.Context(), sender, 42, 42, markup.InlineKeyboard[0][0].CallbackData)
	last = sender.messages[len(sender.messages)-1]
	markup, ok = last.ReplyMarkup.(*models.InlineKeyboardMarkup)
	if !ok || markup.InlineKeyboard[0][0].Text != "Отменить бронь" {
		t.Fatal("missing cancel button")
	}
	h.respond(t.Context(), sender, 42, 42, markup.InlineKeyboard[0][0].CallbackData)
	h.respond(t.Context(), sender, 42, 42, "Да, отменить бронь")
	if !strings.Contains(sender.messages[len(sender.messages)-1].Text, "Статус: Отменена") {
		t.Fatal("cancellation failed")
	}
	h.respond(t.Context(), sender, 42, 42, "Создать бронь")
	h.respond(t.Context(), sender, 42, 42, "/cancel")
	if err := db.QueryRow("SELECT count(*) FROM dialog_sessions").Scan(&n); err != nil || n != 0 {
		t.Fatal("/cancel did not remove session", err)
	}
}

func TestStart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		userID   int64
		chatType models.ChatType
		want     string
	}{
		{"owner", 42, models.ChatTypePrivate, "Панель владельца"},
		{"guest with owner chat ID", 99, models.ChatTypePrivate, "Используйте персональную ссылку бронирования"},
		{"group ignored", 42, models.ChatTypeGroup, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &fakeSender{}
			db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "test.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := sqlite.Migrate(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			h := handler{ownerID: 42, owner: service.NewOwner(sqlite.NewOwnerStore(db), 42), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			h.start(context.Background(), sender, &models.Update{Message: &models.Message{
				Text: "/start", From: &models.User{ID: tc.userID}, Chat: models.Chat{ID: 42, Type: tc.chatType},
			}})
			if tc.want == "" {
				if len(sender.messages) != 0 {
					t.Fatal("unexpected reply")
				}
				return
			}
			if len(sender.messages) != 1 || sender.messages[0].Text != tc.want || sender.messages[0].ChatID != int64(42) {
				t.Fatalf("unexpected reply: %+v", sender.messages)
			}
		})
	}
}
