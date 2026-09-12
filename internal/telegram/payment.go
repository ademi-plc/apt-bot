package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"apt-bot/internal/domain"
	"github.com/go-telegram/bot"
)

func (h handler) paymentAction(ctx context.Context, sender messageSender, user, chat int64, input string) {
	fields := strings.Fields(input)
	text := "Платёж недоступен. Обновите карточку через /start."
	send := func(chatID int64, text string) {
		sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := sender.SendMessage(sendCtx, &bot.SendMessageParams{ChatID: chatID, Text: text}); err != nil && ctx.Err() == nil {
			h.logger.Error("payment message delivery failed", "error_type", fmt.Sprintf("%T", err))
		}
	}
	if len(fields) == 2 && fields[0] == "/pay" {
		id, err := strconv.ParseInt(fields[1], 10, 64)
		if err == nil {
			_, err = h.payments.Start(ctx, user, id)
			if err == nil {
				text = "Тестовый платёж создан. Ожидается подтверждение владельцем."
			}
			if errors.Is(err, domain.ErrPaymentExpired) {
				text = domain.ErrPaymentExpired.Error()
			}
		}
	} else if len(fields) == 3 && fields[0] == "/confirm_mock" {
		bid, e1 := strconv.ParseInt(fields[1], 10, 64)
		pid, e2 := strconv.ParseInt(fields[2], 10, 64)
		if e1 == nil && e2 == nil {
			result, err := h.payments.ConfirmMock(ctx, user, bid, pid)
			if errors.Is(err, domain.ErrPaymentExpired) {
				text = domain.ErrPaymentExpired.Error()
			}
			if err == nil {
				text = "✅ Оплата подтверждена\n\n" + summary(result.Booking)
				if result.Changed && result.Booking.GuestChatID != nil {
					guestText, _ := guestCard(result.Booking)
					send(*result.Booking.GuestChatID, guestText)
				}
			}
		}
	}
	send(chat, text)
}
