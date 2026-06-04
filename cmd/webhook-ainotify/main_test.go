package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRunSendsAgentTurnCompleteNotificationFromConfigFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DINGTALK_WEBHOOK", "https://example.invalid/env-token")

	var gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Fatalf("content-type = %q", ct)
		}
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(r.Body)
		gotBody = body.String()
		fmt.Fprint(w, `{"errcode":0,"errmsg":"ok"}`)
	}))
	defer server.Close()

	writeConfig(t, home, "DINGTALK_WEBHOOK='"+server.URL+"'\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{
		"type":"agent-turn-complete",
		"thread-id":"thread-1",
		"turn-id":"turn-1",
		"cwd":"/tmp/demo",
		"last-assistant-message":"实现完成"
	}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	for _, want := range []string{`"msgtype":"text"`, `"content":"Codex 任务完成`, `项目：demo`, `摘要：实现完成`, `目录：/tmp/demo`, `线程：thread-1`, `轮次：turn-1`} {
		if !strings.Contains(gotBody, want) {
			t.Fatalf("request body %q does not contain %q", gotBody, want)
		}
	}
}

func TestRunIgnoresNonAgentTurnCompleteEvent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	var called bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer server.Close()
	writeConfig(t, home, "DINGTALK_WEBHOOK="+server.URL+"\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{"type":"agent-message-delta"}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if called {
		t.Fatal("webhook was called for non-agent-turn-complete event")
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunReturnsZeroAndDoesNotLeakWebhookWhenDingTalkFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"errcode":310000,"errmsg":"keywords not in content"}`)
	}))
	defer server.Close()
	writeConfig(t, home, "DINGTALK_WEBHOOK="+server.URL+"?access_token=dummy-access-token-for-test\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{"type":"agent-turn-complete"}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	gotErr := stderr.String()
	if !strings.Contains(gotErr, "DingTalk errcode=310000") {
		t.Fatalf("stderr = %q, want DingTalk errcode", gotErr)
	}
	if strings.Contains(gotErr, "dummy-access-token-for-test") || strings.Contains(gotErr, server.URL) {
		t.Fatalf("stderr leaked webhook: %q", gotErr)
	}
}

func TestResolveWebhookReadsConfigFileEachTime(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	writeConfig(t, home, "DINGTALK_WEBHOOK='https://example.invalid/first'\n")
	first, _, err := resolveWebhook()
	if err != nil {
		t.Fatalf("resolve first webhook: %v", err)
	}

	writeConfig(t, home, "DINGTALK_WEBHOOK='https://example.invalid/second'\n")
	second, _, err := resolveWebhook()
	if err != nil {
		t.Fatalf("resolve second webhook: %v", err)
	}

	if first != "https://example.invalid/first" {
		t.Fatalf("first webhook = %q", first)
	}
	if second != "https://example.invalid/second" {
		t.Fatalf("second webhook = %q", second)
	}
}

func TestResolveDingTalkConfigPrefersConfigFileSectoken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DING_SECTOKEN", "dummy-env-signing-secret")
	writeConfig(t, home, "DINGTALK_WEBHOOK='https://example.invalid/hook'\nDING_SECTOKEN='dummy-file-signing-secret'\n")

	cfg, err := resolveDingTalkConfig()
	if err != nil {
		t.Fatalf("resolve config: %v", err)
	}

	if cfg.Webhook != "https://example.invalid/hook" {
		t.Fatalf("webhook = %q", cfg.Webhook)
	}
	if cfg.Secret != "dummy-file-signing-secret" {
		t.Fatalf("secret = %q, want file secret", cfg.Secret)
	}
}

func TestResolveDingTalkConfigUsesDefaultSummaryMaxChars(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg, err := resolveDingTalkConfig()
	if err != nil {
		t.Fatalf("resolve config: %v", err)
	}

	if cfg.SummaryMaxChars != defaultSummaryMaxChars {
		t.Fatalf("summary max chars = %d, want %d", cfg.SummaryMaxChars, defaultSummaryMaxChars)
	}
}

func TestResolveDingTalkConfigPrefersConfigFileSummaryMaxChars(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUMMARY_MAX_CHARS", "1200")
	writeConfig(t, home, "SUMMARY_MAX_CHARS=600\n")

	cfg, err := resolveDingTalkConfig()
	if err != nil {
		t.Fatalf("resolve config: %v", err)
	}

	if cfg.SummaryMaxChars != 600 {
		t.Fatalf("summary max chars = %d, want 600", cfg.SummaryMaxChars)
	}
}

func TestResolveDingTalkConfigClampsSummaryMaxChars(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want int
	}{
		{name: "below min", raw: "199", want: minSummaryMaxChars},
		{name: "above max", raw: "2049", want: maxSummaryMaxChars},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			writeConfig(t, home, "SUMMARY_MAX_CHARS="+tt.raw+"\n")

			cfg, err := resolveDingTalkConfig()
			if err != nil {
				t.Fatalf("resolve config: %v", err)
			}

			if cfg.SummaryMaxChars != tt.want {
				t.Fatalf("summary max chars = %d, want %d", cfg.SummaryMaxChars, tt.want)
			}
		})
	}
}

func TestRunUsesConfiguredSummaryMaxChars(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	var gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(r.Body)
		gotBody = body.String()
		fmt.Fprint(w, `{"errcode":0}`)
	}))
	defer server.Close()
	writeConfig(t, home, "DINGTALK_WEBHOOK='"+server.URL+"'\nSUMMARY_MAX_CHARS=200\n")

	summary := strings.Repeat("a", 201)
	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", fmt.Sprintf(`{
		"type":"agent-turn-complete",
		"cwd":"/tmp/demo-project",
		"last-assistant-message":%q
	}`, summary)}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if want := "摘要：" + strings.Repeat("a", 200) + "..."; !strings.Contains(gotBody, want) {
		t.Fatalf("request body %q does not contain truncated summary %q", gotBody, want)
	}
}

func TestBuildMessagePutsProjectAndSummaryBeforeMetadata(t *testing.T) {
	got := buildMessage(CodexNotification{
		CWD:                  "/tmp/demo-project",
		ThreadID:             "example-thread-id",
		TurnID:               "example-turn-id",
		LastAssistantMessage: "已定位并解决。",
	}, defaultSummaryMaxChars)

	want := "Codex 任务完成\n" +
		"项目：demo-project\n" +
		"摘要：已定位并解决。\n" +
		"目录：/tmp/demo-project\n" +
		"线程：example-thread-id\n" +
		"轮次：example-turn-id"
	if got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestRunSignsWebhookWhenSectokenConfigured(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	originalNow := now
	now = func() time.Time {
		return time.UnixMilli(1577262236757)
	}
	defer func() { now = originalNow }()

	var gotRawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRawQuery = r.URL.RawQuery
		fmt.Fprint(w, `{"errcode":0}`)
	}))
	defer server.Close()
	writeConfig(t, home, "DINGTALK_WEBHOOK='"+server.URL+"?access_token=dummy-access-token-for-test&timestamp=old&sign=old'\nDING_SECTOKEN='dummy-signing-secret-for-test'\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{"type":"agent-turn-complete"}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}

	values, err := url.ParseQuery(gotRawQuery)
	if err != nil {
		t.Fatalf("parse query %q: %v", gotRawQuery, err)
	}
	if values.Get("access_token") != "dummy-access-token-for-test" {
		t.Fatalf("access_token = %q", values.Get("access_token"))
	}
	if values.Get("timestamp") != "1577262236757" {
		t.Fatalf("timestamp = %q", values.Get("timestamp"))
	}
	wantSign, err := buildDingTalkSign("1577262236757", "dummy-signing-secret-for-test")
	if err != nil {
		t.Fatalf("build sign: %v", err)
	}
	if values.Get("sign") != wantSign {
		t.Fatalf("sign = %q, want %q", values.Get("sign"), wantSign)
	}
}

func TestRunDoesNotLeakSectokenWhenSignedWebhookFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"errcode":310000,"errmsg":"sign not match"}`)
	}))
	defer server.Close()
	writeConfig(t, home, "DINGTALK_WEBHOOK="+server.URL+"\nDING_SECTOKEN=dummy-signing-secret-for-test\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{"type":"agent-turn-complete"}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	gotErr := stderr.String()
	if strings.Contains(gotErr, "dummy-signing-secret-for-test") || strings.Contains(gotErr, server.URL) {
		t.Fatalf("stderr leaked secret: %q", gotErr)
	}
}

