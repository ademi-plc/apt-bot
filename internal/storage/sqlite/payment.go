package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"apt-bot/internal/domain"
)

type paymentTx struct {
	ctx context.Context
	tx  *sql.Tx
}

func (s *OwnerStore) PaymentTransaction(ctx context.Context, fn func(domain.PaymentTransaction) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Lock before all reads, including on an empty payments table.
	if _, err := tx.ExecContext(ctx, "UPDATE payments SET updated_at=updated_at WHERE 0"); err != nil {
		return err
	}
	if err := fn(&paymentTx{ctx: ctx, tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}
func (t *paymentTx) Booking(id int64) (domain.Booking, error) {
	return scanBooking(t.tx.QueryRowContext(t.ctx, bookingSelect+" WHERE b.id=?", id))
}

const paymentSelect = "SELECT id,booking_id,provider,COALESCE(provider_payment_id,''),amount_cents,currency,status,confirmed_at,payment_url FROM payments"

func scanPayment(s scanner) (domain.Payment, error) {
	var p domain.Payment
	err := s.Scan(&p.ID, &p.BookingID, &p.Provider, &p.ExternalID, &p.AmountCents, &p.Currency, &p.Status, &p.ConfirmedAt, &p.PaymentURL)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return p, err
}
func (t *paymentTx) Payment(id int64) (domain.Payment, error) {
	return scanPayment(t.tx.QueryRowContext(t.ctx, paymentSelect+" WHERE id=?", id))
}
func (t *paymentTx) ExternalPayment(provider, id string) (domain.Payment, error) {
	return scanPayment(t.tx.QueryRowContext(t.ctx, paymentSelect+" WHERE provider=? AND provider_payment_id=?", provider, id))
}
func (t *paymentTx) PendingPayment(id int64, provider string) (domain.Payment, error) {
	return scanPayment(t.tx.QueryRowContext(t.ctx, paymentSelect+" WHERE booking_id=? AND provider=? AND status='pending' ORDER BY id LIMIT 1", id, provider))
}
func (t *paymentTx) InsertPayment(p domain.Payment) (domain.Payment, error) {
	r, err := t.tx.ExecContext(t.ctx, "INSERT INTO payments(booking_id,provider,amount_cents,currency,status) VALUES(?,?,?,?,'pending')", p.BookingID, p.Provider, p.AmountCents, p.Currency)
	if err != nil {
		return p, err
	}
	p.ID, err = r.LastInsertId()
	return p, err
}
func (t *paymentTx) SavePayment(p domain.Payment) error {
	_, err := t.tx.ExecContext(t.ctx, "UPDATE payments SET provider_payment_id=NULLIF(?,''),status=?,confirmed_at=?,payment_url=?,updated_at=unixepoch() WHERE id=?", p.ExternalID, p.Status, p.ConfirmedAt, p.PaymentURL, p.ID)
	return err
}
func (t *paymentTx) MarkPaid(id, now, accessAt int64) error {
	_, err := t.tx.ExecContext(t.ctx, "UPDATE bookings SET status='paid',paid_at=?,updated_at=?,access_available_at=COALESCE(access_available_at,?) WHERE id=?", now, now, accessAt, id)
	return err
}
func (t *paymentTx) Expire(id, now int64) error {
	if _, err := t.tx.ExecContext(t.ctx, "UPDATE bookings SET status='expired',updated_at=? WHERE id=? AND status='pending_payment'", now, id); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(t.ctx, "UPDATE payments SET status='cancelled',updated_at=? WHERE booking_id=? AND status='pending'", now, id)
	return err
}
