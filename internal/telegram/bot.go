package telegram

import (
	"apt-bot/internal/safelog"
	"apt-bot/internal/worker"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"apt-bot/internal/config"
	"apt-bot/internal/service"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// Run checks the token and starts long polling until ctx is cancelled.
func Run(ctx context.Context, cfg config.Config, logger *slog.Logger, owner *service.Owner, guest *service.Guest, payments *service.Payments, jobStore service.JobStorage, apartments *service.ApartmentAdmin, ready func()) error {
	ctx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	b, err := bot.New(cfg.TelegramBotToken,
		bot.WithSkipGetMe(),
		bot.WithNotAsyncHandlers(),
		bot.WithAllowedUpdates(bot.AllowedUpdates{"message", "callback_query"}),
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
	if me.Username == "" {
		return fmt.Errorf("telegram bot username is missing")
	}
	h := handler{ownerID: cfg.OwnerTelegramID, logger: logger, owner: owner, guest: guest, payments: payments, username: me.Username, apartments: apartments}
	b.RegisterHandlerMatchFunc(func(update *models.Update) bool { return update.Message != nil }, func(ctx context.Context, b *bot.Bot, update *models.Update) {
		if update.Message == nil {
			return
		}
		h.start(ctx, b, update)
	})
	b.RegisterHandlerMatchFunc(func(update *models.Update) bool { return update.CallbackQuery != nil }, func(ctx context.Context, b *bot.Bot, update *models.Update) {
		defer safelog.Recover(logger, "telegram callback")
		q := update.CallbackQuery
		ackCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := b.AnswerCallbackQuery(ackCtx, &bot.AnswerCallbackQueryParams{CallbackQueryID: q.ID}); err != nil && ctx.Err() == nil {
			logger.Error("telegram callback acknowledgment failed")
		}
		if q.Message.Message == nil || q.Message.Message.Chat.Type != models.ChatTypePrivate {
			return
		}
		h.respond(ctx, b, q.From.ID, q.Message.Message.Chat.ID, q.Data)
	})
	var wg sync.WaitGroup
	wg.Go(func() {
		worker.Run(ctx, cfg.WorkerPollInterval, service.NewJobs(jobStore, jobNotifier{sender: b}, cfg.OwnerTelegramID, nil), logger)
	})
	defer func() { cancelRun(); wg.Wait() }()
	logger.Info("worker started")
	if ready != nil {
		ready()
	}
	logger.Info("telegram long polling started")
	b.Start(ctx)
	return nil
}

type messageSender interface {
	SendMessage(context.Context, *bot.SendMessageParams) (*models.Message, error)
}

type handler struct {
	apartments *service.ApartmentAdmin
	ownerID    int64
	logger     *slog.Logger
	owner      *service.Owner
	guest      *service.Guest
	payments   *service.Payments
	username   string
}

func (h handler) start(ctx context.Context, sender messageSender, update *models.Update) {
	if update == nil || update.Message == nil || update.Message.From == nil || update.Message.Chat.Type != models.ChatTypePrivate {
		return
	}
	h.respond(ctx, sender, update.Message.From.ID, update.Message.Chat.ID, update.Message.Text)
}
