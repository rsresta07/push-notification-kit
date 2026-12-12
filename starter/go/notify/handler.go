package notify

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Handler exposes the HTTP API. The host app supplies how to read the signed-in user.
type Handler struct {
	svc  *Service
	repo *Repository
	cfg  Config
	// UserID reads the authenticated user from the gin context (set by your auth middleware).
	UserID func(c *gin.Context) (uuid.UUID, bool)
}

func NewHandler(svc *Service, repo *Repository, cfg Config, userID func(*gin.Context) (uuid.UUID, bool)) *Handler {
	return &Handler{svc: svc, repo: repo, cfg: cfg, UserID: userID}
}

// RegisterRoutes mounts everything under rg (for example /api/v1).
//
//	auth  = your "signed-in user" middleware
//	admin = your "may edit install instructions" middleware (nil = the admin routes are not mounted)
func RegisterRoutes(rg *gin.RouterGroup, h *Handler, auth gin.HandlerFunc, admin gin.HandlerFunc) {
	// Per-user limits stop a bug (a retry loop) or abuse from flooding the table or the push service.
	// In-memory, per process: see RateLimit.
	subscribeLimit := RateLimit(30, time.Minute, h.rateKey)
	testLimit := RateLimit(5, time.Minute, h.rateKey)

	push := rg.Group("/notifications/push")
	push.GET("/config", h.WebConfig) // public: the browser's Firebase values (optional, see docs/02)
	{
		a := push.Group("", auth)
		a.GET("/status", h.Status)
		a.POST("/subscribe", subscribeLimit, h.Subscribe)
		a.POST("/unsubscribe", subscribeLimit, h.Unsubscribe)
		a.POST("/test", testLimit, h.Test)
	}
	inbox := rg.Group("/notifications", auth)
	inbox.GET("/preferences", h.ListPrefs)
	inbox.PUT("/preferences", h.SetPref)
	inbox.GET("", h.ListInbox)
	inbox.GET("/unread-count", h.UnreadCount)
	inbox.POST("/read-all", h.ReadAll)
	inbox.POST("/:id/read", h.ReadOne)

	rg.GET("/pwa-instructions", h.PublicInstructions) // public: the install guide steps
	if admin != nil {
		ad := rg.Group("/admin/pwa-instructions", auth, admin)
		ad.GET("", h.AdminInstructions)
		ad.POST("", h.SaveInstructions)
		ad.DELETE("/:id", h.DeleteInstruction)
	}
}

// rateKey limits per signed-in user, or per IP when the user is unknown.
func (h *Handler) rateKey(c *gin.Context) string {
	if id, found := h.UserID(c); found {
		return id.String()
	}
	return c.ClientIP()
}

// ok / fail keep the response shape in one place. Match it to your app's envelope.
func ok(c *gin.Context, msg string, data any) {
	c.JSON(http.StatusOK, gin.H{"success": true, "message": msg, "data": data})
}
func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"success": false, "message": msg})
}

func (h *Handler) user(c *gin.Context) (uuid.UUID, bool) {
	id, found := h.UserID(c)
	if !found {
		fail(c, http.StatusUnauthorized, "Authentication required")
	}
	return id, found
}

// ---- devices -----------------------------------------------------------------------------------------

func (h *Handler) WebConfig(c *gin.Context) {
	w := h.cfg.Web
	ok(c, "Firebase web config", gin.H{
		"enabled": w.APIKey != "" && w.ProjectID != "" && w.VapidKey != "",
		"config":  w,
	})
}

func (h *Handler) Status(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	n, err := h.svc.DeviceCount(c, uid)
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to read notification status")
		return
	}
	ok(c, "Notification status", gin.H{"enabled": h.svc.Enabled(), "devices": n})
}

func (h *Handler) Subscribe(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	var in SubscribeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "Invalid subscription")
		return
	}
	if err := h.svc.Subscribe(c, uid, c.GetHeader("User-Agent"), in); err != nil {
		fail(c, http.StatusInternalServerError, "Failed to turn notifications on")
		return
	}
	ok(c, "Notifications are on for this device.", nil)
}

