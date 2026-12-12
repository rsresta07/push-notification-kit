package notify

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Repository is the only file that talks SQL. Swap it out if the host app does not use GORM.
type Repository struct {
	db         *gorm.DB
	maxDevices int
}

func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// WithMaxDevices caps registered devices per user (0 = no cap). When a user goes over, the least recently
// seen devices are dropped, so a bug or abuse cannot grow push_tokens without limit.
func (r *Repository) WithMaxDevices(n int) *Repository {
	r.maxDevices = n
	return r
}

// ---- device tokens -------------------------------------------------------------------------------

// UpsertToken stores a device. The same token moves to the latest user who enabled it
// (a shared browser where someone else signs in must not keep notifying the previous user).
func (r *Repository) UpsertToken(ctx context.Context, t *PushToken) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	now := time.Now()
	t.CreatedAt, t.UpdatedAt = now, now
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "token"}},
		DoUpdates: clause.AssignmentColumns([]string{"user_id", "device_type", "user_agent", "updated_at"}),
	}).Create(t).Error
	if err != nil || r.maxDevices <= 0 {
		return err
	}
	return r.db.WithContext(ctx).Exec(`
		DELETE FROM push_tokens WHERE user_id = ? AND id NOT IN (
			SELECT id FROM push_tokens WHERE user_id = ? ORDER BY updated_at DESC LIMIT ?)`,
		t.UserID, t.UserID, r.maxDevices).Error
}

// PruneStaleTokens deletes devices not re-registered for a long time. The web client re-registers on every
// visit (throttled to 15 minutes), so updated_at is "last seen". A device that never opens the app again
// is dropped here even if its token still works: choose olderThan accordingly (FCM itself expires tokens
// after long inactivity).
func (r *Repository) PruneStaleTokens(ctx context.Context, olderThan time.Duration) (int64, error) {
	res := r.db.WithContext(ctx).Where("updated_at < ?", time.Now().Add(-olderThan)).Delete(&PushToken{})
	return res.RowsAffected, res.Error
}

// DeleteOldNotifications removes finished rows (SENT / SKIPPED / FAILED) older than olderThan, with their
// delivery log. PENDING and PROCESSING rows are never touched.
func (r *Repository) DeleteOldNotifications(ctx context.Context, olderThan time.Duration) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("status IN ? AND created_at < ?", []string{StatusSent, StatusSkipped, StatusFailed}, time.Now().Add(-olderThan)).
		Delete(&Notification{})
	return res.RowsAffected, res.Error
}

// ---- preferences ------------------------------------------------------------------------------------

// PushDisabled answers which (user, category) pairs have push switched off, as a set of "userID|category".
func (r *Repository) PushDisabled(ctx context.Context, userIDs []uuid.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	if len(userIDs) == 0 {
		return out, nil
	}
	var rows []NotificationPref
	if err := r.db.WithContext(ctx).Where("user_id IN ? AND push_enabled = FALSE", userIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, p := range rows {
		out[p.UserID.String()+"|"+p.Category] = true
	}
	return out, nil
}

func (r *Repository) ListPrefs(ctx context.Context, userID uuid.UUID) ([]NotificationPref, error) {
	out := []NotificationPref{}
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("category").Find(&out).Error
	return out, err
}

func (r *Repository) SetPref(ctx context.Context, userID uuid.UUID, category string, pushEnabled bool) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "category"}},
		DoUpdates: clause.AssignmentColumns([]string{"push_enabled", "updated_at"}),
	}).Create(&NotificationPref{UserID: userID, Category: category, PushEnabled: pushEnabled, UpdatedAt: time.Now()}).Error
}

// ---- delivery log and stats --------------------------------------------------------------------------

