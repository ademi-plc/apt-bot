package telegram

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"apt-bot/internal/config"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// Run checks the token and starts long polling until ctx is cancelled.
func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	b, err := bot.New(cfg.TelegramBotToken,
		bot.WithSkipGetMe(),
		bot.WithNotAsyncHandlers(),
		bot.WithAllowedUpdates(bot.AllowedUpdates{"message"}),
		bot.WithDefaultHandler(func(context.Context, *bot.Bot, *models.Update) {}),
		bot.WithErrorsHandler(func(err error) {
			if ctx.Err() == nil {
				// Library errors can contain request URLs with the bot token or payloads.
				logger.Error("telegram polling failed", "error_type", fmt.Sprintf("%T", err))
			}
		}),
	)
	if err != nil {
		return fmt.Errorf("cannot create telegram client")
	}
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	me, err := b.GetMe(initCtx)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("telegram initialization failed: check token and network connectivity")
	}
	h := handler{ownerID: cfg.OwnerTelegramID, logger: logger}
	b.RegisterHandlerMatchFunc(func(update *models.Update) bool {
		if update.Message == nil {
			return false
		}
		parts := strings.Fields(update.Message.Text)
		return len(parts) > 0 && (parts[0] == "/start" || parts[0] == "/start@"+me.Username)
	}, func(ctx context.Context, b *bot.Bot, update *models.Update) {
		h.start(ctx, b, update)
	})
	logger.Info("telegram long polling started")
	b.Start(ctx)
	return nil
}

type messageSender interface {
	SendMessage(context.Context, *bot.SendMessageParams) (*models.Message, error)
}

type handler struct {
	ownerID int64
	logger  *slog.Logger
}

func (h handler) start(ctx context.Context, sender messageSender, update *models.Update) {
	if update == nil || update.Message == nil || update.Message.From == nil || update.Message.Chat.Type != models.ChatTypePrivate {
		return
	}
	text := "Используйте персональную ссылку бронирования"
	if update.Message.From.ID == h.ownerID {
		text = "Панель владельца пока в разработке"
	}
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := sender.SendMessage(sendCtx, &bot.SendMessageParams{ChatID: update.Message.Chat.ID, Text: text}); err != nil && ctx.Err() == nil {
		h.logger.Error("telegram reply failed", "error_type", fmt.Sprintf("%T", err))
	}
}
