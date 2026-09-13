package telegram

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/safelog"
	"apt-bot/internal/service"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

func (h handler) respond(ctx context.Context, sender messageSender, user, chat int64, input string) {
	defer safelog.Recover(h.logger, "telegram handler")
	if ctx.Err() != nil {
		return
	}
	text := "Используйте персональную ссылку бронирования"
	var markup models.ReplyMarkup
	input = normalizeCommand(input, h.username)
	if h.payments != nil && (strings.HasPrefix(input, "/pay ") || strings.HasPrefix(input, "/confirm_mock ")) {
		h.paymentAction(ctx, sender, user, chat, input)
		return
	}
	if user == h.ownerID {
		ownerInput := input
		if strings.HasPrefix(input, "/start ") {
			ownerInput = "/start"
		}
		var view service.View
		var err error
		handled := false
		if h.apartments != nil {
			var av service.ApartmentView
			av, handled, err = h.apartments.Handle(ctx, user, ownerInput)
			if handled && err == nil {
				text, markup = renderApartment(av)
			}
		}
		if !handled {
			view, err = h.owner.Handle(ctx, user, ownerInput)
		}
		if err != nil {
			text = "Не удалось выполнить действие. Попробуйте ещё раз или используйте /cancel."
			for _, known := range []error{domain.ErrForbidden, domain.ErrNotFound, domain.ErrConflict, domain.ErrState, domain.ErrDate, domain.ErrPast, domain.ErrOrder, domain.ErrAmount, domain.ErrChoice} {
				if errors.Is(err, known) {
					text = known.Error()
					break
				}
			}
			h.logger.Error("owner action failed", "error_type", fmt.Sprintf("%T", err))
		} else if !handled {
			text, markup = render(view)
			if view.InviteToken != "" {
				text += "\n\nПерсональная ссылка гостя:\nhttps://t.me/" + h.username + "?start=" + view.InviteToken
			}
		}
	}
	if user != h.ownerID && h.guest != nil {
		text, markup = h.guestResponse(ctx, user, chat, input)
	}
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Bound each message in UTF-16 units as well as Unicode code points.
	chunks := []rune(text)
	for len(chunks) > 0 {
		end := min(2000, len(chunks))
		partMarkup := markup
		if end < len(chunks) {
			partMarkup = nil
		}
		if _, err := sender.SendMessage(sendCtx, &bot.SendMessageParams{ChatID: chat, Text: string(chunks[:end]), ReplyMarkup: partMarkup}); err != nil {
			if ctx.Err() == nil {
				h.logger.Error("telegram reply failed", "error_type", fmt.Sprintf("%T", err))
			}
			return
		}
		chunks = chunks[end:]
	}

}
func keyboard(choices ...string) models.ReplyMarkup {
	rows := [][]models.KeyboardButton{}
	for _, choice := range choices {
		rows = append(rows, []models.KeyboardButton{{Text: choice}})
	}
	rows = append(rows, []models.KeyboardButton{{Text: "Создать бронь"}, {Text: "📅 Бронирования"}})
	rows = append(rows, []models.KeyboardButton{{Text: "🧹 Ожидают проверки"}, {Text: "🏠 Квартиры"}})
	rows = append(rows, []models.KeyboardButton{{Text: "📚 История"}})
	return &models.ReplyKeyboardMarkup{Keyboard: rows, ResizeKeyboard: true}
}
func statusText(s domain.Status) string {
	return map[domain.Status]string{domain.PendingPayment: "Ожидает оплаты", domain.Paid: "Оплачено", domain.AccessAvailable: "Доступ открыт", domain.AwaitingInspection: "Ожидает проверки", domain.Completed: "Завершена", domain.Cancelled: "Отменена", domain.Expired: "Истекла"}[s]
}
func dates(a domain.Apartment, in, out int64) string {
	loc, err := time.LoadLocation(a.Timezone)
	if err != nil {
		return "Ошибка часового пояса квартиры"
	}
	return fmt.Sprintf("Заезд: %s\nВыезд: %s\nЧасовой пояс: %s", time.Unix(in, 0).In(loc).Format(service.DateLayout), time.Unix(out, 0).In(loc).Format(service.DateLayout), a.Timezone)
}
func money(cents int64) string {
	if cents%100 == 0 {
		return fmt.Sprintf("%d ₽", cents/100)
	}
	return fmt.Sprintf("%d,%02d ₽", cents/100, cents%100)
}
func summary(b domain.Booking) string {
	return fmt.Sprintf("ID: %d\n%s\n%s\nСумма: %s\nСтатус: %s", b.ID, b.Apartment.Name, dates(b.Apartment, b.CheckIn, b.CheckOut), money(b.AmountCents), statusText(b.Status))
}
func render(v service.View) (string, models.ReplyMarkup) {
	switch v.Kind {
	case "inspection_confirm":
		return fmt.Sprintf("Подтвердить проверку квартиры?\n\nБронь #%d\n%s\nГость уже выселился.\n\nПосле подтверждения бронь будет завершена.", v.Booking.ID, v.Booking.Apartment.Name), &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "✅ Подтвердить", CallbackData: fmt.Sprintf("/confirm_inspection %d", v.Booking.ID)}}, {{Text: "↩️ Отмена", CallbackData: "/cancel"}}}}
	case "inspection_done":
		text := fmt.Sprintf("✅ Квартира проверена\n\nБронь #%d завершена.", v.Booking.ID)
		if v.Booking.ReviewRequestAt != nil {
			loc, err := time.LoadLocation(v.Booking.Apartment.Timezone)
			if err == nil {
				text += "\nПлановое время просьбы оставить отзыв: " + time.Unix(*v.Booking.ReviewRequestAt, 0).In(loc).Format(service.DateLayout)
			}
		}
		return text, keyboard()
	case "menu":
		return "Панель владельца", keyboard()
	case "cancelled_dialog":
		return "Диалог отменён", keyboard()
	case "created":
		return "✅ Бронь создана\n\n" + summary(v.Booking), keyboard()
	case "invite":
		return summary(v.Booking), keyboard()
	case "booking_cancelled":
		return "Бронь отменена\n\n" + summary(v.Booking), keyboard()
	case "card":
		if v.Booking.Status == domain.AwaitingInspection {
			return summary(v.Booking), &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "✅ Квартира проверена", CallbackData: fmt.Sprintf("/inspect %d", v.Booking.ID)}}}}
		}
		if v.Booking.Status == domain.PendingPayment {
			rows := [][]models.InlineKeyboardButton{{{Text: "Отменить бронь", CallbackData: fmt.Sprintf("/cancel_booking %d", v.Booking.ID)}}}
			if v.Booking.ActiveMockPaymentID != nil {
				rows = append(rows, []models.InlineKeyboardButton{{Text: "Подтвердить тестовую оплату", CallbackData: fmt.Sprintf("/confirm_mock %d %d", v.Booking.ID, *v.Booking.ActiveMockPaymentID)}})
			}
			if v.Booking.GuestTelegramID == nil {
				label := "Создать ссылку"
				if v.Booking.HasInvite {
					label = "Перевыпустить ссылку"
				}
				rows = append(rows, []models.InlineKeyboardButton{{Text: label, CallbackData: fmt.Sprintf("/invite %d", v.Booking.ID)}})
			}
			return summary(v.Booking), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
		}
		return summary(v.Booking), keyboard()
	case "cancel_booking":
		return "Отменить эту бронь?\n\n" + summary(v.Booking), keyboard("Да, отменить бронь", "Отмена")
	case "list", "inspections", "history":
		pageCommand := "/bookings"
		if v.Kind == "history" {
			pageCommand = "/history"
		}
		if v.Kind == "inspections" {
			pageCommand = "/inspections"
		}
		if len(v.Bookings) == 0 {
			if v.Offset > 0 {
				return "Бронирований на этой странице нет", &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "Назад", CallbackData: fmt.Sprintf("%s %d", pageCommand, max(0, v.Offset-10))}}}}
			}
			return "Бронирований на этой странице нет", keyboard()
		}
		var cards []string
		rows := [][]models.InlineKeyboardButton{}
		for _, b := range v.Bookings {
			cards = append(cards, summary(b))
			row := []models.InlineKeyboardButton{{Text: fmt.Sprintf("Открыть бронь %d", b.ID), CallbackData: fmt.Sprintf("/booking %d", b.ID)}}
			if b.Status == domain.AwaitingInspection {
				row = append(row, models.InlineKeyboardButton{Text: "✅ Квартира проверена", CallbackData: fmt.Sprintf("/inspect %d", b.ID)})
			}
			rows = append(rows, row)
		}
		if v.Offset > 0 {
			rows = append(rows, []models.InlineKeyboardButton{{Text: "Назад", CallbackData: fmt.Sprintf("%s %d", pageCommand, max(0, v.Offset-10))}})
		}
		if len(v.Bookings) == 10 {
			rows = append(rows, []models.InlineKeyboardButton{{Text: "Далее", CallbackData: fmt.Sprintf("%s %d", pageCommand, v.Offset+10)}})
		}
		return strings.Join(cards, "\n\n"), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
	case "dialog":
		d := v.Session
		var a domain.Apartment
		for _, item := range v.Apartments {
			if item.ID == d.Draft.ApartmentID {
				a = item
			}
		}
		switch d.Step {
		case "apartment":
			choices := []string{}
			for _, a := range v.Apartments {
				choices = append(choices, service.ApartmentChoice(a))
			}
			choices = append(choices, "Отмена")
			if len(v.Apartments) == 0 {
				return "Нет активных квартир", keyboard("Отмена")
			}
			return "Выберите квартиру", keyboard(choices...)
		case "checkin":
			return "Введите дату и время заезда: ДД.ММ.ГГГГ ЧЧ:ММ\nЧасовой пояс: " + a.Timezone, keyboard("Отмена")
		case "checkout":
			return "Введите дату и время выезда: ДД.ММ.ГГГГ ЧЧ:ММ\nЧасовой пояс: " + a.Timezone, keyboard("Отмена")
		case "amount":
			return "Введите сумму в целых рублях, например 6500", keyboard("Отмена")
		case "payment":
			return "Выберите срок оплаты (от момента создания брони)", keyboard("30 минут", "1 час", "3 часа", "Без ограничения", "Отмена")
		case "confirm":
			limit := map[int64]string{0: "без ограничения", 30: "30 минут", 60: "1 часа", 180: "3 часов"}[d.Draft.PaymentMinutes]
			return fmt.Sprintf("%s\n%s\nСумма: %s\nОплата в течение: %s", a.Name, dates(a, d.Draft.CheckIn, d.Draft.CheckOut), money(d.Draft.AmountCents), limit), keyboard("Создать", "Отмена")
		}
	}
	return "Используйте /start или /cancel", keyboard()
}
