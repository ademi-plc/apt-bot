package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/service"

	"github.com/go-telegram/bot/models"
)

func normalizeCommand(input, username string) string {
	fields := strings.Fields(input)
	if len(fields) == 0 {
		return ""
	}
	if fields[0] == "/start" || fields[0] == "/start@"+username {
		if len(fields) == 1 {
			return "/start"
		}
		// Preserve all arguments: extra arguments must fail token format validation.
		return "/start " + strings.Join(fields[1:], " ")
	}
	if len(fields) == 1 && fields[0] == "/cancel@"+username {
		return "/cancel"
	}
	return input
}
func (h handler) guestResponse(ctx context.Context, user, chat int64, input string) (string, models.ReplyMarkup) {
	var b domain.Booking
	var err error
	switch {
	case strings.HasPrefix(input, "/stay "):
		return h.stayResponse(ctx, user, input)
	case strings.HasPrefix(input, "/start "):
		b, err = h.guest.Bind(ctx, user, chat, strings.TrimPrefix(input, "/start "))
	case input == "/start":
		b, err = h.guest.Booking(ctx, user, 0)
		if errors.Is(err, domain.ErrGuestAccess) {
			return "Используйте персональную ссылку бронирования", nil
		}
	case strings.HasPrefix(input, "/guest_booking "):
		id, e := strconv.ParseInt(strings.TrimPrefix(input, "/guest_booking "), 10, 64)
		if e != nil || id <= 0 {
			return domain.ErrGuestAccess.Error(), nil
		}
		b, err = h.guest.Booking(ctx, user, id)
	default:
		return "Используйте персональную ссылку бронирования", nil
	}
	if err != nil {
		if errors.Is(err, domain.ErrInvite) {
			return domain.ErrInvite.Error(), nil
		}
		if errors.Is(err, domain.ErrGuestAccess) {
			return domain.ErrGuestAccess.Error(), nil
		}
		h.logger.Error("guest action failed", "error_type", fmt.Sprintf("%T", err))
		return "Не удалось выполнить действие. Попробуйте позже.", nil
	}
	return guestCard(b)
}
func guestCard(b domain.Booking) (string, models.ReplyMarkup) {
	title := "Ваша бронь"
	if b.StayEnded {
		status := statusText(b.Status)
		thanks := ""
		if b.Status == domain.Completed {
			status = "Завершено"
			thanks = "\n\nСпасибо, что выбрали нас!"
		}
		return "Проживание завершено.\n\n" + b.Apartment.Name + "\n" + dates(b.Apartment, b.CheckIn, b.CheckOut) + "\nСтатус: " + status + thanks, nil
	}
	suffix := ""
	if b.Status == domain.Paid {
		title = "✅ Оплата подтверждена"
		suffix = "\n\nИнструкции по заселению станут доступны позднее."
		if b.AccessAvailableAt != nil {
			loc, err := time.LoadLocation(b.Apartment.Timezone)
			if err == nil {
				suffix = "\n\nДанные для заселения станут доступны:\n" + time.Unix(*b.AccessAvailableAt, 0).In(loc).Format(service.DateLayout)
			}
		}
	}
	text := fmt.Sprintf("%s\n\n%s\n%s\nСумма: %s\nСтатус: %s", title, b.Apartment.Name, dates(b.Apartment, b.CheckIn, b.CheckOut), money(b.AmountCents), statusText(b.Status)) + suffix
	if b.AccessOpen {
		return text, stayKeyboard(b.ID)
	}
	if b.Status == domain.PendingPayment {
		return text, &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "Оплатить", CallbackData: fmt.Sprintf("/pay %d", b.ID)}}}}
	}
	return text, nil
}
