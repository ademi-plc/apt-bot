package domain

import "errors"

type Status string

const (
	PendingPayment     Status = "pending_payment"
	Paid               Status = "paid"
	AccessAvailable    Status = "access_available"
	AwaitingInspection Status = "awaiting_inspection"
	Completed          Status = "completed"
	Cancelled          Status = "cancelled"
	Expired            Status = "expired"
)

var (
	ErrInvite      = errors.New("Ссылка недействительна или недоступна")
	ErrGuestAccess = errors.New("Бронь недоступна")
	ErrForbidden   = errors.New("Действие доступно только владельцу")
	ErrNotFound    = errors.New("Запись не найдена")
	ErrConflict    = errors.New("Квартира уже забронирована на эти даты")
	ErrState       = errors.New("Действие недоступно. Откройте актуальную карточку или начните диалог заново")
	ErrDate        = errors.New("Введите корректную дату в формате ДД.ММ.ГГГГ ЧЧ:ММ")
	ErrPast        = errors.New("Заезд не может быть в прошлом")
	ErrOrder       = errors.New("Выезд должен быть строго позже заезда")
	ErrAmount      = errors.New("Введите положительную сумму в целых рублях, например 6500")
	ErrChoice      = errors.New("Выберите один из предложенных вариантов")
)

type Apartment struct {
	ID             int64
	Name, Timezone string
}
type Booking struct {
	InspectedAt, ReviewRequestAt             *int64
	AccessAvailableAt                        *int64
	StayEnded                                bool
	AccessOpen                               bool
	ID                                       int64
	Apartment                                Apartment
	CheckIn, CheckOut, AmountCents           int64
	Currency                                 string
	Status                                   Status
	PaymentExpiresAt                         *int64
	GuestTelegramID                          *int64
	HasInvite                                bool
	GuestChatID, PaidAt, ActiveMockPaymentID *int64
}
type Draft struct {
	ApartmentID                    int64
	CheckIn, CheckOut, AmountCents int64
	PaymentMinutes                 int64
	BookingID                      int64
}
type Session struct {
	UserID    int64
	Step      string
	Draft     Draft
	ExpiresAt int64
}
