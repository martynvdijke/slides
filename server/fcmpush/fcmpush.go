// Package fcmpush sends Firebase Cloud Messaging web-push notifications.
//
// The Firebase Admin SDK is initialized lazily from a mounted service-account
// file. A deployment that does not configure push notifications never touches
// credentials and send calls are a no-op.
package fcmpush

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/messaging"
	"google.golang.org/api/option"
)

// ErrNotConfigured is returned by Send when push is disabled or credentials
// are missing. Callers treat it as "nothing to do", not as a fatal error.
var ErrNotConfigured = errors.New("firebase cloud messaging is not configured")

// Config is the public/runtime configuration for web push. The web config
// values are public by design; the service-account file is the only secret.
type Config struct {
	Enabled            bool
	ProjectID          string
	CredentialsFile    string
	VAPIDPublicKey     string
	WebAPIKey          string
	WebAppID           string
	WebStorageBucket   string
	WebAuthDomain      string
	WebMessagingSender string
	WebMeasurementID   string
}

// LoadConfig reads the FCM_* environment variables.
func LoadConfig() Config {
	return Config{
		Enabled:            truthy(os.Getenv("FCM_ENABLED")),
		ProjectID:          strings.TrimSpace(envOr("FCM_PROJECT_ID", "apps-c1341")),
		CredentialsFile:    strings.TrimSpace(firstNonEmpty(os.Getenv("FCM_SERVICE_ACCOUNT_FILE"), os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"))),
		VAPIDPublicKey:     strings.TrimSpace(os.Getenv("FCM_VAPID_PUBLIC_KEY")),
		WebAPIKey:          strings.TrimSpace(os.Getenv("FCM_WEB_API_KEY")),
		WebAppID:           strings.TrimSpace(os.Getenv("FCM_WEB_APP_ID")),
		WebStorageBucket:   strings.TrimSpace(os.Getenv("FCM_WEB_STORAGE_BUCKET")),
		WebAuthDomain:      strings.TrimSpace(os.Getenv("FCM_WEB_AUTH_DOMAIN")),
		WebMessagingSender: strings.TrimSpace(os.Getenv("FCM_WEB_MESSAGING_SENDER_ID")),
		WebMeasurementID:   strings.TrimSpace(os.Getenv("FCM_WEB_MEASUREMENT_ID")),
	}
}

// Configured reports whether sending is enabled and the credential file exists.
func (c Config) Configured() bool {
	if !c.Enabled || c.ProjectID == "" || c.CredentialsFile == "" {
		return false
	}
	info, err := os.Stat(c.CredentialsFile)
	return err == nil && !info.IsDir()
}

// Ready reports whether the browser also has enough public config to register.
func (c Config) Ready() bool {
	return c.Configured() && c.VAPIDPublicKey != "" && c.WebAPIKey != "" && c.WebAppID != "" && c.WebMessagingSender != ""
}

// Result summarizes one send operation.
type Result struct {
	Sent    int
	Failed  int
	Invalid []string
}

var (
	clientOnce sync.Once
	client     *messaging.Client
	clientErr  error
)

// Client returns the lazily initialized FCM client.
func Client() (*messaging.Client, error) {
	cfg := LoadConfig()
	if !cfg.Configured() {
		return nil, ErrNotConfigured
	}
	clientOnce.Do(func() {
		app, err := firebase.NewApp(context.Background(), &firebase.Config{ProjectID: cfg.ProjectID}, option.WithCredentialsFile(cfg.CredentialsFile))
		if err != nil {
			clientErr = fmt.Errorf("init firebase app: %w", err)
			return
		}
		client, clientErr = app.Messaging(context.Background())
		if clientErr != nil {
			clientErr = fmt.Errorf("init fcm client: %w", clientErr)
		}
	})
	return client, clientErr
}

// Send delivers one notification to every token, in FCM's 500-token batches.
// Tokens reported as unregistered are returned so the caller can prune them.
func Send(ctx context.Context, tokens []string, title, body, link string) (Result, error) {
	var result Result
	if len(tokens) == 0 {
		return result, nil
	}
	cli, err := Client()
	if err != nil {
		return result, err
	}

	// FCM requires an absolute HTTPS link. PUBLIC_BASE_URL supplies it in
	// production; when the deployment is plain HTTP (local development) the
	// webpush link is omitted and the service worker falls back to data.url.
	clickURL := link
	if base := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"); base != "" {
		if strings.HasPrefix(link, "/") {
			clickURL = base + link
		}
	}
	webpush := &messaging.WebpushConfig{
		Notification: &messaging.WebpushNotification{
			Title: title,
			Body:  body,
			Icon:  "/logo.svg",
		},
	}
	if strings.HasPrefix(clickURL, "https://") {
		webpush.FCMOptions = &messaging.WebpushFCMOptions{Link: clickURL}
	}

	for start := 0; start < len(tokens); start += 500 {
		end := start + 500
		if end > len(tokens) {
			end = len(tokens)
		}
		batch := tokens[start:end]
		resp, err := cli.SendEachForMulticast(ctx, &messaging.MulticastMessage{
			Tokens: batch,
			Notification: &messaging.Notification{
				Title: title,
				Body:  body,
			},
			Data: map[string]string{
				"type": "slides",
				"url":  clickURL,
			},
			Webpush: webpush,
		})
		if err != nil {
			return result, fmt.Errorf("send fcm batch: %w", err)
		}
		result.Sent += resp.SuccessCount
		result.Failed += resp.FailureCount
		for i, item := range resp.Responses {
			if item.Success {
				continue
			}
			if messaging.IsUnregistered(item.Error) {
				result.Invalid = append(result.Invalid, batch[i])
			}
		}
	}
	return result, nil
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
