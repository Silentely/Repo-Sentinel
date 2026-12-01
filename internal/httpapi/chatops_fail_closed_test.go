package httpapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestChatOps_FailClosed_DefaultRejectsUnconfiguredSecretAndEmptyWhitelist(t *testing.T) {
	exec := &recordingChatOpsExecutor{}
	fixture := newHTTPTestFixture(t, httpTestOptions{
		chatOpsExecutor: exec,
	})
	ctx := t.Context()

	t.Run("missing_callback_secret_returns_401_across_all_platforms", func(t *testing.T) {
		// Telegram
		reqTG := httptest.NewRequest(http.MethodPost, "/chatops/telegram/callback", strings.NewReader(`{"update_id":1}`))
		reqTG.Header.Set("Content-Type", "application/json")
		wTG := httptest.NewRecorder()
		fixture.handler.ServeHTTP(wTG, reqTG)
		if wTG.Code != http.StatusUnauthorized {
			t.Fatalf("telegram missing secret status=%d, want 401 (%s)", wTG.Code, wTG.Body.String())
		}

		// Feishu url_verification challenge must also reject 401 when verification_token unset
		reqFS := httptest.NewRequest(http.MethodPost, "/chatops/feishu/callback",
			strings.NewReader(`{"type":"url_verification","challenge":"abc"}`))
		reqFS.Header.Set("Content-Type", "application/json")
		wFS := httptest.NewRecorder()
		fixture.handler.ServeHTTP(wFS, reqFS)
		if wFS.Code != http.StatusUnauthorized {
			t.Fatalf("feishu url_verification without token status=%d, want 401 (%s)", wFS.Code, wFS.Body.String())
		}

		// Slack
		reqSL := httptest.NewRequest(http.MethodPost, "/chatops/slack/callback", strings.NewReader(`payload=%7B%7D`))
		reqSL.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		wSL := httptest.NewRecorder()
		fixture.handler.ServeHTTP(wSL, reqSL)
		if wSL.Code != http.StatusUnauthorized {
			t.Fatalf("slack missing secret status=%d, want 401 (%s)", wSL.Code, wSL.Body.String())
		}
	})

	t.Run("configured_secret_but_empty_whitelist_blocks_execution", func(t *testing.T) {
		_, _ = fixture.store.Settings().Upsert(ctx, store.SystemSetting{
			Key:       "chatops.telegram.secret_token",
			ValueJSON: json.RawMessage(`"tg-sec"`),
		})
		_, _ = fixture.store.Settings().Upsert(ctx, store.SystemSetting{
			Key:       "chatops.feishu.verification_token",
			ValueJSON: json.RawMessage(`"fs-tok"`),
		})
		_, _ = fixture.store.Settings().Upsert(ctx, store.SystemSetting{
			Key:       "chatops.slack.signing_secret",
			ValueJSON: json.RawMessage(`"sl-sec"`),
		})

		tgTok, _ := CreateChatOpsToken(ctx, fixture.store, "workflow_rerun", "repo-1", "r1", "", 10*time.Minute)
		tgBody, _ := json.Marshal(map[string]any{
			"update_id": 1,
			"callback_query": map[string]any{
				"id":   "cb-wl",
				"data": "act:" + tgTok,
				"from": map[string]any{"id": 1001},
			},
		})
		reqTG := httptest.NewRequest(http.MethodPost, "/chatops/telegram/callback", bytes.NewReader(tgBody))
		reqTG.Header.Set("Content-Type", "application/json")
		reqTG.Header.Set("X-Telegram-Bot-Api-Secret-Token", "tg-sec")
		wTG := httptest.NewRecorder()
		fixture.handler.ServeHTTP(wTG, reqTG)
		if !strings.Contains(wTG.Body.String(), "forbidden") {
			t.Fatalf("expected forbidden when telegram whitelist empty, got %d %s", wTG.Code, wTG.Body.String())
		}

		fsTok, _ := CreateChatOpsToken(ctx, fixture.store, "workflow_rerun", "repo-1", "r2", "", 10*time.Minute)
		fsBody, _ := json.Marshal(map[string]any{
			"type":    "interactive",
			"token":   "fs-tok",
			"open_id": "ou_1",
			"action":  map[string]any{"value": map[string]any{"token": fsTok}},
		})
		reqFS := httptest.NewRequest(http.MethodPost, "/chatops/feishu/callback", bytes.NewReader(fsBody))
		reqFS.Header.Set("Content-Type", "application/json")
		wFS := httptest.NewRecorder()
		fixture.handler.ServeHTTP(wFS, reqFS)
		if !strings.Contains(wFS.Body.String(), "受信任") {
			t.Fatalf("expected whitelist warning when feishu whitelist empty, got %d %s", wFS.Code, wFS.Body.String())
		}

		slTok, _ := CreateChatOpsToken(ctx, fixture.store, "workflow_rerun", "repo-1", "r3", "", 10*time.Minute)
		slJSON, _ := json.Marshal(map[string]any{
			"type":    "block_actions",
			"user":    map[string]any{"id": "U1"},
			"actions": []map[string]any{{"action_id": "workflow_rerun", "value": slTok}},
		})
		form := "payload=" + url.QueryEscape(string(slJSON))
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte("sl-sec"))
		mac.Write([]byte(fmt.Sprintf("v0:%s:%s", ts, form)))
		sig := "v0=" + hex.EncodeToString(mac.Sum(nil))
		reqSL := httptest.NewRequest(http.MethodPost, "/chatops/slack/callback", strings.NewReader(form))
		reqSL.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reqSL.Header.Set("X-Slack-Request-Timestamp", ts)
		reqSL.Header.Set("X-Slack-Signature", sig)
		wSL := httptest.NewRecorder()
		fixture.handler.ServeHTTP(wSL, reqSL)
		if !strings.Contains(wSL.Body.String(), "仅受信任") {
			t.Fatalf("expected whitelist rejection when slack whitelist empty, got %d %s", wSL.Code, wSL.Body.String())
		}

		if exec.calls != 0 {
			t.Fatalf("expected 0 executions on empty whitelist, got %d", exec.calls)
		}
	})
}
