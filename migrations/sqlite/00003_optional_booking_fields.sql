-- +goose Up
-- Preserve children while rebuilding their referenced parent in one goose transaction.
CREATE TEMP TABLE saved_payments AS SELECT * FROM payments;
CREATE TEMP TABLE saved_jobs AS SELECT * FROM scheduled_jobs;
CREATE TEMP TABLE saved_bookings AS SELECT * FROM bookings;
DROP TABLE scheduled_jobs;
DROP TABLE payments;
DROP TABLE bookings;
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
    invite_token_hash TEXT UNIQUE CHECK (length(invite_token_hash) = 64 AND invite_token_hash NOT GLOB '*[^0-9a-f]*'),
    invite_expires_at INTEGER,
    payment_expires_at INTEGER,
    paid_at INTEGER,
    access_available_at INTEGER,
    inspected_at INTEGER,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
    CHECK ((guest_telegram_id IS NULL) = (guest_chat_id IS NULL)),
    CHECK (access_available_at <= check_in_at)
);
CREATE INDEX idx_bookings_apartment_dates ON bookings(apartment_id, check_in_at, check_out_at);
CREATE INDEX idx_bookings_guest ON bookings(guest_telegram_id);
CREATE INDEX idx_bookings_status_payment_expiry ON bookings(status, payment_expires_at);

INSERT INTO bookings SELECT * FROM saved_bookings;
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

INSERT INTO payments SELECT * FROM saved_payments;
INSERT INTO scheduled_jobs SELECT * FROM saved_jobs;
DROP TABLE saved_payments;
DROP TABLE saved_jobs;
DROP TABLE saved_bookings;

-- +goose Down
-- Rollback requires all formerly mandatory fields to be populated; otherwise it fails atomically.
-- Preserve children while rebuilding their referenced parent in one goose transaction.
CREATE TEMP TABLE saved_payments AS SELECT * FROM payments;
CREATE TEMP TABLE saved_jobs AS SELECT * FROM scheduled_jobs;
CREATE TEMP TABLE saved_bookings AS SELECT * FROM bookings;
DROP TABLE scheduled_jobs;
DROP TABLE payments;
DROP TABLE bookings;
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

INSERT INTO bookings SELECT * FROM saved_bookings;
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

INSERT INTO payments SELECT * FROM saved_payments;
INSERT INTO scheduled_jobs SELECT * FROM saved_jobs;
DROP TABLE saved_payments;
DROP TABLE saved_jobs;
DROP TABLE saved_bookings;