// LogDeliveries stores one row per device attempt. Best effort: failures are returned but callers ignore them.
func (r *Repository) LogDeliveries(ctx context.Context, notificationID uuid.UUID, outcomes []Outcome) error {
	if len(outcomes) == 0 {
		return nil
	}
	rows := make([]Delivery, 0, len(outcomes))
	for _, o := range outcomes {
		prefix := o.Token
		if len(prefix) > 12 {
			prefix = prefix[:12]
		}
		d := Delivery{ID: uuid.New(), NotificationID: notificationID, TokenPrefix: prefix, Status: "SENT", CreatedAt: time.Now()}
		if o.MessageID != "" {
			id := o.MessageID
			d.MessageID = &id
		}
		if o.Err != "" {
			e := o.Err
			d.Error, d.Status = &e, "FAILED"
			if o.Pruned {
				d.Status = "PRUNED"
			}
		}
		rows = append(rows, d)
	}
	return r.db.WithContext(ctx).Create(&rows).Error
}

// Stats is a cheap health snapshot for logs and alerts.
type Stats struct {
	ByStatus      map[string]int64
	OldestPending *time.Time // send_after of the oldest PENDING row that is already due
}

func (r *Repository) Stats(ctx context.Context) (Stats, error) {
	st := Stats{ByStatus: map[string]int64{}}
	var rows []struct {
		Status string
		N      int64
	}
	if err := r.db.WithContext(ctx).Model(&Notification{}).Select("status, COUNT(*) AS n").Group("status").Scan(&rows).Error; err != nil {
		return st, err
	}
	for _, x := range rows {
		st.ByStatus[x.Status] = x.N
	}
	var oldest *time.Time
	err := r.db.WithContext(ctx).Model(&Notification{}).
		Where("status = ? AND send_after <= NOW()", StatusPending).Select("MIN(send_after)").Scan(&oldest).Error
	st.OldestPending = oldest
	return st, err
}

// DeleteToken removes a device, scoped to its owner (the Compact style deletes by token alone; scoping is safer).
func (r *Repository) DeleteToken(ctx context.Context, userID uuid.UUID, token string) error {
	return r.db.WithContext(ctx).Where("user_id = ? AND token = ?", userID, token).Delete(&PushToken{}).Error
}

// DeleteTokens removes devices FCM reported as dead.
func (r *Repository) DeleteTokens(ctx context.Context, tokens []string) error {
	if len(tokens) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("token IN ?", tokens).Delete(&PushToken{}).Error
}

func (r *Repository) TokensForUsers(ctx context.Context, userIDs []uuid.UUID) ([]PushToken, error) {
	var out []PushToken
	if len(userIDs) == 0 {
		return out, nil
	}
	err := r.db.WithContext(ctx).Where("user_id IN ?", userIDs).Find(&out).Error
	return out, err
}

func (r *Repository) CountTokens(ctx context.Context, userID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&PushToken{}).Where("user_id = ?", userID).Count(&n).Error
	return n, err
}

// ---- notifications (inbox + outbox) ----------------------------------------------------------------

// Enqueue inserts a notification. With a DedupeKey it is idempotent: it answers false when the key was
// already recorded, so a reminder computed twice (two ticks, two instances) is stored and sent once.
func (r *Repository) Enqueue(ctx context.Context, n *Notification) (bool, error) {
	if n.ID == uuid.Nil {
		n.ID = uuid.New()
	}
	if n.Status == "" {
		n.Status = StatusPending
	}
	if n.SendAfter.IsZero() {
		n.SendAfter = time.Now()
	}
	if n.Data == nil {
		n.Data = JSONMap{}
	}
	res := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "dedupe_key"}},
		DoNothing: true,
	}).Create(n)
	return res.RowsAffected == 1, res.Error
}

// ClaimDue atomically takes up to limit due notifications for this worker. FOR UPDATE SKIP LOCKED lets
// several API instances run the dispatcher without sending the same row twice. A row left PROCESSING by a
// crashed worker is taken again after lockTimeout.
func (r *Repository) ClaimDue(ctx context.Context, limit int, lockTimeout time.Duration) ([]Notification, error) {
	var out []Notification
	err := r.db.WithContext(ctx).Raw(`
		UPDATE notifications SET status = ?, locked_at = NOW(), attempts = attempts + 1
		WHERE id IN (
			SELECT id FROM notifications
			WHERE (status = ? AND send_after <= NOW())
			   OR (status = ? AND locked_at < ?)
			ORDER BY send_after
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING *`,
		StatusProcessing, StatusPending, StatusProcessing, time.Now().Add(-lockTimeout), limit,
	).Scan(&out).Error
	return out, err
}

