package telegram

import (
	"bytes"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
	"github.com/go-telegram/bot/models"
)

func TestGuestTelegramFlow(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "guest.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h := handler{ownerID: 42, username: "test_rental_bot", owner: service.NewOwner(sqlite.NewOwnerStore(db), 42), guest: service.NewGuest(sqlite.NewOwnerStore(db), 42), logger: slog.New(slog.NewTextHandler(&logs, nil))}
	sender := &fakeSender{}
	send := func(user int64, input string) string {
		t.Helper()
		h.respond(t.Context(), sender, user, user, input)
		return sender.messages[len(sender.messages)-1].Text
	}
	for _, input := range []string{"Создать бронь", "Квартира 2 [2]", "20.09.2099 14:00", "22.09.2099 12:00", "6500", "Без ограничения", "Создать"} {
		send(42, input)
	}
	creation := sender.messages[len(sender.messages)-1].Text
	_, link, ok := strings.Cut(creation, "Персональная ссылка гостя:\n")
	if !ok {
		t.Fatal("missing invitation link")
	}
	u, err := url.Parse(link)
	if err != nil || u.Host != "t.me" || u.Path != "/test_rental_bot" {
		t.Fatal("invalid deep link")
	}
	token := u.Query().Get("start")
	if len(token) != 43 {
		t.Fatal("wrong token length")
	}
	send(42, "/booking 1")
	markup := sender.messages[len(sender.messages)-1].ReplyMarkup.(*models.InlineKeyboardMarkup)
	if len(markup.InlineKeyboard) != 2 || markup.InlineKeyboard[1][0].Text != "Перевыпустить ссылку" {
		t.Fatal("missing reissue action")
	}
	response := send(99, "/start@test_rental_bot "+token)
	if !strings.Contains(response, "Ваша бронь") || !strings.Contains(response, "Квартира 2") || !strings.Contains(response, "6500 ₽") {
		t.Fatal("missing public booking info")
	}
	for _, secret := range []string{"Тестовый адрес", "TEST-CODE", "TEST-WIFI", "TEST-PASSWORD", "Тестовая инструкция", token} {
		if strings.Contains(response, secret) {
			t.Fatal("guest response contains secret")
		}
	}
	if send(99, "/start") != response || send(99, "/start "+token) != response {
		t.Fatal("repeat access changed response")
	}
	if strings.Contains(send(100, "/start "+token), "Квартира 2") {
		t.Fatal("second guest acquired booking")
	}
	if strings.Contains(send(100, "/guest_booking 1"), "Квартира 2") {
		t.Fatal("forged callback leaked booking")
	}
	if send(100, "/start") != "Используйте персональную ссылку бронирования" {
		t.Fatal("wrong unbound response")
	}
	if send(42, "/start "+token) != "Панель владельца" {
		t.Fatal("owner menu lost")
	}
	send(42, "/booking 1")
	markup = sender.messages[len(sender.messages)-1].ReplyMarkup.(*models.InlineKeyboardMarkup)
	if len(markup.InlineKeyboard) != 1 {
		t.Fatal("bound booking exposes reissue button")
	}
	send(42, "/invite 1")
	send(99, "/start "+token+" extra")
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), link) {
		t.Fatal("invitation leaked to logs")
	}
}

func TestStartPayloadParsing(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"/start payload", "/start payload"},
		{"/start@my_bot payload", "/start payload"},
		{"/start@other_bot payload", "/start@other_bot payload"},
		{"/start one two", "/start one two"},
		{"/start", "/start"},
	} {
		if normalizeCommand(tc.input, "my_bot") != tc.want {
			t.Fatal("incorrect /start parsing")
		}
	}
}
