package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"apt-bot/internal/domain"
)

const MaxJobAttempts = 5
const JobLease = time.Minute * 2

type JobStorage interface {
	ClaimJob(context.Context, int64, string, int64, int) (*domain.Job, error)
	PrepareJob(context.Context, domain.Job, int64, func(domain.JobTransaction) error) error
	FinishJob(context.Context, domain.Job, string, *int64, string, int64) error
	RecoverJobs(context.Context, int64, int64) error
}
type Notifier interface {
	Notify(context.Context, domain.JobNotification) error
}
type Jobs struct {
	store    JobStorage
	notifier Notifier
	ownerID  int64
	now      func() time.Time
}

func NewJobs(store JobStorage, notifier Notifier, ownerID int64, now func() time.Time) *Jobs {
	if now == nil {
		now = time.Now
	}
	return &Jobs{store: store, notifier: notifier, ownerID: ownerID, now: now}
}
func (s *Jobs) ProcessNext(ctx context.Context) (bool, error) {
	job, err := s.store.ClaimJob(ctx, s.now().Unix(), rand.Text(), int64(JobLease/time.Second), MaxJobAttempts)
	if err != nil || job == nil {
		return false, err
	}
	var notice *domain.JobNotification
	err = s.store.PrepareJob(ctx, *job, s.now().Unix(), func(tx domain.JobTransaction) error {
		b, err := tx.Booking(job.BookingID)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		send := false
		chat := int64(0)
		switch job.Type {
		case domain.ReviewRequestJob:
			if b.Status != domain.Completed || b.InspectedAt == nil || b.GuestTelegramID == nil || b.GuestChatID == nil || *b.GuestTelegramID <= 0 || *b.GuestChatID <= 0 {
				return nil
			}
			send = true
			chat = *b.GuestChatID
		case domain.AccessOpenJob:
			if b.AccessAvailableAt == nil || now < *b.AccessAvailableAt || now >= b.CheckOut {
				return nil
			}
			if b.Status == domain.Paid {
				if err := tx.SetBookingStatus(b.ID, domain.AccessAvailable, now); err != nil {
					return err
				}
				b.Status = domain.AccessAvailable
				send = true
			} else if b.Status == domain.AccessAvailable && job.NotificationReady {
				send = true
			}
			if b.GuestChatID != nil {
				chat = *b.GuestChatID
			}
		case domain.CheckoutReminderJob:
			if now >= b.CheckOut || (b.Status != domain.Paid && b.Status != domain.AccessAvailable) {
				return nil
			}
			send = true
			if b.GuestChatID != nil {
				chat = *b.GuestChatID
			}
		case domain.CheckoutReachedJob:
			if now < b.CheckOut {
				return nil
			}
			if b.Status == domain.Paid || b.Status == domain.AccessAvailable {
				if err := tx.SetBookingStatus(b.ID, domain.AwaitingInspection, now); err != nil {
					return err
				}
				b.Status = domain.AwaitingInspection
				send = true
			} else if b.Status == domain.AwaitingInspection && job.NotificationReady {
				send = true
			}
			chat = s.ownerID
		}
		if send && chat != 0 {
			if err := tx.SetNotificationReady(job.ID); err != nil {
				return err
			}
			notice = &domain.JobNotification{Type: job.Type, Booking: b, ChatID: chat}
		}
		return nil
	})
	if err == nil && notice != nil {
		// This timeout is shorter than the lease. Notifiers must honour context cancellation.
		sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = s.notifier.Notify(sendCtx, *notice)
		cancel()
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	} // Lease recovery handles interrupted work.
	status := "sent"
	var next *int64
	message := ""
	if err != nil {
		// Telegram errors may include request URLs or contents. Persist only the error type.
		message = fmt.Sprintf("job delivery/processing error (%T)", err)
		status = "failed"
		if job.Attempts < MaxJobAttempts {
			status = "pending"
			value := s.now().Unix() + int64(30*(1<<(job.Attempts-1)))
			next = &value
		}
	}
	return true, s.store.FinishJob(ctx, *job, status, next, message, s.now().Unix())
}

func RecoverJobs(ctx context.Context, store JobStorage, policy AccessOptions) error {
	return store.RecoverJobs(ctx, int64(policy.BeforeCheckin/time.Second), int64(policy.CheckoutReminderBefore/time.Second))
}