func (h *Handler) Unsubscribe(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	var in struct {
		Token string `json:"token" binding:"required,max=4096"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "Invalid request")
		return
	}
	if err := h.svc.Unsubscribe(c, uid, in.Token); err != nil {
		fail(c, http.StatusInternalServerError, "Failed to turn notifications off")
		return
	}
	ok(c, "Notifications are off for this device.", nil)
}

// Test pushes a sample message to the caller's own devices. 409 when they have none.
func (h *Handler) Test(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	if !h.svc.Enabled() {
		fail(c, http.StatusServiceUnavailable, "Notifications are not set up on the server")
		return
	}
	res := h.svc.SendToUser(c, uid, Message{
		Title: "Notifications are on",
		Body:  "This is a test message.",
		URL:   "/",
		Tag:   "test",
	})
	if res.Success == 0 {
		fail(c, http.StatusConflict, "No device of yours has notifications turned on.")
		return
	}
	ok(c, "Test notification sent.", gin.H{"sent": res.Success})
}

// ---- inbox -------------------------------------------------------------------------------------------

func (h *Handler) ListInbox(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "30"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if limit < 1 || limit > 100 {
		limit = 30
	}
	rows, err := h.repo.Inbox(c, uid, limit, max(offset, 0))
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to load notifications")
		return
	}
	ok(c, "Notifications", rows)
}

func (h *Handler) UnreadCount(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	n, err := h.repo.UnreadCount(c, uid)
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to count notifications")
		return
	}
	ok(c, "Unread", gin.H{"count": n})
}

func (h *Handler) ReadAll(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	if err := h.repo.MarkRead(c, uid, nil); err != nil {
		fail(c, http.StatusInternalServerError, "Failed to update notifications")
		return
	}
	ok(c, "Marked as read", nil)
}

func (h *Handler) ReadOne(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		fail(c, http.StatusBadRequest, "Invalid id")
		return
	}
	if err := h.repo.MarkRead(c, uid, &id); err != nil {
		fail(c, http.StatusInternalServerError, "Failed to update notification")
		return
	}
	ok(c, "Marked as read", nil)
}

// ---- preferences -------------------------------------------------------------------------------------

// ListPrefs returns the categories the user switched push off for. Categories not listed are enabled.
func (h *Handler) ListPrefs(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	rows, err := h.repo.ListPrefs(c, uid)
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to load preferences")
		return
	}
	ok(c, "Preferences", rows)
}

// SetPref switches push for one category on or off for the caller.
func (h *Handler) SetPref(c *gin.Context) {
	uid, found := h.user(c)
	if !found {
		return
	}
	var in struct {
		Category    string `json:"category" binding:"required,max=60"`
		PushEnabled *bool  `json:"push_enabled" binding:"required"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "Invalid preference")
		return
	}
	if err := h.repo.SetPref(c, uid, in.Category, *in.PushEnabled); err != nil {
		fail(c, http.StatusInternalServerError, "Failed to save preference")
		return
	}
	ok(c, "Preference saved", nil)
}

// ---- PWA install instructions CMS ---------------------------------------------------------------------

func validPlatform(p string) bool {
	if len(p) < 2 || len(p) > 50 {
		return false
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func (h *Handler) PublicInstructions(c *gin.Context) {
	p := strings.TrimSpace(c.Query("platform"))
	rows, err := h.repo.ListInstructions(c, p, true)
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to load install instructions")
		return
	}
	ok(c, "Install instructions", rows)
}

func (h *Handler) AdminInstructions(c *gin.Context) {
	rows, err := h.repo.ListInstructions(c, strings.TrimSpace(c.Query("platform")), false)
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to load install instructions")
		return
	}
	ok(c, "Install instructions", rows)
}

type saveInstructionsInput struct {
	Platform     string `json:"platform" binding:"required"`
	Instructions []struct {
		StepNumber  int     `json:"step_number"`
		Title       string  `json:"title" binding:"required,max=255"`
		Description string  `json:"description"`
		ImageURL    *string `json:"image_url"`
		IsActive    *bool   `json:"is_active"`
	} `json:"instructions" binding:"max=30"`
}

// SaveInstructions replaces every step of one platform (same behaviour as Rich style's bulk save).
func (h *Handler) SaveInstructions(c *gin.Context) {
	var in saveInstructionsInput
	if err := c.ShouldBindJSON(&in); err != nil || !validPlatform(in.Platform) {
		fail(c, http.StatusBadRequest, "Invalid instructions")
		return
	}
	steps := make([]PwaInstruction, 0, len(in.Instructions))
	for i, s := range in.Instructions {
		active := true
		if s.IsActive != nil {
			active = *s.IsActive
		}
		n := s.StepNumber
		if n <= 0 {
			n = i + 1
		}
		steps = append(steps, PwaInstruction{StepNumber: n, Title: s.Title, Description: s.Description, ImageURL: s.ImageURL, IsActive: active})
	}
	if err := h.repo.ReplaceInstructions(c, in.Platform, steps); err != nil {
		fail(c, http.StatusInternalServerError, "Failed to save install instructions")
		return
	}
	rows, _ := h.repo.ListInstructions(c, in.Platform, false)
	ok(c, "Install instructions saved", rows)
}

func (h *Handler) DeleteInstruction(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		fail(c, http.StatusBadRequest, "Invalid id")
		return
	}
	found, err := h.repo.DeleteInstruction(c, id)
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to delete step")
		return
	}
	if !found {
		fail(c, http.StatusNotFound, "Step not found")
		return
	}
	ok(c, "Step deleted", nil)
}
