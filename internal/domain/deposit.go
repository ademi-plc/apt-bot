package domain

import (
	"errors"
)

type DepositStatus string

const (
	DepositRequested         DepositStatus = "requested"
	DepositAuthorized        DepositStatus = "authorized"
	DepositReleasePending    DepositStatus = "release_pending"
	DepositCapturePending    DepositStatus = "capture_pending"
	DepositReleased          DepositStatus = "released"
	DepositCaptured          DepositStatus = "captured"
	DepositPartiallyCaptured DepositStatus = "partially_captured"
	DepositFailed            DepositStatus = "failed"
	DepositExpired           DepositStatus = "expired"
)

var ErrDeposit = errors.New("deposit state or amount is invalid")
var ErrDepositDeadline = errors.New("deposit decision deadline has not arrived")

type Deposit struct {
	ID, BookingID                                                                                       int64
	Provider, ExternalID, OperationKey, DecisionExternalID, PaymentURL                                  string
	AmountCents, AuthorizedAmountCents, CapturedAmountCents, ReleasedAmountCents, CaptureRequestedCents int64
	Currency                                                                                            string
	Status                                                                                              DepositStatus
	RequestedAt, ReleaseDeadlineAt, CreatedAt, UpdatedAt                                                int64
	AuthorizedAt, ReleaseRequestedAt, ReleasedAt, CaptureRequestedAt, CapturedAt                        *int64
	LastError                                                                                           string
}

func (d Deposit) Settled() bool {
	return d.Status == DepositReleased || d.Status == DepositCaptured || d.Status == DepositPartiallyCaptured
}
func ValidDepositTransition(from, to DepositStatus) bool {
	switch from {
	case DepositRequested:
		return to == DepositAuthorized || to == DepositFailed || to == DepositExpired
	case DepositAuthorized:
		return to == DepositReleasePending || to == DepositCapturePending
	case DepositReleasePending:
		return to == DepositReleased
	case DepositCapturePending:
		return to == DepositCaptured || to == DepositPartiallyCaptured
	}
	return false
}

type DepositTransaction interface {
	Booking(int64) (Booking, error)
	Deposit(int64) (Deposit, error) // lookup by booking ID
	InsertDeposit(Deposit) (Deposit, error)
	SaveDeposit(Deposit) error
}
