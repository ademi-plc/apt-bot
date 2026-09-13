package telegram

import (
	"apt-bot/internal/service"
	"fmt"
	"github.com/go-telegram/bot/models"
	"strings"
)

var apartmentFields = []struct{ key, label string }{
	{"name", "Название"}, {"timezone", "Часовой пояс"}, {"address", "Адрес"}, {"instructions", "Инструкция заселения"}, {"code", "Код ключницы"}, {"ssid", "Имя Wi-Fi"}, {"password", "Wi-Fi пароль"}, {"rules", "Правила"}, {"active", "Активность"},
}

func renderApartment(v service.ApartmentView) (string, models.ReplyMarkup) {
	rows := [][]models.InlineKeyboardButton{}
	add := func(label, command string) {
		rows = append(rows, []models.InlineKeyboardButton{{Text: label, CallbackData: command}})
	}
	text := ""
	switch v.Kind {
	case "list":
		text = "Квартиры"
		for i, a := range v.Apartments {
			state := "inactive"
			if v.Active[i] {
				state = "active"
			}
			add(fmt.Sprintf("%s (%s)", a.Name, state), fmt.Sprintf("/apt %d", a.ID))
		}
	case "card":
		a := v.Apartments[0]
		state := "inactive"
		if v.Active[0] {
			state = "active"
		}
		text = fmt.Sprintf("%s\nЧасовой пояс: %s\nСтатус: %s\nАдрес / инструкция / код / Wi-Fi / правила: ********\nВыберите поле для изменения.", a.Name, a.Timezone, state)
		for _, f := range apartmentFields {
			add(f.label, fmt.Sprintf("/apt_edit %d %s", v.ID, f.key))
		}
		add("❓ FAQ", fmt.Sprintf("/faq %d", v.ID))
	case "faq":
		text = "FAQ квартиры. Содержимое ответов скрыто. Редактирование заменяет вопрос и ответ."
		add("Добавить вопрос", fmt.Sprintf("/faq %d add", v.ID))
		for _, f := range v.FAQs {
			add(fmt.Sprintf("#%d %s — редактировать", f.ID, shortQuestion(f.Question)), fmt.Sprintf("/faq %d edit %d", v.ID, f.ID))
			add(fmt.Sprintf("Вопрос #%d: удалить", f.ID), fmt.Sprintf("/faq %d delete %d", v.ID, f.ID))
		}
		if v.Offset > 0 {
			add("Назад", fmt.Sprintf("/faq %d page %d", v.ID, max(0, v.Offset-10)))
		}
		if v.More {
			add("Далее", fmt.Sprintf("/faq %d page %d", v.ID, v.Offset+10))
		}
	case "question":
		text = "Введите вопрос (до 1500 символов)."
	case "value":
		text = "Введите новое значение (до 1500 символов). Оно не будет повторяться в ответе."
		switch v.Field {
		case "name":
			text = "Введите название (до 80 символов)."
		case "timezone":
			text = "Введите IANA timezone, например Europe/Moscow."
		case "active":
			text = "Выберите активность квартиры."
			add("✅ Активна", "/apt_active "+v.Nonce+" 1")
			add("⛔ Неактивна", "/apt_active "+v.Nonce+" 0")
		case "faq_add", "faq_edit":
			text = "Введите ответ (до 1500 символов)."
		}
	case "confirm":
		text = "Подтвердить изменение? Значение скрыто."
		if v.Field == "faq_delete" {
			text = "Удалить выбранный вопрос FAQ?"
		}
		add("Подтвердить", "/apt_confirm "+v.Nonce)
	case "saved":
		text = "Изменение сохранено."
	}
	for _, field := range apartmentFields {
		if field.key == v.Field {
			text = field.label + "\n" + text
			break
		}
	}
	if v.ID > 0 {
		add("Карточка квартиры", fmt.Sprintf("/apt %d", v.ID))
	}
	add("Отмена", "/cancel")
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func shortQuestion(q string) string {
	r := []rune(strings.Join(strings.Fields(q), " "))
	if len(r) > 45 {
		return string(r[:45]) + "…"
	}
	return string(r)
}
