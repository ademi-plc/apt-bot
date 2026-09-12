package telegram

import (
	"context"
	"fmt"
	"time"

	"apt-bot/internal/domain"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

type jobNotifier struct{ sender messageSender }

func (n jobNotifier) Notify(ctx context.Context, event domain.JobNotification) error {
	b := event.Booking
	var text string
	var markup models.ReplyMarkup
	switch event.Type {
	case domain.ReviewRequestJob:
		text = "💗 Спасибо за проживание!\n\nНадеемся, вам всё понравилось.\nЕсли у вас есть минутка, пожалуйста, оставьте отзыв о проживании в Авито — это очень помогает владельцу."
	case domain.AccessOpenJob:
		text = "🔑 Данные для заселения доступны\n\n" + b.Apartment.Name + "\n" + dates(b.Apartment, b.CheckIn, b.CheckOut) + "\n\nТеперь вы можете посмотреть адрес, инструкцию, Wi-Fi и правила."
		markup = stayKeyboard(b.ID)
	case domain.CheckoutReminderJob:
		loc, err := time.LoadLocation(b.Apartment.Timezone)
		if err != nil {
			return err
		}
		text = "⏰ Напоминание о выезде\n\nВыселение: " + time.Unix(b.CheckOut, 0).In(loc).Format("02.01.2006 15:04") + "\n\nПожалуйста, не забудьте личные вещи и оставьте квартиру согласно правилам проживания."
	case domain.CheckoutReachedJob:
		text = fmt.Sprintf("🧹 Гость должен был выселиться\n\nБронь #%d\n%s\n\nПроверьте квартиру.", b.ID, b.Apartment.Name)
		markup = &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "✅ Квартира проверена", CallbackData: fmt.Sprintf("/inspect %d", b.ID)}}}}
	}
	_, err := n.sender.SendMessage(ctx, &bot.SendMessageParams{ChatID: event.ChatID, Text: text, ReplyMarkup: markup})
	return err
}
