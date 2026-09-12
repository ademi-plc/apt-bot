package sqlite

import (
	"context"

	"apt-bot/internal/domain"
)

// CompleteInspection consumes a persisted confirmation and schedules the review atomically.
func (s *OwnerStore) CompleteInspection(ctx context.Context, user, id, now, delay int64) (domain.Booking, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Booking{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE bookings SET updated_at=updated_at WHERE id=?", id); err != nil {
		return domain.Booking{}, err
	}
	b, err := scanBooking(tx.QueryRowContext(ctx, bookingSelect+" WHERE b.id=?", id))
	if err != nil {
		return domain.Booking{}, err
	}
	if b.Status == domain.Completed && b.InspectedAt != nil {
		return b, tx.Commit()
	}
	if b.Status != domain.AwaitingInspection || b.CheckOut > now {
		return domain.Booking{}, domain.ErrState
	}
	var valid int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM dialog_sessions WHERE telegram_user_id=? AND scenario='owner_booking'
 AND step='inspect' AND json_extract(data,'$.BookingID')=? AND expires_at>?`, user, id, now).Scan(&valid); err != nil {
		return domain.Booking{}, err
	}
	if valid != 1 {
		return domain.Booking{}, domain.ErrState
	}
	if _, err := tx.ExecContext(ctx, "UPDATE bookings SET status='completed',inspected_at=?,updated_at=? WHERE id=?", now, now, id); err != nil {
		return domain.Booking{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO scheduled_jobs(booking_id,job_type,scheduled_at) VALUES(?,'review_request',?) ON CONFLICT(booking_id,job_type) DO NOTHING`, id, now+delay); err != nil {
		return domain.Booking{}, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM dialog_sessions WHERE telegram_user_id=?", user); err != nil {
		return domain.Booking{}, err
	}
	b, err = scanBooking(tx.QueryRowContext(ctx, bookingSelect+" WHERE b.id=?", id))
	if err != nil {
		return domain.Booking{}, err
	}
	return b, tx.Commit()
}
