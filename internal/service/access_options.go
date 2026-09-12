package service

import "time"

// AccessOptions supplies the access policy and an injectable clock. No sleeps are needed in tests.
type AccessOptions struct {
	BeforeCheckin          time.Duration
	ReviewRequestDelay     time.Duration
	CheckoutReminderBefore time.Duration
	Now                    func() time.Time
}

func accessOptions(options []AccessOptions) AccessOptions {
	result := AccessOptions{BeforeCheckin: 2 * time.Hour, CheckoutReminderBefore: time.Hour, ReviewRequestDelay: 2 * time.Hour, Now: time.Now}
	if len(options) > 0 {
		result = options[0]
		if result.Now == nil {
			result.Now = time.Now
		}
	}
	return result
}
