package notify

import (
	"context"

	"github.com/google/uuid"
)

// Audience resolves "who" at send time: everyone with a permission, everyone in a group, every member of
// an account. Implement it with your own query; the module stays ignorant of your roles.
//
//	owners := func(ctx context.Context) ([]uuid.UUID, error) { /* SELECT id FROM users WHERE role = 'owner' */ }
type Audience func(ctx context.Context) ([]uuid.UUID, error)

// SendToAudience pushes immediately (no record) to every device of every user the audience returns.
func (s *Service) SendToAudience(ctx context.Context, a Audience, msg Message) (SendResult, error) {
	ids, err := a(ctx)
	if err != nil {
		return SendResult{}, err
	}
	return s.SendNow(ctx, ids, msg), nil
}

// NotifyAudience records one notification per user the audience returns (inbox + retry + dedupe). When
// in.DedupeKey is set, the user id is appended so each person gets exactly one. It answers how many were new.
func (s *Service) NotifyAudience(ctx context.Context, a Audience, in NotifyInput) (int, error) {
	ids, err := a(ctx)
	if err != nil {
		return 0, err
	}
	created := 0
	for _, id := range ids {
		one := in
		one.UserID = id
		if in.DedupeKey != "" {
			one.DedupeKey = in.DedupeKey + ":" + id.String()
		}
		ok, err := s.Notify(ctx, one)
		if err != nil {
			return created, err
		}
		if ok {
			created++
		}
	}
	return created, nil
}
