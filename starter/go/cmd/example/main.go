// Example wiring. Copy the parts you need into your own main.go / app bootstrap.
//
//	DATABASE_URL=postgres://user:pass@localhost:5432/app?sslmode=disable \
//	FIREBASE_SERVICE_ACCOUNT="$(cat serviceAccount.json)" \
//	go run ./cmd/example
//
// AUTH HERE IS A DEV STUB: it trusts an X-User-ID header. Replace devAuth with your real middleware.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"notifykit/notify"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	db, err := gorm.Open(postgres.Open(os.Getenv("DATABASE_URL")), &gorm.Config{})
	if err != nil {
		log.Fatal(err)
	}

	cfg := notify.ConfigFromEnv()
	repo := notify.NewRepository(db).WithMaxDevices(cfg.MaxDevicesPerUser) // device cap per user
	sender := notify.NewSender(ctx, cfg, repo)
	svc := notify.NewService(repo, sender)
	h := notify.NewHandler(svc, repo, cfg, func(c *gin.Context) (uuid.UUID, bool) {
		id, ok := c.Get("user_id")
		if !ok {
			return uuid.Nil, false
		}
		return id.(uuid.UUID), true
	})

	// 1. HTTP routes
	r := gin.Default()
	notify.RegisterRoutes(r.Group("/api/v1"), h, devAuth, devAuth /* use a real admin check */)

	// 2. Dispatcher: delivers queued / scheduled notifications. Optional Fallback = email / SMS.
	// Email when push cannot reach the user (no device, opted out, push failing). Needs SMTP_* variables and
	// your own "user id -> email" lookup. Limit it to categories people must not miss.
	var fallback notify.Fallback
	if smtpCfg := notify.SMTPConfigFromEnv(); smtpCfg.Host != "" {
		fallback = notify.NewEmailFallback(smtpCfg,
			func(ctx context.Context, id uuid.UUID) (string, error) {
				var email string
				err := db.WithContext(ctx).Raw("SELECT email FROM users WHERE id = ?", id).Scan(&email).Error // adapt
				return email, err
			},
			os.Getenv("FRONTEND_URL"), "reminder", "billing")
	}
	notify.NewDispatcher(repo, sender, notify.DispatcherOptions{Fallback: fallback}).Start(ctx)

	// Housekeeping: drops stale devices and old finished rows, and logs a health line (alert on it).
	notify.StartMaintenance(ctx, repo, notify.MaintenanceOptions{})

	// 3. Scheduler: rules that create reminders. Replace Load with a query on your own table.
	notify.NewScheduler(svc, 10*time.Minute, &notify.DueDateRule{
		RuleName:    "due-item",
		Category:    "reminder",
		OffsetsDays: []int{7, 3, 1, 0, -1, -3},
		HourLocal:   9,
		CatchUpDays: 1, // if the server was down on the reminder day, send it a day late instead of never
		Load: func(ctx context.Context, now time.Time) ([]notify.DueItem, error) {
			// SELECT user_id, id, label, due_date, tz FROM your_table
			//  WHERE paid = false AND due_date BETWEEN now()-interval '4 days' AND now()+interval '8 days'
			return nil, nil
		},
	}).Start(ctx)

	srv := &http.Server{Addr: ":8080", Handler: r}
	go func() { <-ctx.Done(); _ = srv.Shutdown(context.Background()) }()
	log.Println("listening on :8080")
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func devAuth(c *gin.Context) {
	id, err := uuid.Parse(c.GetHeader("X-User-ID"))
	if err != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "send a valid X-User-ID header (dev stub)"})
		return
	}
	c.Set("user_id", id)
	c.Next()
}
