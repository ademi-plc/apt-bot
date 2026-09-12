package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"apt-bot/internal/domain"
)

func (s *OwnerStore) IssueInvite(ctx context.Context, id int64, hash string, now int64) (domain.Booking, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Booking{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE bookings SET invite_token_hash=?,invite_expires_at=NULL,updated_at=?
 WHERE id=? AND status='pending_payment' AND guest_telegram_id IS NULL
 AND check_out_at>? AND (payment_expires_at IS NULL OR payment_expires_at>?)`, hash, now, id, now, now)
	if err != nil {
		return domain.Booking{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return domain.Booking{}, err
	}
	if n != 1 {
		return domain.Booking{}, domain.ErrState
	}
	b, err := scanBooking(tx.QueryRowContext(ctx, bookingSelect+" WHERE b.id=?", id))
	if err != nil {
		return b, err
	}
	return b, tx.Commit()
}

// This predicate also excludes expired deadlines before any background status update.
const guestCurrent = `b.status IN ('pending_payment','paid','access_available') AND b.check_out_at>?
 AND (b.status!='pending_payment' OR b.payment_expires_at IS NULL OR b.payment_expires_at>?)`

func (s *OwnerStore) BindGuest(ctx context.Context, hash string, user, chat, now int64) (domain.Booking, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Booking{}, err
	}
	defer tx.Rollback()
	// Acquire the database writer lock before reading, serializing binds and reissues.
	if _, err = tx.ExecContext(ctx, "UPDATE bookings SET updated_at=updated_at WHERE invite_token_hash=?", hash); err != nil {
		return domain.Booking{}, err
	}
	b, err := scanBooking(tx.QueryRowContext(ctx, bookingSelect+` WHERE b.invite_token_hash=? AND `+guestCurrent+`
 AND (b.invite_expires_at IS NULL OR b.invite_expires_at>?)`, hash, now, now, now))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Booking{}, domain.ErrInvite
	}
	if err != nil {
		return domain.Booking{}, err
	}
	if b.GuestTelegramID != nil {
		if *b.GuestTelegramID != user {
			return domain.Booking{}, domain.ErrInvite
		}
	} else {
		if b.Status != domain.PendingPayment {
			return domain.Booking{}, domain.ErrInvite
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM bookings b WHERE b.guest_telegram_id=? AND `+guestCurrent, user, now, now).Scan(&count); err != nil {
			return domain.Booking{}, err
		}
		if count != 0 {
			return domain.Booking{}, domain.ErrInvite
		}
		if _, err = tx.ExecContext(ctx, "UPDATE bookings SET guest_telegram_id=?,guest_chat_id=?,updated_at=? WHERE id=? AND guest_telegram_id IS NULL", user, chat, now, b.ID); err != nil {
			return domain.Booking{}, err
		}
	}
	b, err = scanBooking(tx.QueryRowContext(ctx, bookingSelect+" WHERE b.id=? AND b.guest_telegram_id=?", b.ID, user))
	if err != nil {
		return domain.Booking{}, err
	}
	return b, tx.Commit()
}
func (s *OwnerStore) GuestBooking(ctx context.Context, user, id, now int64) (domain.Booking, error) {
	b, err := scanBooking(s.db.QueryRowContext(ctx, bookingSelect+` WHERE b.guest_telegram_id=? AND (?=0 OR b.id=?) AND `+guestCurrent+` ORDER BY b.check_in_at,b.id LIMIT 1`, user, id, id, now, now))
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		return domain.Booking{}, domain.ErrGuestAccess
	}
	return b, err
}
