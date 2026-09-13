package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"apt-bot/internal/domain"
)

type OwnerStore struct{ db *sql.DB }

func NewOwnerStore(db *sql.DB) *OwnerStore { return &OwnerStore{db: db} }
func (s *OwnerStore) Apartments(ctx context.Context) ([]domain.Apartment, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, timezone FROM apartments WHERE is_active=1 ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.Apartment
	for rows.Next() {
		var a domain.Apartment
		if err := rows.Scan(&a.ID, &a.Name, &a.Timezone); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
func (s *OwnerStore) Session(ctx context.Context, user int64) (*domain.Session, error) {
	var d domain.Session
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT telegram_user_id, step, data, expires_at FROM dialog_sessions WHERE telegram_user_id=? AND scenario='owner_booking'", user).Scan(&d.UserID, &d.Step, &data, &d.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(data), &d.Draft)
	return &d, err
}
func (s *OwnerStore) SaveSession(ctx context.Context, d domain.Session) error {
	data, err := json.Marshal(d.Draft)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO dialog_sessions (telegram_user_id,scenario,step,data,expires_at) VALUES (?,'owner_booking',?,?,?)
 ON CONFLICT(telegram_user_id) DO UPDATE SET scenario=excluded.scenario,step=excluded.step,data=excluded.data,expires_at=excluded.expires_at,updated_at=unixepoch()`, d.UserID, d.Step, string(data), d.ExpiresAt)
	return err
}
func (s *OwnerStore) DeleteSession(ctx context.Context, user int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM dialog_sessions WHERE telegram_user_id=?", user)
	return err
}

const bookingSelect = `SELECT b.id,a.id,a.name,a.timezone,b.check_in_at,b.check_out_at,b.amount_cents,b.currency,b.status,b.payment_expires_at,b.guest_telegram_id,b.invite_token_hash IS NOT NULL,b.guest_chat_id,b.paid_at,b.access_available_at,b.inspected_at,(SELECT scheduled_at FROM scheduled_jobs WHERE booking_id=b.id AND job_type='review_request'),(SELECT p.id FROM payments p WHERE p.booking_id=b.id AND p.provider='mock' AND p.status='pending' AND p.provider_payment_id IS NOT NULL ORDER BY p.id LIMIT 1) FROM bookings b JOIN apartments a ON a.id=b.apartment_id`

type scanner interface{ Scan(...any) error }

func scanBooking(row scanner) (domain.Booking, error) {
	var b domain.Booking
	err := row.Scan(&b.ID, &b.Apartment.ID, &b.Apartment.Name, &b.Apartment.Timezone, &b.CheckIn, &b.CheckOut, &b.AmountCents, &b.Currency, &b.Status, &b.PaymentExpiresAt, &b.GuestTelegramID, &b.HasInvite, &b.GuestChatID, &b.PaidAt, &b.AccessAvailableAt, &b.InspectedAt, &b.ReviewRequestAt, &b.ActiveMockPaymentID)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return b, err
}
func (s *OwnerStore) Booking(ctx context.Context, id int64) (domain.Booking, error) {
	return scanBooking(s.db.QueryRowContext(ctx, bookingSelect+" WHERE b.id=?", id))
}
func (s *OwnerStore) Bookings(ctx context.Context, offset int) ([]domain.Booking, error) {
	return s.bookingList(ctx, offset, "'pending_payment','paid','access_available'")
}
func (s *OwnerStore) History(ctx context.Context, offset int) ([]domain.Booking, error) {
	return s.bookingList(ctx, offset, "'completed','cancelled','expired'")
}

// statuses consists only of the fixed SQL literals supplied above.
func (s *OwnerStore) bookingList(ctx context.Context, offset int, statuses string) ([]domain.Booking, error) {
	rows, err := s.db.QueryContext(ctx, bookingSelect+" WHERE b.status IN ("+statuses+") ORDER BY b.check_in_at,b.id LIMIT 10 OFFSET ?", offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.Booking
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}

// The initial write takes SQLite's writer lock before reading the session or checking overlap.
// Insertion and consuming the confirmation session commit together, preventing duplicate confirms.
func (s *OwnerStore) Create(ctx context.Context, d domain.Session, now int64, hash string) (domain.Booking, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Booking{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE dialog_sessions SET updated_at=updated_at WHERE telegram_user_id=?", d.UserID); err != nil {
		return domain.Booking{}, err
	}
	raw, _ := json.Marshal(d.Draft)
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM dialog_sessions WHERE telegram_user_id=? AND scenario='owner_booking' AND step='confirm' AND data=? AND expires_at>?", d.UserID, string(raw), now).Scan(&count); err != nil {
		return domain.Booking{}, err
	}
	if count != 1 {
		return domain.Booking{}, domain.ErrState
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM apartments WHERE id=? AND is_active=1", d.Draft.ApartmentID).Scan(&count); err != nil {
		return domain.Booking{}, err
	}
	if count != 1 {
		return domain.Booking{}, domain.ErrNotFound
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM bookings WHERE apartment_id=? AND status IN ('pending_payment','paid','access_available','awaiting_inspection') AND check_in_at < ? AND check_out_at > ?`, d.Draft.ApartmentID, d.Draft.CheckOut, d.Draft.CheckIn).Scan(&count); err != nil {
		return domain.Booking{}, err
	}
	if count > 0 {
		return domain.Booking{}, domain.ErrConflict
	}
	var expires *int64
	if d.Draft.PaymentMinutes > 0 {
		v := now + d.Draft.PaymentMinutes*60
		expires = &v
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO bookings(apartment_id,check_in_at,check_out_at,amount_cents,currency,status,payment_expires_at,created_at,updated_at,invite_token_hash) VALUES (?,?,?,?,'RUB','pending_payment',?,?,?,?)`, d.Draft.ApartmentID, d.Draft.CheckIn, d.Draft.CheckOut, d.Draft.AmountCents, expires, now, now, hash)
	if err != nil {
		return domain.Booking{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.Booking{}, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM dialog_sessions WHERE telegram_user_id=?", d.UserID); err != nil {
		return domain.Booking{}, err
	}
	b, err := scanBooking(tx.QueryRowContext(ctx, bookingSelect+" WHERE b.id=?", id))
	if err != nil {
		return b, err
	}
	return b, tx.Commit()
}
func (s *OwnerStore) CancelBooking(ctx context.Context, user, id, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE bookings SET status='cancelled',updated_at=? WHERE id=? AND status='pending_payment' AND EXISTS(SELECT 1 FROM dialog_sessions WHERE telegram_user_id=? AND scenario='owner_booking' AND step='cancel_booking' AND json_extract(data,'$.BookingID')=? AND expires_at>?)`, now, id, user, id, now)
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
	if _, err = tx.ExecContext(ctx, "DELETE FROM dialog_sessions WHERE telegram_user_id=?", user); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *OwnerStore) Inspections(ctx context.Context, offset int) ([]domain.Booking, error) {
	rows, err := s.db.QueryContext(ctx, bookingSelect+" WHERE b.status='awaiting_inspection' ORDER BY b.check_out_at,b.id LIMIT 10 OFFSET ?", offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.Booking
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}
