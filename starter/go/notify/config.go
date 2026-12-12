package notify

import (
	"encoding/base64"
	"os"
	"strconv"
	"strings"
)

// PayloadMode chooses how the message is built. Both styles ship; pick one.
//
//	PayloadData (Compact)         data-only message. The service worker builds the notification itself, so it looks
//	                            the same on every browser. The service worker MUST call showNotification for every push
//	                            (iOS Safari revokes the subscription otherwise).
//	PayloadNotification (Rich) message carries a "notification" block plus webpush/apns/android options and the data
//	                            map. Richer (image, collapse ids, native clients later) but you must not also use
//	                            Firebase's own onBackgroundMessage display or each push shows twice.
type PayloadMode string

const (
	PayloadData         PayloadMode = "data"
	PayloadNotification PayloadMode = "notification"
)

// WebConfig is the public Firebase web-app config the browser needs. It is not secret.
type WebConfig struct {
	APIKey            string `json:"api_key"`
	AuthDomain        string `json:"auth_domain"`
	ProjectID         string `json:"project_id"`
	StorageBucket     string `json:"storage_bucket"`
	MessagingSenderID string `json:"messaging_sender_id"`
	AppID             string `json:"app_id"`
	VapidKey          string `json:"vapid_key"`
}

// Config holds everything the module reads from the environment.
type Config struct {
	// ServiceAccountJSON is the Firebase Admin key: raw JSON or base64 of it. SECRET: never log or commit it.
	ServiceAccountJSON string
	// CredentialsFile is a path to the same key, used when ServiceAccountJSON is empty. Local dev only.
	CredentialsFile string
	ProjectID       string
	// FrontendURL resolves relative icon / link values (https://app.example.com). Empty leaves them relative.
	FrontendURL string

	PayloadMode       PayloadMode
	DefaultTTLSeconds int // Compact: 21600 (6h). Rich style VAPID: 86400.
	// PruneInvalidArgument also deletes tokens FCM calls INVALID_ARGUMENT (the Compact style does). It can also mean
	// the payload was bad, which would wrongly delete healthy tokens, so it is off by default.
	PruneInvalidArgument bool
	// MaxDevicesPerUser caps registered devices per user; the least recently seen are dropped. 0 = no cap.
	MaxDevicesPerUser int

	Web WebConfig
}

// ConfigFromEnv reads FIREBASE_* variables (see starter/go/.env.example).
func ConfigFromEnv() Config {
	mode := PayloadMode(strings.ToLower(os.Getenv("PUSH_PAYLOAD_MODE")))
	if mode != PayloadNotification {
		mode = PayloadData
	}
	ttl, _ := strconv.Atoi(os.Getenv("PUSH_TTL_SECONDS"))
	if ttl <= 0 {
		ttl = 21600
	}
	maxDevices := 20
	if v, err := strconv.Atoi(os.Getenv("PUSH_MAX_DEVICES")); err == nil && v >= 0 {
		maxDevices = v
	}
	return Config{
		MaxDevicesPerUser:    maxDevices,
		ServiceAccountJSON:   normalizeJSON(os.Getenv("FIREBASE_SERVICE_ACCOUNT")),
		CredentialsFile:      os.Getenv("FIREBASE_CREDENTIALS_FILE"),
		ProjectID:            os.Getenv("FIREBASE_PROJECT_ID"),
		FrontendURL:          strings.TrimRight(os.Getenv("FRONTEND_URL"), "/"),
		PayloadMode:          mode,
		DefaultTTLSeconds:    ttl,
		PruneInvalidArgument: os.Getenv("PUSH_PRUNE_INVALID_ARGUMENT") == "true",
		Web: WebConfig{
			APIKey:            os.Getenv("FIREBASE_WEB_API_KEY"),
			AuthDomain:        os.Getenv("FIREBASE_WEB_AUTH_DOMAIN"),
			ProjectID:         os.Getenv("FIREBASE_PROJECT_ID"),
			StorageBucket:     os.Getenv("FIREBASE_WEB_STORAGE_BUCKET"),
			MessagingSenderID: os.Getenv("FIREBASE_WEB_MESSAGING_SENDER_ID"),
			AppID:             os.Getenv("FIREBASE_WEB_APP_ID"),
			VapidKey:          os.Getenv("FIREBASE_WEB_VAPID_KEY"),
		},
	}
}

// normalizeJSON accepts raw JSON or base64(JSON), so the key survives env-var and CI quoting.
func normalizeJSON(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "{") {
		return v
	}
	if b, err := base64.StdEncoding.DecodeString(v); err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "{") {
		return string(b)
	}
	return v
}
