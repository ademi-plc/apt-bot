package domain

import "errors"

var ErrPayment = errors.New("Платёж недоступен или не соответствует бронированию")
var ErrPaymentExpired = errors.New("Срок оплаты истёк. Бронь больше не активна")

type Payment struct {
	PaymentURL                             string
	ID, BookingID, AmountCents             int64
	Provider, ExternalID, Currency, Status string
	ConfirmedAt                            *int64
}

// PaymentTransaction is the small set of storage operations used by the payment lifecycle.
// Its implementation holds the database writer lock for the entire callback.
type PaymentTransaction interface {
	EnsureJobs(int64, int64, int64) error
	Booking(int64) (Booking, error)
	Payment(int64) (Payment, error)
	ExternalPayment(string, string) (Payment, error)
	PendingPayment(int64, string) (Payment, error)
	InsertPayment(Payment) (Payment, error)
	SavePayment(Payment) error
	MarkPaid(int64, int64, int64) error
	Expire(int64, int64) error
}