func TestRunDoesNotLeakWebhookWhenNetworkRequestFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeConfig(t, home, "DINGTALK_WEBHOOK='http://127.0.0.1:1/robot/send?access_token=dummy-access-token-for-test'\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{"type":"agent-turn-complete"}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	gotErr := stderr.String()
	if strings.Contains(gotErr, "dummy-access-token-for-test") || strings.Contains(gotErr, "127.0.0.1:1") {
		t.Fatalf("stderr leaked webhook: %q", gotErr)
	}
}

func TestRunDoesNotLeakWebhookFromNonSuccessHTTPBody(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "failed for access_token=dummy-access-token-for-test", http.StatusBadGateway)
	}))
	defer server.Close()
	writeConfig(t, home, "DINGTALK_WEBHOOK='"+server.URL+"?access_token=dummy-access-token-for-test'\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{"type":"agent-turn-complete"}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	gotErr := stderr.String()
	if strings.Contains(gotErr, "dummy-access-token-for-test") || strings.Contains(gotErr, server.URL) {
		t.Fatalf("stderr leaked webhook from response body: %q", gotErr)
	}
	if !strings.Contains(gotErr, "HTTP 502 Bad Gateway") {
		t.Fatalf("stderr = %q, want HTTP status", gotErr)
	}
}

