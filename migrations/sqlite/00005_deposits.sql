-- +goose Up
-- Persist checkout redirects so retrying a stay payment returns the same provider result.
ALTER TABLE payments ADD COLUMN payment_url TEXT NOT NULL DEFAULT '';
CREATE TABLE deposits (
 id INTEGER PRIMARY KEY,
 booking_id INTEGER NOT NULL UNIQUE REFERENCES bookings(id),
 provider TEXT NOT NULL CHECK(length(provider)>0),
 provider_deposit_id TEXT,
 operation_key TEXT NOT NULL UNIQUE,
 decision_external_id TEXT NOT NULL DEFAULT '',
 payment_url TEXT NOT NULL DEFAULT '',
 amount_cents INTEGER NOT NULL CHECK(typeof(amount_cents)='integer' AND amount_cents>0),
 currency TEXT NOT NULL CHECK(currency='RUB'),
 status TEXT NOT NULL CHECK(status IN ('requested','authorized','release_pending','capture_pending','released','captured','partially_captured','failed','expired')),
 authorized_amount_cents INTEGER NOT NULL DEFAULT 0 CHECK(typeof(authorized_amount_cents)='integer' AND authorized_amount_cents>=0 AND authorized_amount_cents<=amount_cents),
 captured_amount_cents INTEGER NOT NULL DEFAULT 0 CHECK(typeof(captured_amount_cents)='integer' AND captured_amount_cents>=0 AND captured_amount_cents<=authorized_amount_cents),
 released_amount_cents INTEGER NOT NULL DEFAULT 0 CHECK(typeof(released_amount_cents)='integer' AND released_amount_cents>=0 AND released_amount_cents<=authorized_amount_cents-captured_amount_cents),
 capture_requested_cents INTEGER NOT NULL DEFAULT 0 CHECK(typeof(capture_requested_cents)='integer' AND capture_requested_cents>=0 AND capture_requested_cents<=authorized_amount_cents),
 requested_at INTEGER NOT NULL,
 authorized_at INTEGER,
 release_deadline_at INTEGER NOT NULL,
 release_requested_at INTEGER,
 released_at INTEGER,
 capture_requested_at INTEGER,
 captured_at INTEGER,
 last_error TEXT NOT NULL DEFAULT '',
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 UNIQUE(provider,provider_deposit_id),
 CHECK(status NOT IN ('authorized','release_pending','capture_pending','released','captured','partially_captured') OR (provider_deposit_id IS NOT NULL AND length(provider_deposit_id)>0 AND authorized_at IS NOT NULL AND authorized_amount_cents>0)),
 CHECK(status!='released' OR (captured_amount_cents=0 AND released_amount_cents=authorized_amount_cents AND released_at IS NOT NULL)),
 CHECK(status NOT IN ('captured','partially_captured') OR (captured_amount_cents>0 AND captured_at IS NOT NULL AND captured_amount_cents+released_amount_cents=authorized_amount_cents)),
 CHECK(status!='captured' OR captured_amount_cents=authorized_amount_cents),
 CHECK(status!='partially_captured' OR (captured_amount_cents<authorized_amount_cents AND released_at IS NOT NULL))
);
CREATE INDEX deposits_due_idx ON deposits(status,release_deadline_at);
-- +goose Down
DROP TABLE deposits;
ALTER TABLE payments DROP COLUMN payment_url;
