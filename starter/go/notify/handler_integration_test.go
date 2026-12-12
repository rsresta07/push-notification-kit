//go:build integration

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestHTTPFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, repo := testDB(t)
	svc := NewService(repo, &fakePusher{})
	h := NewHandler(svc, repo, Config{}, func(c *gin.Context) (uuid.UUID, bool) {
		id, err := uuid.Parse(c.GetHeader("X-User-ID"))
		return id, err == nil
	})
	authed := func(c *gin.Context) {
		if _, ok := h.UserID(c); !ok {
			c.AbortWithStatusJSON(401, gin.H{"success": false})
			return
		}
	}
	r := gin.New()
	RegisterRoutes(r.Group("/api"), h, authed, authed)

	user, other := uuid.New(), uuid.New()
	call := func(method, path, uid string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, "/api"+path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if uid != "" {
			req.Header.Set("X-User-ID", uid)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	if code, _ := call("GET", "/notifications/push/status", "", nil); code != 401 {
		t.Fatalf("status without auth: %d", code)
	}
	if code, _ := call("POST", "/notifications/push/subscribe", user.String(), map[string]string{"token": "t1", "device_type": "pwa"}); code != 200 {
		t.Fatalf("subscribe: %d", code)
	}
	if _, out := call("GET", "/notifications/push/status", user.String(), nil); out["data"].(map[string]any)["devices"].(float64) != 1 {
		t.Fatalf("status: %v", out)
	}
	// Someone else cannot unsubscribe my device.
	call("POST", "/notifications/push/unsubscribe", other.String(), map[string]string{"token": "t1"})
	if n, _ := repo.CountTokens(context.Background(), user); n != 1 {
		t.Fatal("unsubscribe must be scoped to the caller")
	}
	if code, _ := call("POST", "/notifications/push/subscribe", user.String(), map[string]string{}); code != 400 {
		t.Fatalf("empty token: %d", code)
	}

	// preferences round trip
	call("PUT", "/notifications/preferences", user.String(), map[string]any{"category": "billing", "push_enabled": false})
	_, out := call("GET", "/notifications/preferences", user.String(), nil)
	rows := out["data"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["push_enabled"] != false {
		t.Fatalf("prefs: %v", out)
	}

	// inbox + read
	k := "x1"
	n := &Notification{UserID: user, Title: "hello", DedupeKey: &k}
	_, _ = repo.Enqueue(context.Background(), n)
	if _, out := call("GET", "/notifications/unread-count", user.String(), nil); out["data"].(map[string]any)["count"].(float64) != 1 {
		t.Fatalf("unread: %v", out)
	}
	call("POST", "/notifications/"+n.ID.String()+"/read", other.String(), nil) // not mine: no effect
	if _, out := call("GET", "/notifications/unread-count", user.String(), nil); out["data"].(map[string]any)["count"].(float64) != 1 {
		t.Fatal("another user marked my notification read")
	}
	call("POST", "/notifications/"+n.ID.String()+"/read", user.String(), nil)
	if _, out := call("GET", "/notifications/unread-count", user.String(), nil); out["data"].(map[string]any)["count"].(float64) != 0 {
		t.Fatal("read did not stick")
	}

	// install steps: public read, admin replace
	if code, out := call("GET", "/pwa-instructions?platform=ios_safari", "", nil); code != 200 || len(out["data"].([]any)) != 3 {
		t.Fatalf("seeded steps: %d %v", code, out)
	}
	if code, _ := call("POST", "/admin/pwa-instructions", user.String(), map[string]any{"platform": "Bad Platform!", "instructions": []any{}}); code != 400 {
		t.Fatalf("bad platform accepted: %d", code)
	}
	call("POST", "/admin/pwa-instructions", user.String(), map[string]any{"platform": "desktop_chrome", "instructions": []map[string]any{{"title": "Click install"}}})
	if _, out := call("GET", "/pwa-instructions?platform=desktop_chrome", "", nil); len(out["data"].([]any)) != 1 {
		t.Fatalf("saved steps: %v", out)
	}

	// rate limit: /test allows 5 calls per minute per user; the 6th and later are refused with 429.
	var last int
	for i := 0; i < 7; i++ {
		last, _ = call("POST", "/notifications/push/test", other.String(), nil)
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("7th test call = %d, want 429", last)
	}
}
