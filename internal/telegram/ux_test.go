package telegram

import (
	"apt-bot/internal/domain"
	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
	"github.com/go-telegram/bot/models"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnerMenuAndListPagination(t *testing.T) {
	_, menu := render(service.View{Kind: "menu"})
	labels := map[string]bool{}
	for _, row := range menu.(*models.ReplyKeyboardMarkup).Keyboard {
		for _, button := range row {
			labels[button.Text] = true
		}
	}
	for _, label := range []string{"📅 Бронирования", "🧹 Ожидают проверки", "📚 История"} {
		if !labels[label] {
			t.Fatal("missing menu button", label)
		}
	}
	for kind, command := range map[string]string{"list": "/bookings", "inspections": "/inspections", "history": "/history"} {
		_, emptyMarkup := render(service.View{Kind: kind, Offset: 10})
		if emptyMarkup.(*models.InlineKeyboardMarkup).InlineKeyboard[0][0].CallbackData != command+" 0" {
			t.Fatal("no return from empty page")
		}
		v := service.View{Kind: kind, Offset: 10}
		for i := 0; i < 10; i++ {
			v.Bookings = append(v.Bookings, domain.Booking{ID: int64(i + 1)})
		}
		_, markup := render(v)
		callbacks := map[string]bool{}
		for _, row := range markup.(*models.InlineKeyboardMarkup).InlineKeyboard {
			for _, button := range row {
				callbacks[button.CallbackData] = true
			}
		}
		for _, want := range []string{command + " 0", command + " 20", "/booking 1"} {
			if !callbacks[want] {
				t.Fatal("missing navigation", want)
			}
		}
	}
}
func TestApartmentActivityButtons(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "ux.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	store := sqlite.NewOwnerStore(db)
	h := handler{ownerID: 42, owner: service.NewOwner(store, 42), apartments: service.NewApartmentAdmin(store, 42, false), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	sender := &fakeSender{}
	buttons := func(input string) map[string]string {
		t.Helper()
		h.respond(t.Context(), sender, 42, 42, input)
		m := sender.messages[len(sender.messages)-1]
		out := map[string]string{}
		for _, row := range m.ReplyMarkup.(*models.InlineKeyboardMarkup).InlineKeyboard {
			for _, b := range row {
				out[b.Text] = b.CallbackData
			}
		}
		return out
	}
	card := buttons("/apt 1")
	if card["Имя Wi-Fi"] != "/apt_edit 1 ssid" || card["Wi-Fi SSID"] != "" {
		t.Fatal("SSID label incorrect")
	}
	for _, choice := range []struct {
		label string
		want  int
	}{{"⛔ Неактивна", 0}, {"✅ Активна", 1}} {
		values := buttons("/apt_edit 1 active")
		if values["✅ Активна"] == "" || values["⛔ Неактивна"] == "" {
			t.Fatal("missing activity choices")
		}
		var before int
		if err := db.QueryRow("SELECT is_active FROM apartments WHERE id=1").Scan(&before); err != nil {
			t.Fatal(err)
		}
		confirm := buttons(values[choice.label])
		var current int
		if err := db.QueryRow("SELECT is_active FROM apartments WHERE id=1").Scan(&current); err != nil || current != before {
			t.Fatal("changed without confirmation")
		}
		h.respond(t.Context(), sender, 99, 99, confirm["Подтвердить"])
		if err := db.QueryRow("SELECT is_active FROM apartments WHERE id=1").Scan(&current); err != nil || current != before {
			t.Fatal("guest confirmed")
		}
		buttons(confirm["Подтвердить"])
		if err := db.QueryRow("SELECT is_active FROM apartments WHERE id=1").Scan(&current); err != nil || current != choice.want {
			t.Fatal("activity not saved")
		}
		// An activity callback cannot be reused for a different field's current dialog.
		buttons("/apt_edit 1 ssid")
		h.respond(t.Context(), sender, 42, 42, values[choice.label])
		d, err := store.ApartmentSession(t.Context(), 42)
		if err != nil || d.Field != "ssid" || d.Step != "value" {
			t.Fatal("stale button modified dialog")
		}
	}
	if strings.Contains(sender.messages[0].Text, "Введите 1") {
		t.Fatal("numeric prompt remains")
	}
}
