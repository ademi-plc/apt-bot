package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"apt-bot/internal/domain"
)

func (t *paymentTx) EnsureJobs(id, before, reminder int64) error {
	for _, j := range []struct {
		kind       domain.JobType
		expression string
		offset     int64
	}{
		{domain.AccessOpenJob, "COALESCE(access_available_at,check_in_at-?)", before},
		{domain.CheckoutReminderJob, "check_out_at-?", reminder}, {domain.CheckoutReachedJob, "check_out_at-?", 0},
	} {
		if _, err := t.tx.ExecContext(t.ctx, `INSERT INTO scheduled_jobs(booking_id,job_type,scheduled_at)
 SELECT id,?,`+j.expression+` FROM bookings WHERE id=? ON CONFLICT(booking_id,job_type) DO NOTHING`, j.kind, j.offset, id); err != nil {
			return err
		}
	}
	return nil
}
func (s *OwnerStore) RecoverJobs(ctx context.Context, before, reminder int64) error {
	return s.PaymentTransaction(ctx, func(tx domain.PaymentTransaction) error {
		t := tx.(*paymentTx)
		if _, err := t.tx.ExecContext(ctx, "UPDATE bookings SET access_available_at=check_in_at-? WHERE status IN ('paid','access_available','awaiting_inspection') AND access_available_at IS NULL", before); err != nil {
			return err
		}
		rows, err := t.tx.QueryContext(ctx, "SELECT id FROM bookings WHERE status IN ('paid','access_available','awaiting_inspection')")
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := tx.EnsureJobs(id, before, reminder); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *OwnerStore) ClaimJob(ctx context.Context, now int64, token string, lease int64, maxAttempts int) (*domain.Job, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE scheduled_jobs SET status='failed',lease_token=NULL,lease_until=NULL,last_error='attempt limit reached after interrupted processing',updated_at=?
 WHERE status='processing' AND (lease_until IS NULL OR lease_until<=?) AND attempts>=?`, now, now, maxAttempts); err != nil {
		return nil, err
	}
	var j domain.Job
	err = tx.QueryRowContext(ctx, `UPDATE scheduled_jobs SET status='processing',attempts=attempts+1,lease_token=?,lease_until=?,updated_at=?
 WHERE id=(SELECT id FROM scheduled_jobs WHERE job_type IN ('access_open','checkout_reminder','checkout_reached','review_request') AND scheduled_at<=? AND attempts<? AND
 ((status='pending' AND (next_attempt_at IS NULL OR next_attempt_at<=?)) OR (status='processing' AND (lease_until IS NULL OR lease_until<=?))) ORDER BY scheduled_at,id LIMIT 1)
 RETURNING id,booking_id,job_type,scheduled_at,attempts,notification_ready,lease_token`, token, now+lease, now, now, maxAttempts, now, now).Scan(&j.ID, &j.BookingID, &j.Type, &j.ScheduledAt, &j.Attempts, &j.NotificationReady, &j.LeaseToken)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	return &j, tx.Commit()
}
func (s *OwnerStore) PrepareJob(ctx context.Context, j domain.Job, now int64, fn func(domain.JobTransaction) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE scheduled_jobs SET updated_at=updated_at WHERE id=? AND lease_token=? AND status='processing' AND lease_until>?", j.ID, j.LeaseToken, now)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrState
	}
	if err := fn(&paymentTx{ctx: ctx, tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}
func (t *paymentTx) SetBookingStatus(id int64, status domain.Status, now int64) error {
	_, err := t.tx.ExecContext(t.ctx, "UPDATE bookings SET status=?,updated_at=? WHERE id=?", status, now, id)
	return err
}
func (t *paymentTx) SetNotificationReady(id int64) error {
	_, err := t.tx.ExecContext(t.ctx, "UPDATE scheduled_jobs SET notification_ready=1 WHERE id=?", id)
	return err
}
func (s *OwnerStore) FinishJob(ctx context.Context, j domain.Job, status string, next *int64, message string, now int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE scheduled_jobs SET status=?,next_attempt_at=?,last_error=NULLIF(?,''),lease_token=NULL,lease_until=NULL,updated_at=?
 WHERE id=? AND status='processing' AND lease_token=?`, status, next, message, now, j.ID, j.LeaseToken)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrState
	}
	return nil
}
