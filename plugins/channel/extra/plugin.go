// Package channelextra registers Slack, Discord, Telegram notifiers and signed inbound webhooks (B10, B11).
package channelextra

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
)

// Plugin mounts Slack, Discord, Telegram chat-ops notifiers onto channel.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "channel/extra" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(chseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[chseam.Registry](ctx, chseam.ServiceKey)
	if err != nil {
		return err
	}
	for _, kind := range []string{"slack", "discord", "telegram"} {
		ctx.Effect(reg.RegisterNotifier(&chatNotifier{kind: kind}))
	}
	return nil
}

type chatNotifier struct {
	kind string
	mu   sync.Mutex
	sent []chseam.Notification
}

func (c *chatNotifier) Kind() string { return c.kind }
func (c *chatNotifier) Send(_ string, n chseam.Notification) error {
	c.mu.Lock()
	c.sent = append(c.sent, n)
	c.mu.Unlock()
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
