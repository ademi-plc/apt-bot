package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"apt-bot/internal/domain"
)

// prepareAccess scopes all updates and reads to the guest, with one request-time snapshot.
func prepareAccess(ctx context.Context, tx *sql.Tx, user, id, now, before int64) (domain.Booking, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE bookings SET access_available_at=COALESCE(access_available_at,check_in_at-?)
 WHERE guest_telegram_id=? AND (?=0 OR id=?) AND status IN ('paid','access_available')`, before, user, id, id); err != nil {
		return domain.Booking{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE bookings SET status='access_available',updated_at=?
 WHERE guest_telegram_id=? AND (?=0 OR id=?) AND status='paid'
 AND access_available_at IS NOT NULL AND access_available_at<=? AND check_out_at>?`, now, user, id, id, now, now); err != nil {
		return domain.Booking{}, err
	}
	b, err := scanBooking(tx.QueryRowContext(ctx, bookingSelect+` WHERE b.guest_telegram_id=? AND (?=0 OR b.id=?) AND `+guestCurrent+` ORDER BY b.check_in_at,b.id LIMIT 1`, user, id, id, now, now))
	if errors.Is(err, domain.ErrNotFound) {
		b, err = scanBooking(tx.QueryRowContext(ctx, bookingSelect+` WHERE b.guest_telegram_id=? AND (?=0 OR b.id=?) AND b.check_out_at<=? AND b.status IN ('paid','access_available','awaiting_inspection','completed') ORDER BY b.check_out_at DESC,b.id DESC LIMIT 1`, user, id, id, now))
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Booking{}, domain.ErrGuestAccess
		}
		if err == nil {
			b.StayEnded = true
		}
	}
	if err != nil {
		return domain.Booking{}, err
	}
	b.AccessOpen = b.Status == domain.AccessAvailable && b.AccessAvailableAt != nil && now >= *b.AccessAvailableAt && now < b.CheckOut
	return b, nil
}
func (s *OwnerStore) AccessBooking(ctx context.Context, user, id, now, before int64) (domain.Booking, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Booking{}, err
	}
	defer tx.Rollback()
	b, err := prepareAccess(ctx, tx, user, id, now, before)
	if err != nil {
		return domain.Booking{}, err
	}
	return b, tx.Commit()
}
func (s *OwnerStore) StayDetails(ctx context.Context, user, id, now, before int64, section domain.AccessSection) (domain.StayDetails, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.StayDetails{}, err
	}
	defer tx.Rollback()
	b, err := prepareAccess(ctx, tx, user, id, now, before)
	if err != nil {
		return domain.StayDetails{}, err
	}
	if !b.AccessOpen {
		return domain.StayDetails{}, domain.ErrGuestAccess
	}
	var details domain.StayDetails
	// Only the requested fields are loaded, after authorization, in the same transaction.
	switch section {
	case domain.AddressSection:
		err = tx.QueryRowContext(ctx, "SELECT address FROM apartments WHERE id=?", b.Apartment.ID).Scan(&details.Address)
	case domain.CheckinSection:
		err = tx.QueryRowContext(ctx, "SELECT check_in_instructions,lockbox_code FROM apartments WHERE id=?", b.Apartment.ID).Scan(&details.Instructions, &details.LockboxCode)
	case domain.WiFiSection:
		err = tx.QueryRowContext(ctx, "SELECT wifi_ssid,wifi_password FROM apartments WHERE id=?", b.Apartment.ID).Scan(&details.SSID, &details.Password)
	case domain.RulesSection:
		err = tx.QueryRowContext(ctx, "SELECT house_rules FROM apartments WHERE id=?", b.Apartment.ID).Scan(&details.Rules)
	case domain.FAQSection:
		var rows *sql.Rows
		rows, err = tx.QueryContext(ctx, "SELECT question,answer FROM apartment_faq WHERE apartment_id=? ORDER BY sort_order,id", b.Apartment.ID)
		if err == nil {
			for rows.Next() {
				var faq domain.FAQ
				if err = rows.Scan(&faq.Question, &faq.Answer); err != nil {
					break
				}
				details.FAQ = append(details.FAQ, faq)
			}
			if err == nil {
				err = rows.Err()
			}
			rows.Close()
		}
	default:
		return domain.StayDetails{}, domain.ErrGuestAccess
	}
	if err != nil {
		return domain.StayDetails{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.StayDetails{}, err
	}
	return details, nil
}
