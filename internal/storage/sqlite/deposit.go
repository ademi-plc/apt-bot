package sqlite

import (
	"apt-bot/internal/domain"
	"context"
	"database/sql"
	"errors"
)

func (s *OwnerStore) DepositTransaction(ctx context.Context, fn func(domain.DepositTransaction) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE deposits SET updated_at=updated_at WHERE 0"); err != nil {
		return err
	}
	if err := fn(&depositTx{paymentTx{ctx: ctx, tx: tx}}); err != nil {
		return err
	}
	return tx.Commit()
}

type depositTx struct{ paymentTx }

func (t *depositTx) Deposit(bookingID int64) (domain.Deposit, error) {
	var d domain.Deposit
	err := t.tx.QueryRowContext(t.ctx, `SELECT id,booking_id,provider,COALESCE(provider_deposit_id,''),operation_key,decision_external_id,payment_url,amount_cents,currency,status,authorized_amount_cents,captured_amount_cents,released_amount_cents,capture_requested_cents,requested_at,authorized_at,release_deadline_at,release_requested_at,released_at,capture_requested_at,captured_at,last_error,created_at,updated_at FROM deposits WHERE booking_id=?`, bookingID).Scan(&d.ID, &d.BookingID, &d.Provider, &d.ExternalID, &d.OperationKey, &d.DecisionExternalID, &d.PaymentURL, &d.AmountCents, &d.Currency, &d.Status, &d.AuthorizedAmountCents, &d.CapturedAmountCents, &d.ReleasedAmountCents, &d.CaptureRequestedCents, &d.RequestedAt, &d.AuthorizedAt, &d.ReleaseDeadlineAt, &d.ReleaseRequestedAt, &d.ReleasedAt, &d.CaptureRequestedAt, &d.CapturedAt, &d.LastError, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return d, err
}
func (t *depositTx) InsertDeposit(d domain.Deposit) (domain.Deposit, error) {
	res, err := t.tx.ExecContext(t.ctx, `INSERT INTO deposits(booking_id,provider,operation_key,amount_cents,currency,status,requested_at,release_deadline_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, d.BookingID, d.Provider, d.OperationKey, d.AmountCents, d.Currency, d.Status, d.RequestedAt, d.ReleaseDeadlineAt, d.CreatedAt, d.UpdatedAt)
	if err != nil {
		return d, err
	}
	d.ID, err = res.LastInsertId()
	return d, err
}
func (t *depositTx) SaveDeposit(d domain.Deposit) error {
	_, err := t.tx.ExecContext(t.ctx, `UPDATE deposits SET provider_deposit_id=NULLIF(?,''),decision_external_id=?,payment_url=?,status=?,authorized_amount_cents=?,captured_amount_cents=?,released_amount_cents=?,capture_requested_cents=?,authorized_at=?,release_requested_at=?,released_at=?,capture_requested_at=?,captured_at=?,last_error=?,updated_at=? WHERE id=?`, d.ExternalID, d.DecisionExternalID, d.PaymentURL, d.Status, d.AuthorizedAmountCents, d.CapturedAmountCents, d.ReleasedAmountCents, d.CaptureRequestedCents, d.AuthorizedAt, d.ReleaseRequestedAt, d.ReleasedAt, d.CaptureRequestedAt, d.CapturedAt, d.LastError, d.UpdatedAt, d.ID)
	return err
}
