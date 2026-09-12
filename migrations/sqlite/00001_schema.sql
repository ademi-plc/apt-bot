-- +goose Up
-- All timestamps are INTEGER Unix seconds (UTC). Money is in minor units.
CREATE TABLE apartments (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    address TEXT NOT NULL,
    timezone TEXT NOT NULL DEFAULT 'Europe/Moscow',
    check_in_instructions TEXT NOT NULL,
    lockbox_code TEXT NOT NULL,
    wifi_ssid TEXT NOT NULL,
    wifi_password TEXT NOT NULL,
    house_rules TEXT NOT NULL,
    is_active INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);

CREATE TABLE apartment_faq (
    id INTEGER PRIMARY KEY,
    apartment_id INTEGER NOT NULL REFERENCES apartments(id),
    question TEXT NOT NULL,
    answer TEXT NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_apartment_faq_apartment ON apartment_faq(apartment_id, sort_order);

CREATE TABLE bookings (
    id INTEGER PRIMARY KEY,
    apartment_id INTEGER NOT NULL REFERENCES apartments(id),
    guest_telegram_id INTEGER CHECK (guest_telegram_id > 0),
    guest_chat_id INTEGER,
    check_in_at INTEGER NOT NULL,
    check_out_at INTEGER NOT NULL CHECK (check_out_at > check_in_at),
    amount_cents INTEGER NOT NULL CHECK (amount_cents > 0),
    currency TEXT NOT NULL CHECK (length(currency) = 3),
    status TEXT NOT NULL DEFAULT 'pending_payment' CHECK (status IN (
        'pending_payment', 'paid', 'access_available', 'awaiting_inspection',
        'completed', 'cancelled', 'expired'
    )),
    invite_token_hash TEXT NOT NULL UNIQUE CHECK (length(invite_token_hash) = 64 AND invite_token_hash NOT GLOB '*[^0-9a-f]*'),
    invite_expires_at INTEGER NOT NULL,
    payment_expires_at INTEGER NOT NULL,
    paid_at INTEGER,
    access_available_at INTEGER NOT NULL,
    inspected_at INTEGER,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
    CHECK ((guest_telegram_id IS NULL) = (guest_chat_id IS NULL)),
    CHECK (access_available_at <= check_in_at)
);
CREATE INDEX idx_bookings_apartment_dates ON bookings(apartment_id, check_in_at, check_out_at);
CREATE INDEX idx_bookings_guest ON bookings(guest_telegram_id);
CREATE INDEX idx_bookings_status_payment_expiry ON bookings(status, payment_expires_at);

CREATE TABLE payments (
    id INTEGER PRIMARY KEY,
    booking_id INTEGER NOT NULL REFERENCES bookings(id),
    provider TEXT NOT NULL,
    provider_payment_id TEXT,
    amount_cents INTEGER NOT NULL CHECK (amount_cents > 0),
    currency TEXT NOT NULL CHECK (length(currency) = 3),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed', 'cancelled')),
    confirmed_at INTEGER,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (provider, provider_payment_id)
);
CREATE INDEX idx_payments_booking ON payments(booking_id);
CREATE INDEX idx_payments_status ON payments(status);

CREATE TABLE scheduled_jobs (
    id INTEGER PRIMARY KEY,
    booking_id INTEGER NOT NULL REFERENCES bookings(id),
    job_type TEXT NOT NULL,
    scheduled_at INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'sent', 'failed', 'cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at INTEGER,
    last_error TEXT,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (booking_id, job_type)
);
CREATE INDEX idx_jobs_status_scheduled ON scheduled_jobs(status, scheduled_at);
CREATE INDEX idx_jobs_status_next_attempt ON scheduled_jobs(status, next_attempt_at);

CREATE TABLE dialog_sessions (
    telegram_user_id INTEGER PRIMARY KEY CHECK (telegram_user_id > 0),
    scenario TEXT NOT NULL,
    step TEXT NOT NULL,
    data TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(data)),
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX idx_dialog_sessions_expiry ON dialog_sessions(expires_at);

-- +goose Down
DROP TABLE dialog_sessions;
DROP TABLE scheduled_jobs;
DROP TABLE payments;
DROP TABLE bookings;
DROP TABLE apartment_faq;
DROP TABLE apartments;
