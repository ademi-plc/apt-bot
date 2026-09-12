package telegram

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

type fakeSender struct{ messages []*bot.SendMessageParams }

func (s *fakeSender) SendMessage(_ context.Context, p *bot.SendMessageParams) (*models.Message, error) {
	s.messages = append(s.messages, p)
	return &models.Message{}, nil
}

func TestStart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		userID   int64
		chatType models.ChatType
		want     string
	}{
		{"owner", 42, models.ChatTypePrivate, "Панель владельца пока в разработке"},
		{"guest with owner chat ID", 99, models.ChatTypePrivate, "Используйте персональную ссылку бронирования"},
		{"group ignored", 42, models.ChatTypeGroup, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &fakeSender{}
			h := handler{ownerID: 42, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			h.start(context.Background(), sender, &models.Update{Message: &models.Message{
				From: &models.User{ID: tc.userID}, Chat: models.Chat{ID: 42, Type: tc.chatType},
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
