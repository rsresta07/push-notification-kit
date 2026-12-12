package notify

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Service is what the rest of your app calls.
//
//	Direct send (no record, immediate):     SendNow / SendToUser
//	Recorded send (inbox + retry + dedupe): Notify  (the dispatcher delivers it)
//	Scheduled send:                         Notify with SendAfter in the future
type Service struct {
	repo   *Repository
	sender Pusher
}

func NewService(repo *Repository, sender Pusher) *Service {
	return &Service{repo: repo, sender: sender}
}

func (s *Service) Enabled() bool { return s.sender.Enabled() }

// ---- device registration ----------------------------------------------------------------------------

type SubscribeInput struct {
	Token      string `json:"token" binding:"required,max=4096"`
	DeviceType string `json:"device_type" binding:"max=40"`
}

func (s *Service) Subscribe(ctx context.Context, userID uuid.UUID, userAgent string, in SubscribeInput) error {
	token := strings.TrimSpace(in.Token)
	if token == "" {
		return errors.New("token is required")
	}
	t := &PushToken{UserID: userID, Token: token, DeviceType: in.DeviceType}
	if t.DeviceType == "" {
		t.DeviceType = "web"
	}
	if userAgent != "" {
		t.UserAgent = &userAgent
	}
	return s.repo.UpsertToken(ctx, t)
}

func (s *Service) Unsubscribe(ctx context.Context, userID uuid.UUID, token string) error {
	return s.repo.DeleteToken(ctx, userID, strings.TrimSpace(token))
}

func (s *Service) DeviceCount(ctx context.Context, userID uuid.UUID) (int64, error) {
	return s.repo.CountTokens(ctx, userID)
}

// ---- direct sending ---------------------------------------------------------------------------------

// SendNow pushes msg to every device of the given users right away, without storing anything.
// Many users -> one multicast call per 500 devices. Use it for live events (a chat message, an alert).
// Failures are logged and counted in the result, never returned: a notification must not fail the
// request that caused it.
func (s *Service) SendNow(ctx context.Context, userIDs []uuid.UUID, msg Message) SendResult {
	tokens, err := s.repo.TokensForUsers(ctx, userIDs)
	if err != nil || len(tokens) == 0 {
		return SendResult{}
	}
	list := make([]string, 0, len(tokens))
	for _, t := range tokens {
		list = append(list, t.Token)
	}
	return s.sender.SendToTokens(ctx, list, msg)
}

func (s *Service) SendToUser(ctx context.Context, userID uuid.UUID, msg Message) SendResult {
	return s.SendNow(ctx, []uuid.UUID{userID}, msg)
}

// ---- recorded / scheduled sending -------------------------------------------------------------------

// NotifyInput creates an inbox entry that the dispatcher pushes.
type NotifyInput struct {
	UserID   uuid.UUID
	Category string
	Message  Message
	// DedupeKey makes the call idempotent per recipient, e.g. "due:invoice-42:3d:<userID>".
	// Leave empty for one-off messages.
	DedupeKey string
	// SendAfter schedules the push. Zero means as soon as the dispatcher runs.
	SendAfter time.Time
}

// Notify records a notification. It answers false when DedupeKey was already used (nothing new stored).
func (s *Service) Notify(ctx context.Context, in NotifyInput) (bool, error) {
	n := &Notification{
		UserID:    in.UserID,
		Category:  orDefault(in.Category, "general"),
		Title:     in.Message.Title,
		Body:      in.Message.Body,
		URL:       orDefault(in.Message.URL, "/"),
		Tag:       in.Message.Tag,
		Data:      in.Message.Data,
		SendAfter: in.SendAfter,
	}
	if in.DedupeKey != "" {
		k := in.DedupeKey
		n.DedupeKey = &k
	}
	return s.repo.Enqueue(ctx, n)
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// Cancel stops queued (not yet sent) notifications whose DedupeKey starts with prefix.
func (s *Service) Cancel(ctx context.Context, prefix string) (int64, error) {
	return s.repo.CancelPending(ctx, prefix)
}
