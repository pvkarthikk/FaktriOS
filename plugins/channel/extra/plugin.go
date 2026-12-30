// Package channelextra registers real Slack, Discord, and Telegram HTTP notifiers (B10, B11, K9).
package channelextra

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
)

// Plugin mounts Slack, Discord, Telegram chat-ops notifiers onto channel.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "channel/extra" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(chseam.ServiceKey),
		cordis.Optional(ksseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[chseam.Registry](ctx, chseam.ServiceKey)
	if err != nil {
		return err
	}
	ks, _ := cordis.Use[ksseam.Store](ctx, ksseam.ServiceKey)
	for _, kind := range []string{"slack", "discord", "telegram"} {
		ctx.Effect(reg.RegisterNotifier(&chatNotifier{kind: kind, ks: ks}))
	}
	return nil
}

type chatNotifier struct {
	kind string
	ks   ksseam.Store
}

func (c *chatNotifier) Kind() string { return c.kind }

func (c *chatNotifier) getKey(slot, envVar string) string {
	if c.ks != nil {
		if raw, err := c.ks.Get(slot); err == nil && len(raw) > 0 {
			return strings.TrimSpace(string(raw))
		}
	}
	return strings.TrimSpace(os.Getenv(envVar))
}

func (c *chatNotifier) Send(target string, n chseam.Notification) error {
	text := fmt.Sprintf("[%s] %s", n.Event, n.Summary)
	if n.BayID != "" {
		text = fmt.Sprintf("[%s | %s] %s", n.Event, n.BayID, n.Summary)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 10 * time.Second}

	var endpoint string
	var body []byte
	switch c.kind {
	case "slack":
		if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
			endpoint = target
		} else {
			if target != "" {
				endpoint = c.getKey("channel.slack."+target, "")
			}
			if endpoint == "" {
				endpoint = c.getKey("channel.slack.webhook", "FAKTRI_SLACK_WEBHOOK_URL")
			}
		}
		if endpoint == "" {
			return fmt.Errorf("K9: Slack webhook URL not configured (set channel.slack.webhook or FAKTRI_SLACK_WEBHOOK_URL)")
		}
		body, _ = json.Marshal(map[string]string{"text": text})

	case "discord":
		if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
			endpoint = target
		} else {
			if target != "" {
				endpoint = c.getKey("channel.discord."+target, "")
			}
			if endpoint == "" {
				endpoint = c.getKey("channel.discord.webhook", "FAKTRI_DISCORD_WEBHOOK_URL")
			}
		}
		if endpoint == "" {
			return fmt.Errorf("K9: Discord webhook URL not configured (set channel.discord.webhook or FAKTRI_DISCORD_WEBHOOK_URL)")
		}
		body, _ = json.Marshal(map[string]string{"content": text})

	case "telegram":
		token := c.getKey("channel.telegram.token", "TELEGRAM_BOT_TOKEN")
		chatID := strings.TrimSpace(target)
		if chatID == "" || chatID == "telegram" {
			chatID = c.getKey("channel.telegram.chat_id", "TELEGRAM_CHAT_ID")
		}
		if token == "" || chatID == "" {
			return fmt.Errorf("K9: Telegram requires TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID (or channel.telegram.* keystore keys)")
		}
		apiBase := strings.TrimRight(strings.TrimSpace(os.Getenv("FAKTRI_TELEGRAM_API_URL")), "/")
		if apiBase == "" {
			apiBase = "https://api.telegram.org"
		}
		endpoint = fmt.Sprintf("%s/bot%s/sendMessage", apiBase, token)
		body, _ = json.Marshal(map[string]string{"chat_id": chatID, "text": text})
	default:
		return fmt.Errorf("unsupported channel notifier %q", c.kind)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("K9: %s send failed: %w", c.kind, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("K9: %s HTTP %d: %s", c.kind, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// VerifyInboundWebhook checks HMAC-SHA256 signature for B10 inbound webhook triggers.
func VerifyInboundWebhook(secret, headerSig string, body []byte) error {
	if secret == "" {
		return fmt.Errorf("inbound webhook secret not configured")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(headerSig), []byte(want)) {
		return fmt.Errorf("inbound webhook signature mismatch")
	}
	return nil
}
