package sqlite

import (
	"apt-bot/internal/domain"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

func (s *OwnerStore) ApartmentSettings(ctx context.Context) ([]domain.ApartmentSettings, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,timezone,address,check_in_instructions,lockbox_code,wifi_ssid,wifi_password,house_rules,is_active FROM apartments ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.ApartmentSettings
	for rows.Next() {
		var a domain.ApartmentSettings
		if err := rows.Scan(&a.ID, &a.Name, &a.Timezone, &a.Address, &a.Instructions, &a.LockboxCode, &a.SSID, &a.Password, &a.Rules, &a.Active); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
func (s *OwnerStore) ManagedFAQs(ctx context.Context, id int64) ([]domain.ManagedFAQ, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,apartment_id,question,answer FROM apartment_faq WHERE apartment_id=? ORDER BY sort_order,id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ManagedFAQ
	for rows.Next() {
		var f domain.ManagedFAQ
		if err := rows.Scan(&f.ID, &f.ApartmentID, &f.Question, &f.Answer); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
func (s *OwnerStore) ApartmentSession(ctx context.Context, user int64) (*domain.ApartmentSession, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM dialog_sessions WHERE telegram_user_id=? AND scenario='apartment_management'`, user).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var d domain.ApartmentSession
	err = json.Unmarshal([]byte(raw), &d)
	return &d, err
}
func (s *OwnerStore) SaveApartmentSession(ctx context.Context, d domain.ApartmentSession) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO dialog_sessions(telegram_user_id,scenario,step,data,expires_at) VALUES (?,'apartment_management',?,?,?) ON CONFLICT(telegram_user_id) DO UPDATE SET scenario=excluded.scenario,step=excluded.step,data=excluded.data,expires_at=excluded.expires_at,updated_at=unixepoch()`, d.UserID, d.Step, string(raw), d.ExpiresAt)
	return err
}

// Consume confirmation and mutate in the same write transaction. A stale button cannot repeat a change.
func (s *OwnerStore) ApplyApartmentSession(ctx context.Context, d domain.ApartmentSession, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM dialog_sessions WHERE telegram_user_id=? AND scenario='apartment_management' AND data=? AND expires_at>?`, d.UserID, string(raw), now)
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
	switch d.Field {
	case "faq_add":
		res, err = tx.ExecContext(ctx, `INSERT INTO apartment_faq(apartment_id,question,answer) VALUES (?,?,?)`, d.ApartmentID, d.Question, d.Value)
	case "faq_edit":
		res, err = tx.ExecContext(ctx, `UPDATE apartment_faq SET question=?,answer=? WHERE id=? AND apartment_id=?`, d.Question, d.Value, d.FAQID, d.ApartmentID)
	case "faq_delete":
		res, err = tx.ExecContext(ctx, `DELETE FROM apartment_faq WHERE id=? AND apartment_id=?`, d.FAQID, d.ApartmentID)
	default:
		column, ok := domain.ApartmentColumns[d.Field]
		if !ok {
			return domain.ErrChoice
		}
		res, err = tx.ExecContext(ctx, `UPDATE apartments SET `+column+`=?,updated_at=? WHERE id=?`, d.Value, now, d.ApartmentID)
	}
	if err != nil {
		return err
	}
	n, err = res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrNotFound
	}
	return tx.Commit()
}
