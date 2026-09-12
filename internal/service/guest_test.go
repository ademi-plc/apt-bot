package service

import (
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"

	"apt-bot/internal/domain"
	"apt-bot/internal/storage/sqlite"
)

func TestInviteFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		token, hash, err := newInvite()
		if err != nil {
			t.Fatal("generation failed")
		}
		data, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(data) != 32 || len(token) != 43 || !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(token) || !validInvite(token) {
			t.Fatal("invalid generated token format")
		}
		if seen[token] {
			t.Fatal("duplicate random token")
		}
		seen[token] = true
		if hash != inviteHash(token) || len(hash) != 64 || hash == token {
			t.Fatal("invalid hash")
		}
	}
}

func TestInviteLifecycle(t *testing.T) {
	s, db, _ := fixture(t)
	standard(t, s)
	v := act(t, s, "Создать")
	var hash string
	if err := db.QueryRow("SELECT invite_token_hash FROM bookings WHERE id=?", v.Booking.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != inviteHash(v.InviteToken) || hash == v.InviteToken {
		t.Fatal("stored value is not the token hash")
	}
	// The token must not be persisted in dialog data, including after confirmation.
	var n int
	if err := db.QueryRow("SELECT count(*) FROM dialog_sessions WHERE instr(data,?)>0", v.InviteToken).Scan(&n); err != nil || n != 0 {
		t.Fatal("raw token persisted")
	}
	g := NewGuest(sqlite.NewOwnerStore(db), ownerID)
	g.now = s.now
	next := act(t, s, "/invite 1")
	if next.InviteToken == v.InviteToken {
		t.Fatal("reissue reused token")
	}
	if _, err := g.Bind(t.Context(), 99, 99, v.InviteToken); !errors.Is(err, domain.ErrInvite) {
		t.Fatal("old invite accepted")
	}
	b, err := g.Bind(t.Context(), 99, 99, next.InviteToken)
	if err != nil || b.GuestTelegramID == nil || *b.GuestTelegramID != 99 {
		t.Fatal("first binding failed")
	}
	same, err := g.Bind(t.Context(), 99, 99, next.InviteToken)
	if err != nil || same.ID != b.ID {
		t.Fatal("binding is not idempotent")
	}
	if _, err := g.Bind(t.Context(), 100, 100, next.InviteToken); !errors.Is(err, domain.ErrInvite) {
		t.Fatal("another user claimed booking")
	}
	if _, err := s.Handle(t.Context(), ownerID, "/invite 1"); !errors.Is(err, domain.ErrState) {
		t.Fatal("reissued after binding")
	}
	current, err := g.Booking(t.Context(), 99, 0)
	if err != nil || current.ID != b.ID {
		t.Fatal("current booking lookup failed")
	}
	if _, err := g.Booking(t.Context(), 100, b.ID); !errors.Is(err, domain.ErrGuestAccess) {
		t.Fatal("foreign booking lookup accepted")
	}
	var chat int64
	if err := db.QueryRow("SELECT guest_chat_id FROM bookings WHERE id=1").Scan(&chat); err != nil || chat != 99 {
		t.Fatal("chat not bound")
	}
}

func TestInvalidInvites(t *testing.T) {
	for _, mode := range []string{"malformed", "unknown", "expired payment", "deadline boundary", "cancelled", "expired", "completed", "paid unbound", "expired invite", "checkout passed"} {
		t.Run(mode, func(t *testing.T) {
			s, db, _ := fixture(t)
			standard(t, s)
			v := act(t, s, "Создать")
			token := v.InviteToken
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := db.Exec(q, args...); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "malformed":
				token = "invalid"
			case "unknown":
				var err error
				token, _, err = newInvite()
				if err != nil {
					t.Fatal("generation failed")
				}
			case "expired payment":
				exec("UPDATE bookings SET payment_expires_at=?", s.now().Unix()-1)
			case "deadline boundary":
				exec("UPDATE bookings SET payment_expires_at=?", s.now().Unix())
			case "expired invite":
				exec("UPDATE bookings SET invite_expires_at=?", s.now().Unix())
			case "checkout passed":
				exec("UPDATE bookings SET check_in_at=?,check_out_at=?", s.now().Unix()-100, s.now().Unix())
			case "paid unbound":
				exec("UPDATE bookings SET status='paid'")
			default:
				exec("UPDATE bookings SET status=?", mode)
			}
			g := NewGuest(sqlite.NewOwnerStore(db), ownerID)
			g.now = s.now
			if _, err := g.Bind(t.Context(), 99, 99, token); !errors.Is(err, domain.ErrInvite) {
				t.Fatal("invalid invitation granted access")
			}
			var n int
			if err := db.QueryRow("SELECT count(*) FROM bookings WHERE guest_telegram_id IS NOT NULL").Scan(&n); err != nil || n != 0 {
				t.Fatal("rejected binding persisted")
			}
		})
	}
}

