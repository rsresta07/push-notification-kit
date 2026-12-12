package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/messaging"
	"google.golang.org/api/option"
)

// Pusher is the part of the sender the rest of the module needs. Implement it to replace FCM (OneSignal, raw
// Web Push with VAPID, a fake in tests); Service and Dispatcher depend only on this.
type Pusher interface {
	Enabled() bool
	SendToTokens(ctx context.Context, tokens []string, msg Message) SendResult
}

var _ Pusher = (*Sender)(nil)

// Sender talks to Firebase Cloud Messaging. Without credentials Enabled() is false and every send is a no-op,
// so local development works without Firebase (both styles behave the same way).
type Sender struct {
	client *messaging.Client
	cfg    Config
	repo   *Repository
}

// NewSender starts the Firebase Admin SDK. It never returns an error for "not configured": check Enabled().
func NewSender(ctx context.Context, cfg Config, repo *Repository) *Sender {
	s := &Sender{cfg: cfg, repo: repo}

	var opts []option.ClientOption
	switch {
	case cfg.ServiceAccountJSON != "":
		opts = append(opts, option.WithCredentialsJSON([]byte(cfg.ServiceAccountJSON)))
	case cfg.CredentialsFile != "":
		opts = append(opts, option.WithCredentialsFile(cfg.CredentialsFile))
	default:
		slog.Warn("notify: no Firebase credentials (FIREBASE_SERVICE_ACCOUNT); push is disabled")
		return s
	}
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: cfg.ProjectID}, opts...)
	if err != nil {
		slog.Error("notify: firebase app", "error", err)
		return s
	}
	client, err := app.Messaging(ctx)
	if err != nil {
		slog.Error("notify: firebase messaging", "error", err)
		return s
	}
	s.client = client
	return s
}

func (s *Sender) Enabled() bool { return s != nil && s.client != nil }

// SendToTokens delivers one message to many devices and prunes the ones FCM says are gone.
//
//   - One token  -> client.Send            (Compact style: one call, simple error handling)
//   - Many tokens -> SendEachForMulticast  (Rich style: up to 500 per call, one HTTP request per batch)
//
// It never panics and never returns an error for a single bad device: read SendResult.
func (s *Sender) SendToTokens(ctx context.Context, tokens []string, msg Message) SendResult {
	var res SendResult
	if !s.Enabled() || len(tokens) == 0 {
		return res
	}
	tokens = unique(tokens)
	data := s.dataMap(msg)

	if len(tokens) == 1 {
		m := s.build(msg, data)
		m.Token = tokens[0]
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		id, err := s.client.Send(cctx, m)
		if err != nil {
			pruned := s.handleError(ctx, tokens[0], err)
			res.Failure, res.Pruned = 1, pruned
			res.Outcomes = append(res.Outcomes, Outcome{Token: tokens[0], Err: err.Error(), Pruned: pruned > 0})
		} else {
			res.Success = 1
			res.Outcomes = append(res.Outcomes, Outcome{Token: tokens[0], MessageID: id})
		}
		return res
	}

	const batchSize = 500 // FCM limit per multicast call
	for start := 0; start < len(tokens); start += batchSize {
		end := min(start+batchSize, len(tokens))
		batch := tokens[start:end]

		mm := s.build(msg, data)
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		br, err := s.client.SendEachForMulticast(cctx, &messaging.MulticastMessage{
			Tokens:       batch,
			Data:         mm.Data,
			Notification: mm.Notification,
			Webpush:      mm.Webpush,
			APNS:         mm.APNS,
			Android:      mm.Android,
		})
		cancel()
		if err != nil { // the whole call failed (network, auth): count the batch as failed
			slog.Error("notify: multicast failed", "error", err, "batch", len(batch))
			res.Failure += len(batch)
			for _, t := range batch {
				res.Outcomes = append(res.Outcomes, Outcome{Token: t, Err: err.Error()})
			}
			continue
		}
		res.Success += br.SuccessCount
		res.Failure += br.FailureCount
		for i, r := range br.Responses {
			if r.Success {
				res.Outcomes = append(res.Outcomes, Outcome{Token: batch[i], MessageID: r.MessageID})
				continue
			}
			o := Outcome{Token: batch[i], Err: "unknown error"}
			if r.Error != nil {
				o.Err = r.Error.Error()
				if s.handleError(ctx, batch[i], r.Error) > 0 {
					res.Pruned++
					o.Pruned = true
				}
			}
			res.Outcomes = append(res.Outcomes, o)
		}
	}
	return res
}

