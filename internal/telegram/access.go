package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"apt-bot/internal/domain"
	"github.com/go-telegram/bot/models"
)

func stayKeyboard(id int64) models.ReplyMarkup {
	rows := [][]models.InlineKeyboardButton{}
	for _, item := range []struct {
		label   string
		section domain.AccessSection
	}{
		{"📍 Адрес", domain.AddressSection}, {"🔑 Заселение", domain.CheckinSection}, {"📶 Wi-Fi", domain.WiFiSection}, {"📋 Правила", domain.RulesSection}, {"❓ FAQ", domain.FAQSection},
	} {
		rows = append(rows, []models.InlineKeyboardButton{{Text: item.label, CallbackData: fmt.Sprintf("/stay %d %s", id, item.section)}})
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}
func (h handler) stayResponse(ctx context.Context, user int64, input string) (string, models.ReplyMarkup) {
	fields := strings.Fields(input)
	if len(fields) != 3 {
		return domain.ErrGuestAccess.Error(), nil
	}
	id, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || id <= 0 {
		return domain.ErrGuestAccess.Error(), nil
	}
	section := domain.AccessSection(fields[2])
	details, err := h.guest.Details(ctx, user, id, section)
	if err != nil {
		if !errors.Is(err, domain.ErrGuestAccess) {
			h.logger.Error("stay details unavailable", "error_type", fmt.Sprintf("%T", err))
		}
		return "Данные для заселения сейчас недоступны. Проверьте бронь через /start.", nil
	}
	var text string
	switch section {
	case domain.AddressSection:
		text = "📍 Адрес\n" + details.Address
	case domain.CheckinSection:
		text = "🔑 Заселение\n" + details.Instructions + "\n\nКод ключницы: " + details.LockboxCode
	case domain.WiFiSection:
		text = "📶 Wi-Fi\nСеть: " + details.SSID + "\nПароль: " + details.Password
	case domain.RulesSection:
		text = "📋 Правила\n" + details.Rules
	case domain.FAQSection:
		text = "❓ FAQ"
		if len(details.FAQ) == 0 {
			text += "\nПока нет ответов на частые вопросы."
		}
		for _, faq := range details.FAQ {
			text += "\n\n" + faq.Question + "\n" + faq.Answer
		}
	}
	return text, stayKeyboard(id)
}
