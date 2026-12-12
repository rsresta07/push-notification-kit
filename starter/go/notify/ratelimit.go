package notify

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// RateLimit is a small fixed-window limiter: at most max requests per window per key. It lives in this
// process's memory, so with several replicas the effective limit is max x replicas. For a strict global
// limit put it in your gateway or back it with Redis. It is meant to stop bugs and abuse of subscribe/test,
// not to be a security boundary.
func RateLimit(max int, window time.Duration, key func(*gin.Context) string) gin.HandlerFunc {
	type bucket struct {
		start time.Time
		n     int
	}
	var (
		mu      sync.Mutex
		buckets = map[string]*bucket{}
	)
	return func(c *gin.Context) {
		k := key(c)
		now := time.Now()
		mu.Lock()
		if len(buckets) > 10000 { // drop expired entries so the map cannot grow without bound
			for kk, b := range buckets {
				if now.Sub(b.start) > window {
					delete(buckets, kk)
				}
			}
		}
		b := buckets[k]
		if b == nil || now.Sub(b.start) > window {
			b = &bucket{start: now}
			buckets[k] = b
		}
		b.n++
		over := b.n > max
		mu.Unlock()
		if over {
			c.Header("Retry-After", "60")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "Too many requests, try again in a minute"})
			return
		}
		c.Next()
	}
}
