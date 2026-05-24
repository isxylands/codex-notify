package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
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
	for _, want := range []string{`"msgtype":"text"`, `"content":"Codex 任务完成`, `目录：/tmp/demo`, `线程：thread-1`, `轮次：turn-1`, `摘要：实现完成`} {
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
	writeConfig(t, home, "DINGTALK_WEBHOOK="+server.URL+"?access_token=secret-token\n")

	var stderr bytes.Buffer
	code := run([]string{"webhook-ainotify", `{"type":"agent-turn-complete"}`}, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	gotErr := stderr.String()
	if !strings.Contains(gotErr, "DingTalk errcode=310000") {
		t.Fatalf("stderr = %q, want DingTalk errcode", gotErr)
	}
	if strings.Contains(gotErr, "secret-token") || strings.Contains(gotErr, server.URL) {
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

func writeConfig(t *testing.T, home string, content string) {
	t.Helper()
	path := filepath.Join(home, "webhook-ainotify.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}
