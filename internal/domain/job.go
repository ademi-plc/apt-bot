package domain

type JobType string

const (
	ReviewRequestJob    JobType = "review_request"
	AccessOpenJob       JobType = "access_open"
	CheckoutReminderJob JobType = "checkout_reminder"
	CheckoutReachedJob  JobType = "checkout_reached"
)

type Job struct {
	ID, BookingID, ScheduledAt int64
	Type                       JobType
	Attempts                   int
	NotificationReady          bool
	LeaseToken                 string
}
type JobNotification struct {
	Type    JobType
	Booking Booking
	ChatID  int64
}
type JobTransaction interface {
	Booking(int64) (Booking, error)
	SetBookingStatus(int64, Status, int64) error
	SetNotificationReady(int64) error
}