func (r *Repository) MarkSent(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Model(&Notification{}).Where("id = ?", id).
		Updates(map[string]any{"status": StatusSent, "sent_at": time.Now(), "locked_at": nil, "last_error": nil}).Error
}

// MarkRetry puts the row back to PENDING to be tried again at at.
func (r *Repository) MarkRetry(ctx context.Context, id uuid.UUID, reason string, at time.Time) error {
	return r.db.WithContext(ctx).Model(&Notification{}).Where("id = ?", id).
		Updates(map[string]any{"status": StatusPending, "send_after": at, "locked_at": nil, "last_error": reason}).Error
}

func (r *Repository) MarkFinal(ctx context.Context, id uuid.UUID, status, reason string) error {
	return r.db.WithContext(ctx).Model(&Notification{}).Where("id = ?", id).
		Updates(map[string]any{"status": status, "locked_at": nil, "last_error": reason}).Error
}

// Inbox lists a user's notifications that were sent (or are waiting), newest first.
func (r *Repository) Inbox(ctx context.Context, userID uuid.UUID, limit, offset int) ([]Notification, error) {
	var out []Notification
	err := r.db.WithContext(ctx).Where("user_id = ? AND send_after <= NOW()", userID).
		Order("created_at DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

func (r *Repository) UnreadCount(ctx context.Context, userID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&Notification{}).
		Where("user_id = ? AND read_at IS NULL AND send_after <= NOW()", userID).Count(&n).Error
	return n, err
}

func (r *Repository) MarkRead(ctx context.Context, userID uuid.UUID, id *uuid.UUID) error {
	q := r.db.WithContext(ctx).Model(&Notification{}).Where("user_id = ? AND read_at IS NULL", userID)
	if id != nil {
		q = q.Where("id = ?", *id)
	}
	return q.Update("read_at", time.Now()).Error
}

// ---- PWA install instructions ----------------------------------------------------------------------

func (r *Repository) ListInstructions(ctx context.Context, platform string, activeOnly bool) ([]PwaInstruction, error) {
	out := []PwaInstruction{}
	q := r.db.WithContext(ctx)
	if platform != "" {
		q = q.Where("platform = ?", platform)
	}
	if activeOnly {
		q = q.Where("is_active = TRUE")
	}
	err := q.Order("platform, step_number").Find(&out).Error
	return out, err
}

// ReplaceInstructions swaps all steps of one platform in a transaction (Rich style's bulk save).
func (r *Repository) ReplaceInstructions(ctx context.Context, platform string, steps []PwaInstruction) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("platform = ?", platform).Delete(&PwaInstruction{}).Error; err != nil {
			return err
		}
		now := time.Now()
		for i := range steps {
			steps[i].ID = uuid.New()
			steps[i].Platform = platform
			steps[i].CreatedAt, steps[i].UpdatedAt = now, now
			if err := tx.Create(&steps[i]).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Repository) DeleteInstruction(ctx context.Context, id uuid.UUID) (bool, error) {
	res := r.db.WithContext(ctx).Where("id = ?", id).Delete(&PwaInstruction{})
	return res.RowsAffected > 0, res.Error
}

// CancelPending stops queued notifications whose dedupe key starts with prefix (for example
// "bill:invoice-42:" when the invoice is paid or its due date changes). Already-sent rows are untouched.
func (r *Repository) CancelPending(ctx context.Context, prefix string) (int64, error) {
	res := r.db.WithContext(ctx).Model(&Notification{}).
		Where("status = ? AND dedupe_key LIKE ?", StatusPending, escapeLike(prefix)+"%").
		Updates(map[string]any{"status": StatusSkipped, "last_error": "cancelled"})
	return res.RowsAffected, res.Error
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}
