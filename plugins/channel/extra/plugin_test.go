package channelextra_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestK9_SlackDiscordTelegramRealHTTPDelivery(t *testing.T) {
	var slackText, discordContent, tgPath, tgChat string
	slackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		slackText = body["text"]
		w.WriteHeader(http.StatusOK)
	}))
	defer slackSrv.Close()

	discordSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		discordContent = body["content"]
		w.WriteHeader(http.StatusNoContent)
	}))
	defer discordSrv.Close()

	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tgPath = r.URL.Path
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		tgChat = body["chat_id"]
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tgSrv.Close()

	t.Setenv("FAKTRI_HOME", t.TempDir())
	t.Setenv("FAKTRI_SLACK_WEBHOOK_URL", slackSrv.URL)
	t.Setenv("FAKTRI_DISCORD_WEBHOOK_URL", discordSrv.URL)
	t.Setenv("FAKTRI_TELEGRAM_API_URL", tgSrv.URL)
	t.Setenv("TELEGRAM_BOT_TOKEN", "bot123")
	t.Setenv("TELEGRAM_CHAT_ID", "chat456")

	ctx, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount federated: %v", err)
	}
	t.Cleanup(ctx.Dispose)
	ch, err := cordis.MustUse[chseam.Registry](ctx, chseam.ServiceKey)
	if err != nil {
		t.Fatalf("channel.registry unavailable: %v", err)
	}
	ch.Notify([]string{"slack", "discord", "telegram"}, chseam.Notification{
		Event:   "on_failure",
		BayID:   "api-svc",
		Summary: "build red",
	})
	if !strings.Contains(slackText, "build red") {
		t.Fatalf("K9 Slack webhook not called, got %q", slackText)
	}
	if !strings.Contains(discordContent, "build red") {
		t.Fatalf("K9 Discord webhook not called, got %q", discordContent)
	}
	if tgPath != "/botbot123/sendMessage" || tgChat != "chat456" {
		t.Fatalf("K9 Telegram API not called properly: path=%q chat=%q", tgPath, tgChat)
	}
}