func TestConcurrentRunsAreSafe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	var mu sync.Mutex
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		fmt.Fprint(w, `{"errcode":0}`)
	}))
	defer server.Close()
	writeConfig(t, home, "export DINGTALK_WEBHOOK_URL=\""+server.URL+"\"\n")

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var stderr bytes.Buffer
			if code := run([]string{"webhook-ainotify", `{"type":"agent-turn-complete"}`}, &stderr); code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if calls != 5 {
		t.Fatalf("webhook calls = %d, want 5", calls)
	}
}

func TestDingTalkTextPayloadUsesExpectedMessageContent(t *testing.T) {
	var got struct {
		MsgType string `json:"msgtype"`
		Text    struct {
			Content string `json:"content"`
		} `json:"text"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		fmt.Fprint(w, `{"errcode":0}`)
	}))
	defer server.Close()

	if err := sendDingTalkText(DingTalkConfig{Webhook: server.URL}, "Codex 任务完成\n项目：demo"); err != nil {
		t.Fatalf("send: %v", err)
	}

	if got.MsgType != "text" {
		t.Fatalf("msgtype = %q", got.MsgType)
	}
	if got.Text.Content != "Codex 任务完成\n项目：demo" {
		t.Fatalf("content = %q", got.Text.Content)
	}
}

func TestRunConfigAppendsNotifyAndBacksUpExistingConfig(t *testing.T) {
	originalNow := now
	now = func() time.Time {
		return time.Date(2026, 6, 4, 10, 11, 12, 0, time.Local)
	}
	defer func() { now = originalNow }()

	configPath := filepath.Join(t.TempDir(), "config.toml")
	original := "model = \"gpt-5\"\n"
	if err := os.WriteFile(configPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", "--config", "--codex-config", configPath, "--notify-bin", "/tmp/webhook-ainotify"}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if want := "notify = [\"/tmp/webhook-ainotify\"]"; !strings.Contains(string(content), want) {
		t.Fatalf("config = %q, want %q", string(content), want)
	}
	backupPath := configPath + ".20260604-101112.bak"
	backup, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backup) != original {
		t.Fatalf("backup = %q, want original %q", string(backup), original)
	}
}

func TestRunConfigChainsSkyComputerUseClient(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	original := `notify = ["/Users/me/.codex/computer-use/Codex Computer Use.app/Contents/SharedSupport/SkyComputerUseClient.app/Contents/MacOS/SkyComputerUseClient", "turn-ended"]` + "\n"
	if err := os.WriteFile(configPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", "--config", "--codex-config", configPath, "--notify-bin", "/tmp/webhook-ainotify"}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	want := `notify = ["/Users/me/.codex/computer-use/Codex Computer Use.app/Contents/SharedSupport/SkyComputerUseClient.app/Contents/MacOS/SkyComputerUseClient", "turn-ended", "--previous-notify", "[\"/tmp/webhook-ainotify\"]"]`
	if strings.TrimSpace(string(content)) != want {
		t.Fatalf("config = %q, want %q", strings.TrimSpace(string(content)), want)
	}
}

func TestRunConfigKeepsExistingPreviousNotifyWhenAlreadyConfigured(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	original := `notify = ["/Users/me/.codex/computer-use/Codex Computer Use.app/Contents/SharedSupport/SkyComputerUseClient.app/Contents/MacOS/SkyComputerUseClient", "turn-ended", "--previous-notify", "[\"/tmp/webhook-ainotify\"]"]` + "\n"
	if err := os.WriteFile(configPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", "--config", "--codex-config", configPath, "--notify-bin", "/tmp/webhook-ainotify"}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(content) != original {
		t.Fatalf("config changed: %q", string(content))
	}
	if backups, err := filepath.Glob(configPath + ".*.bak"); err != nil || len(backups) != 0 {
		t.Fatalf("backups = %v, err = %v; want none", backups, err)
	}
}

func TestRunConfigRefusesUnknownExistingNotify(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	original := "notify = [\"/tmp/other-notify\"]\n"
	if err := os.WriteFile(configPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", "--config", "--codex-config", configPath, "--notify-bin", "/tmp/webhook-ainotify"}, &stderr)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "unsupported existing notify") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(content) != original {
		t.Fatalf("config changed: %q", string(content))
	}
}

func writeConfig(t *testing.T, home string, content string) {
	t.Helper()
	path := filepath.Join(home, "webhook-ainotify.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}