// handleError deletes a token FCM no longer knows. It answers 1 when it pruned.
func (s *Sender) handleError(ctx context.Context, token string, err error) int {
	prefix := token
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	if messaging.IsUnregistered(err) || (s.cfg.PruneInvalidArgument && messaging.IsInvalidArgument(err)) {
		if delErr := s.repo.DeleteTokens(ctx, []string{token}); delErr != nil {
			slog.Error("notify: prune token", "error", delErr)
			return 0
		}
		slog.Info("notify: pruned dead token", "token_prefix", prefix)
		return 1
	}
	slog.Warn("notify: send failed", "token_prefix", prefix, "error", err)
	return 0
}

// dataMap builds the string-only data payload. title/body/url/tag/icon always win over msg.Data.
func (s *Sender) dataMap(msg Message) map[string]string {
	d := map[string]string{}
	for k, v := range msg.Data {
		d[k] = v
	}
	d["title"], d["body"] = msg.Title, msg.Body
	if msg.URL != "" {
		d["url"] = msg.URL
	}
	if msg.Tag != "" {
		d["tag"] = msg.Tag
	}
	if msg.Icon != "" {
		d["icon"] = msg.Icon
	}
	return d
}

func (s *Sender) build(msg Message, data map[string]string) *messaging.Message {
	ttl := msg.TTLSeconds
	if ttl <= 0 {
		ttl = s.cfg.DefaultTTLSeconds
	}
	headers := map[string]string{"TTL": strconv.Itoa(ttl), "Urgency": "high"}

	// Compact: data-only. The service worker (public/sw.js) reads data.title/body/url/tag and shows it.
	if s.cfg.PayloadMode != PayloadNotification {
		return &messaging.Message{Data: data, Webpush: &messaging.WebpushConfig{Headers: headers}}
	}

	// Rich: notification block + per-platform options.
	link := s.resolve(msg.URL)
	icon, badge := s.resolve(msg.Icon), s.resolve(msg.Badge)
	wp := &messaging.WebpushConfig{
		Headers: headers,
		Notification: &messaging.WebpushNotification{
			Title: msg.Title, Body: msg.Body, Tag: msg.Tag, Icon: icon, Badge: badge,
		},
	}
	// FCM rejects the WHOLE request when fcm_options.link is not https (breaks http://localhost in dev).
	// Without it the service worker still opens data.url.
	if strings.HasPrefix(link, "https://") {
		wp.FCMOptions = &messaging.WebpushFCMOptions{Link: link}
	}

	apns := &messaging.APNSConfig{
		Headers: map[string]string{"apns-priority": "10"},
		Payload: &messaging.APNSPayload{Aps: &messaging.Aps{Sound: "default"}},
	}
	android := &messaging.AndroidConfig{
		Priority:     "high",
		Notification: &messaging.AndroidNotification{Sound: "default"},
		Data:         data,
	}
	if msg.Tag != "" {
		apns.Headers["apns-collapse-id"] = msg.Tag // iOS: max 64 bytes
		android.CollapseKey = msg.Tag
		android.Notification.Tag = msg.Tag
	}
	n := &messaging.Notification{Title: msg.Title, Body: msg.Body}
	return &messaging.Message{Data: data, Notification: n, Webpush: wp, APNS: apns, Android: android}
}

// resolve turns "/orders/5" into "https://app.example.com/orders/5" when FRONTEND_URL is set.
func (s *Sender) resolve(target string) string {
	if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		return target
	}
	if s.cfg.FrontendURL == "" {
		return target
	}
	return s.cfg.FrontendURL + "/" + strings.TrimLeft(target, "/")
}

func unique(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func (r SendResult) String() string {
	return fmt.Sprintf("success=%d failure=%d pruned=%d", r.Success, r.Failure, r.Pruned)
}