func TestLegacyInviteAndAuthorization(t *testing.T) {
	s, db, _ := fixture(t)
	standard(t, s)
	act(t, s, "Создать")
	if _, err := db.Exec("UPDATE bookings SET invite_token_hash=NULL"); err != nil {
		t.Fatal(err)
	}
	b := act(t, s, "/booking 1").Booking
	if b.HasInvite {
		t.Fatal("legacy booking has invite")
	}
	if _, err := s.Handle(t.Context(), 99, "/invite 1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("guest issued invite")
	}
	v := act(t, s, "/invite 1")
	if !validInvite(v.InviteToken) || !v.Booking.HasInvite {
		t.Fatal("legacy invitation failed")
	}
	g := NewGuest(sqlite.NewOwnerStore(db), ownerID)
	g.now = s.now
	if _, err := g.Bind(t.Context(), ownerID, ownerID, v.InviteToken); !errors.Is(err, domain.ErrInvite) {
		t.Fatal("owner claimed guest invite")
	}
	if _, err := g.Bind(t.Context(), 99, 100, v.InviteToken); !errors.Is(err, domain.ErrInvite) {
		t.Fatal("non-private identity accepted")
	}
	if _, err := g.Bind(t.Context(), 99, 99, v.InviteToken); err != nil {
		t.Fatal("legacy invite cannot bind")
	}
	if act(t, s, "/start").Kind != "menu" {
		t.Fatal("owner lost menu")
	}
}

func TestConcurrentBinding(t *testing.T) {
	s, db, path := fixture(t)
	standard(t, s)
	v := act(t, s, "Создать")
	db2, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	guests := []*Guest{NewGuest(sqlite.NewOwnerStore(db), ownerID), NewGuest(sqlite.NewOwnerStore(db2), ownerID)}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, g := range guests {
		g.now = s.now
		wg.Go(func() {
			<-start
			user := int64(99 + i)
			_, err := g.Bind(t.Context(), user, user, v.InviteToken)
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	wins, denied := 0, 0
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, domain.ErrInvite) {
			denied++
		} else {
			t.Fatal("unexpected binding error")
		}
	}
	if wins != 1 || denied != 1 {
		t.Fatalf("wins=%d denied=%d", wins, denied)
	}
}

func TestOneCurrentBookingAndDeadlineOnRead(t *testing.T) {
	s, db, _ := fixture(t)
	standard(t, s)
	first := act(t, s, "Создать")
	draft(t, s, "Квартира 2 [2]", "18.09.2026 14:00", "20.09.2026 12:00", "6500", "Без ограничения")
	second := act(t, s, "Создать")
	g := NewGuest(sqlite.NewOwnerStore(db), ownerID)
	g.now = s.now
	if _, err := g.Bind(t.Context(), 99, 99, first.InviteToken); err != nil {
		t.Fatal("bind failed")
	}
	if _, err := g.Bind(t.Context(), 99, 99, second.InviteToken); !errors.Is(err, domain.ErrInvite) {
		t.Fatal("second current booking accepted")
	}
	if _, err := db.Exec("UPDATE bookings SET payment_expires_at=? WHERE id=1", s.now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Booking(t.Context(), 99, 1); !errors.Is(err, domain.ErrGuestAccess) {
		t.Fatal("expired read allowed")
	}
	if _, err := g.Bind(t.Context(), 99, 99, first.InviteToken); !errors.Is(err, domain.ErrInvite) {
		t.Fatal("expired repeat allowed")
	}
	if _, err := g.Bind(t.Context(), 99, 99, second.InviteToken); err != nil {
		t.Fatal("expired booking blocked new current booking")
	}
}

func TestMalformedTokensDoNotEchoInput(t *testing.T) {
	for _, token := range []string{strings.Repeat("x", 44), strings.Repeat("!", 43), strings.Repeat("A", 42) + "=", strings.Repeat("A", 42) + "B"} {
		g := NewGuest(nil, ownerID)
		_, err := g.Bind(t.Context(), 99, 99, token)
		if !errors.Is(err, domain.ErrInvite) || strings.Contains(err.Error(), token) {
			t.Fatal("unsafe invalid-token handling")
		}
	}
}
