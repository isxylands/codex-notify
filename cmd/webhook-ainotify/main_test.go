package main

import (
	"bytes"
	"encoding/json"
	"errors"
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

const (
	titleGenerationInput        = "provide a short title for a task\nshown in the UI to represent the prompt\nreturn a structured title field and structured description field"
	titleUpdateInput            = "current title\ndo not respond with prose\nreturn a structured description field"
	titleUpdateCapitalizedInput = "Current title\nDo not respond with prose\nreturn a structured description field"
	titleUpdateMixedCaseInput   = "cUrReNt TiTlE\ndO nOt ReSpOnD with prose\nreturn a StRuCtUrEd DeScRiPtIoN fIeLd"
)

func TestClassifyInternalTitleTurn(t *testing.T) {
	tests := []struct {
		name     string
		messages []string
		want     internalTitleKind
	}{
		{name: "generation", messages: []string{titleGenerationInput}, want: internalTitleGeneration},
		{name: "description update", messages: []string{titleUpdateInput}, want: internalTitleDescriptionUpdate},
		{name: "description update capitalized", messages: []string{titleUpdateCapitalizedInput}, want: internalTitleDescriptionUpdate},
		{name: "description update mixed case", messages: []string{titleUpdateMixedCaseInput}, want: internalTitleDescriptionUpdate},
		{name: "generation fragments split", messages: []string{"provide a short title for a task", "shown in the UI to represent the prompt", "structured title field and structured description field"}, want: internalTitleNone},
		{name: "generation fragment missing", messages: []string{"provide a short title for a task\nstructured title field and structured description field"}, want: internalTitleNone},
		{name: "description fragment missing", messages: []string{"current title\nstructured description field"}, want: internalTitleNone},
		{name: "description fragments split", messages: []string{"current title", "do not respond", "structured description field"}, want: internalTitleNone},
		{name: "description spacing changed", messages: []string{"current  title\ndo not respond\nstructured description field"}, want: internalTitleNone},
		{name: "description punctuation changed", messages: []string{"current-title\ndo not respond\nstructured description field"}, want: internalTitleNone},
		{name: "description translated", messages: []string{"当前标题\n不要回复\n结构化描述字段"}, want: internalTitleNone},
		{name: "both in one message", messages: []string{titleGenerationInput + "\n" + titleUpdateInput}, want: internalTitleNone},
		{name: "both in separate messages", messages: []string{titleGenerationInput, titleUpdateInput}, want: internalTitleNone},
		{name: "generation remains case sensitive", messages: []string{strings.ToUpper(titleGenerationInput)}, want: internalTitleNone},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := classifyInternalTitleTurn(test.messages); got != test.want {
				t.Fatalf("classifyInternalTitleTurn() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestIsStructuredTitleResponse(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    bool
	}{
		{name: "standard", message: `{"title":"Example task","description":"Example description"}`, want: true},
		{name: "key order and whitespace", message: "  {\n\"description\":\" Example description \",\"title\":\" Example task \"}\n ", want: true},
		{name: "missing description", message: `{"title":"Example task"}`},
		{name: "extra field", message: `{"title":"Example task","description":"Example description","status":"done"}`},
		{name: "empty title", message: `{"title":" ","description":"Example description"}`},
		{name: "non string", message: `{"title":1,"description":"Example description"}`},
		{name: "null", message: `{"title":null,"description":"Example description"}`},
		{name: "array", message: `[{"title":"Example task","description":"Example description"}]`},
		{name: "invalid", message: `{"title":`},
		{name: "external text", message: `result: {"title":"Example task","description":"Example description"}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isStructuredTitleResponse(test.message); got != test.want {
				t.Fatalf("isStructuredTitleResponse(%q) = %t, want %t", test.message, got, test.want)
			}
		})
	}
}

func TestIsStructuredTitleDescriptionUpdate(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    bool
	}{
		{name: "standard", message: `{"description":"Example description"}`, want: true},
		{name: "whitespace", message: " \n{\"description\":\" Example description \"}\n", want: true},
		{name: "title response", message: `{"title":"Example task","description":"Example description"}`},
		{name: "extra field", message: `{"description":"Example description","status":"done"}`},
		{name: "empty", message: `{"description":" "}`},
		{name: "non string", message: `{"description":1}`},
		{name: "null", message: `{"description":null}`},
		{name: "array", message: `[{"description":"Example description"}]`},
		{name: "invalid", message: `{"description":`},
		{name: "external text", message: `result: {"description":"Example description"}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isStructuredTitleDescriptionUpdate(test.message); got != test.want {
				t.Fatalf("isStructuredTitleDescriptionUpdate(%q) = %t, want %t", test.message, got, test.want)
			}
		})
	}
}

func TestShouldSkipNotification(t *testing.T) {
	titleOutput := `{"title":"Example task","description":"Example description"}`
	descriptionOutput := `{"description":"Example description"}`
	tests := []struct {
		name          string
		notification  CodexNotification
		filterEnabled bool
		wantKind      internalTitleKind
		wantSkip      bool
	}{
		{name: "generation", notification: CodexNotification{InputMessages: []string{titleGenerationInput}, LastAssistantMessage: titleOutput}, filterEnabled: true, wantKind: internalTitleGeneration, wantSkip: true},
		{name: "description update", notification: CodexNotification{InputMessages: []string{titleUpdateInput}, LastAssistantMessage: descriptionOutput}, filterEnabled: true, wantKind: internalTitleDescriptionUpdate, wantSkip: true},
		{name: "description update capitalized", notification: CodexNotification{InputMessages: []string{titleUpdateCapitalizedInput}, LastAssistantMessage: descriptionOutput}, filterEnabled: true, wantKind: internalTitleDescriptionUpdate, wantSkip: true},
		{name: "description update mixed case", notification: CodexNotification{InputMessages: []string{titleUpdateMixedCaseInput}, LastAssistantMessage: descriptionOutput}, filterEnabled: true, wantKind: internalTitleDescriptionUpdate, wantSkip: true},
		{name: "description update capitalized with plain text", notification: CodexNotification{InputMessages: []string{titleUpdateCapitalizedInput}, LastAssistantMessage: "Example task"}, filterEnabled: true},
		{name: "description update capitalized with generation output", notification: CodexNotification{InputMessages: []string{titleUpdateCapitalizedInput}, LastAssistantMessage: titleOutput}, filterEnabled: true},
		{name: "normal business task with description json", notification: CodexNotification{InputMessages: []string{"Summarize the example project"}, LastAssistantMessage: descriptionOutput}, filterEnabled: true},
		{name: "generation input with description output", notification: CodexNotification{InputMessages: []string{titleGenerationInput}, LastAssistantMessage: descriptionOutput}, filterEnabled: true},
		{name: "description input with generation output", notification: CodexNotification{InputMessages: []string{titleUpdateInput}, LastAssistantMessage: titleOutput}, filterEnabled: true},
		{name: "both inputs in one message", notification: CodexNotification{InputMessages: []string{titleGenerationInput + "\n" + titleUpdateInput}, LastAssistantMessage: titleOutput}, filterEnabled: true},
		{name: "both inputs in separate messages", notification: CodexNotification{InputMessages: []string{titleGenerationInput, titleUpdateInput}, LastAssistantMessage: descriptionOutput}, filterEnabled: true},
		{name: "normal business task with title json", notification: CodexNotification{InputMessages: []string{"Summarize the example project"}, LastAssistantMessage: titleOutput}, filterEnabled: true},
		{name: "matching input with plain text", notification: CodexNotification{InputMessages: []string{titleGenerationInput}, LastAssistantMessage: "Example task"}, filterEnabled: true},
		{name: "disabled generation", notification: CodexNotification{InputMessages: []string{titleGenerationInput}, LastAssistantMessage: titleOutput}, filterEnabled: false},
		{name: "disabled description update", notification: CodexNotification{InputMessages: []string{titleUpdateInput}, LastAssistantMessage: descriptionOutput}, filterEnabled: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotKind, gotSkip := shouldSkipNotification(test.notification, test.filterEnabled)
			if gotKind != test.wantKind || gotSkip != test.wantSkip {
				t.Fatalf("shouldSkipNotification() = (%d, %t), want (%d, %t)", gotKind, gotSkip, test.wantKind, test.wantSkip)
			}
		})
	}
}

func TestResolveFilterInternalTitleTurns(t *testing.T) {
	tests := []struct {
		name        string
		fileValue   *string
		envValue    *string
		want        bool
		wantInvalid bool
	}{
		{name: "default", want: true},
		{name: "environment false", envValue: stringPointer("false")},
		{name: "file overrides environment", fileValue: stringPointer("false"), envValue: stringPointer("true")},
		{name: "one", fileValue: stringPointer("1"), want: true},
		{name: "zero", fileValue: stringPointer("0")},
		{name: "invalid", fileValue: stringPointer("not-a-bool"), wantInvalid: true},
		{name: "explicit empty is invalid", fileValue: stringPointer(""), wantInvalid: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(filterInternalTitleTurnsKey, "")
			if test.envValue == nil {
				if err := os.Unsetenv(filterInternalTitleTurnsKey); err != nil {
					t.Fatalf("unset environment: %v", err)
				}
			} else {
				t.Setenv(filterInternalTitleTurnsKey, *test.envValue)
			}
			values := map[string]string{}
			if test.fileValue != nil {
				values[filterInternalTitleTurnsKey] = *test.fileValue
			}
			got, invalid := resolveFilterInternalTitleTurns(values)
			if got != test.want || invalid != test.wantInvalid {
				t.Fatalf("resolveFilterInternalTitleTurns() = (%t, %t), want (%t, %t)", got, invalid, test.want, test.wantInvalid)
			}
		})
	}
}

func TestResolveDingTalkConfigIncludesFilterState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(filterInternalTitleTurnsKey, "true")
	writeConfig(t, home, filterInternalTitleTurnsKey+"=false\n")

	config, err := resolveDingTalkConfig()
	if err != nil {
		t.Fatalf("resolve config: %v", err)
	}
	if config.FilterInternalTitleTurns || config.FilterInternalTitleTurnsInvalid {
		t.Fatalf("filter state = (%t, %t), want (false, false)", config.FilterInternalTitleTurns, config.FilterInternalTitleTurnsInvalid)
	}
}

func TestRunFiltersOnlySameBranchInternalTitleTurns(t *testing.T) {
	titleOutput := `{"title":"Example task","description":"Example description"}`
	descriptionOutput := `{"description":"Example description"}`
	tests := []struct {
		name         string
		messages     []string
		output       string
		filterConfig string
		wantCalls    int
		wantStderr   string
	}{
		{name: "generation", messages: []string{titleGenerationInput}, output: titleOutput, wantStderr: "ainotify: skipped notification reason=internal-title-generation\n"},
		{name: "description update", messages: []string{titleUpdateInput}, output: descriptionOutput, wantStderr: "ainotify: skipped notification reason=internal-title-description-update\n"},
		{name: "description update capitalized", messages: []string{titleUpdateCapitalizedInput}, output: descriptionOutput, wantStderr: "ainotify: skipped notification reason=internal-title-description-update\n"},
		{name: "disabled", messages: []string{titleGenerationInput}, output: titleOutput, filterConfig: "false", wantCalls: 1},
		{name: "input only", messages: []string{titleGenerationInput}, output: "Example task completed", wantCalls: 1},
		{name: "output only", messages: []string{"Complete the example task"}, output: titleOutput, wantCalls: 1},
		{name: "both in one message", messages: []string{titleGenerationInput + "\n" + titleUpdateInput}, output: titleOutput, wantCalls: 1},
		{name: "both in separate messages", messages: []string{titleGenerationInput, titleUpdateInput}, output: descriptionOutput, wantCalls: 1},
		{name: "generation input description output", messages: []string{titleGenerationInput}, output: descriptionOutput, wantCalls: 1},
		{name: "description input generation output", messages: []string{titleUpdateInput}, output: titleOutput, wantCalls: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				fmt.Fprint(w, `{"errcode":0}`)
			}))
			defer server.Close()
			content := "DINGTALK_WEBHOOK=" + server.URL + "\n"
			if test.filterConfig != "" {
				content += filterInternalTitleTurnsKey + "=" + test.filterConfig + "\n"
			}
			writeConfig(t, home, content)

			payload, err := json.Marshal(CodexNotification{
				Type:                 "agent-turn-complete",
				InputMessages:        test.messages,
				LastAssistantMessage: test.output,
			})
			if err != nil {
				t.Fatalf("marshal notification: %v", err)
			}
			var stderr bytes.Buffer
			if code := run([]string{"webhook-ainotify", string(payload)}, &stderr); code != 0 {
				t.Fatalf("exit code = %d", code)
			}
			if calls != test.wantCalls {
				t.Fatalf("webhook calls = %d, want %d", calls, test.wantCalls)
			}
			if stderr.String() != test.wantStderr {
				t.Fatalf("stderr = %q, want %q", stderr.String(), test.wantStderr)
			}
		})
	}
}

func TestRunInvalidFilterDisablesFilteringWithoutLeakingValue(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprint(w, `{"errcode":0}`)
	}))
	defer server.Close()
	writeConfig(t, home, "DINGTALK_WEBHOOK="+server.URL+"\n"+filterInternalTitleTurnsKey+"=dummy-invalid-filter-value\n")
	payload, _ := json.Marshal(CodexNotification{Type: "agent-turn-complete", InputMessages: []string{titleGenerationInput}, LastAssistantMessage: `{"title":"Example","description":"Example"}`})

	var stderr bytes.Buffer
	if code := run([]string{"webhook-ainotify", string(payload)}, &stderr); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if calls != 1 {
		t.Fatalf("webhook calls = %d, want 1", calls)
	}
	if got := stderr.String(); got != "ainotify: invalid FILTER_INTERNAL_TITLE_TURNS; filtering disabled\n" || strings.Contains(got, "dummy-invalid-filter-value") {
		t.Fatalf("stderr = %q", got)
	}
}

func TestSetFilterEnabled(t *testing.T) {
	tests := []struct {
		name     string
		original *string
		want     string
	}{
		{name: "file absent", want: "FILTER_INTERNAL_TITLE_TURNS=false\n"},
		{name: "key absent", original: stringPointer("DINGTALK_WEBHOOK=https://example.invalid/hook\n"), want: "DINGTALK_WEBHOOK=https://example.invalid/hook\nFILTER_INTERNAL_TITLE_TURNS=false\n"},
		{name: "key absent no final newline", original: stringPointer("DING_SECTOKEN=dummy-signing-secret-for-test"), want: "DING_SECTOKEN=dummy-signing-secret-for-test\nFILTER_INTERNAL_TITLE_TURNS=false"},
		{name: "single quoted key", original: stringPointer("FILTER_INTERNAL_TITLE_TURNS='true'\nDINGTALK_WEBHOOK=https://example.invalid/hook\n"), want: "FILTER_INTERNAL_TITLE_TURNS=false\nDINGTALK_WEBHOOK=https://example.invalid/hook\n"},
		{name: "duplicates and comment", original: stringPointer("# FILTER_INTERNAL_TITLE_TURNS=true\nFILTER_INTERNAL_TITLE_TURNS=true\nDING_SECTOKEN=dummy-signing-secret-for-test\nexport FILTER_INTERNAL_TITLE_TURNS=1\n"), want: "# FILTER_INTERNAL_TITLE_TURNS=true\nFILTER_INTERNAL_TITLE_TURNS=false\nDING_SECTOKEN=dummy-signing-secret-for-test\n"},
	}

	for _, enabled := range []bool{false, true} {
		for _, test := range tests {
			t.Run(fmt.Sprintf("enabled=%t/%s", enabled, test.name), func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "webhook-ainotify.env")
				if test.original != nil {
					if err := os.WriteFile(path, []byte(*test.original), 0o644); err != nil {
						t.Fatalf("write original: %v", err)
					}
				}
				backup, err := setFilterEnabled(path, enabled)
				if err != nil {
					t.Fatalf("set filter: %v", err)
				}
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read result: %v", err)
				}
				want := strings.ReplaceAll(test.want, "=false", fmt.Sprintf("=%t", enabled))
				if string(got) != want {
					t.Fatalf("result = %q, want %q", string(got), want)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("result mode = %v, err = %v; want 0600", info.Mode().Perm(), err)
				}
				if test.original == nil {
					if backup != "" {
						t.Fatalf("backup = %q, want empty", backup)
					}
				} else {
					backupContent, err := os.ReadFile(backup)
					if err != nil || string(backupContent) != *test.original {
						t.Fatalf("backup content = %q, err = %v", string(backupContent), err)
					}
					backupInfo, err := os.Stat(backup)
					if err != nil || backupInfo.Mode().Perm() != 0o600 {
						t.Fatalf("backup mode = %v, err = %v; want 0600", backupInfo.Mode().Perm(), err)
					}
				}
			})
		}
	}
}

func TestSetFilterEnabledWriteFailurePreservesOriginal(t *testing.T) {
	testSetFilterFailurePreservesOriginalForBothStates(t, func(path string, ops *atomicFileOps) {
		originalOpen := ops.openFile
		ops.openFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
			if strings.Contains(filepath.Base(name), ".filter-new.") {
				file, err := originalOpen(name, flag, perm)
				if err != nil {
					return nil, err
				}
				_ = file.Close()
				return os.Open(name)
			}
			return originalOpen(name, flag, perm)
		}
	})
}

func TestSetFilterEnabledRenameFailurePreservesOriginal(t *testing.T) {
	testSetFilterFailurePreservesOriginalForBothStates(t, func(path string, ops *atomicFileOps) {
		originalRename := ops.rename
		ops.rename = func(oldPath, newPath string) error {
			if newPath == path {
				return errors.New("injected rename failure")
			}
			return originalRename(oldPath, newPath)
		}
	})
}

func TestSetFilterEnabledVerificationFailureRestoresOriginal(t *testing.T) {
	testSetFilterFailurePreservesOriginalForBothStates(t, func(path string, ops *atomicFileOps) {
		originalRead := ops.readFile
		pathReads := 0
		ops.readFile = func(name string) ([]byte, error) {
			if name == path {
				pathReads++
				if pathReads == 2 {
					return nil, errors.New("injected verification failure")
				}
			}
			return originalRead(name)
		}
	})
}

func TestRunSetFilterEnabledCommandIsSanitized(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "webhook-ainotify.env")
			original := "DING_SECTOKEN=dummy-signing-secret-for-test\nDINGTALK_WEBHOOK=https://example.invalid/hook\n"
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			var stderr bytes.Buffer
			option := fmt.Sprintf("--set-filter-enabled=%t", enabled)
			if code := run([]string{"webhook-ainotify", option, "--env-file", path}, &stderr); code != 0 {
				t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
			}
			want := fmt.Sprintf("ainotify: FILTER_INTERNAL_TITLE_TURNS=%t\n", enabled)
			if got := stderr.String(); got != want || strings.Contains(got, "dummy-signing-secret-for-test") {
				t.Fatalf("stderr = %q, want %q", got, want)
			}
		})
	}
}

func testSetFilterFailurePreservesOriginalForBothStates(t *testing.T, inject func(string, *atomicFileOps)) {
	t.Helper()
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			testSetFilterFailurePreservesOriginal(t, enabled, inject)
		})
	}
}

func testSetFilterFailurePreservesOriginal(t *testing.T, enabled bool, inject func(string, *atomicFileOps)) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "webhook-ainotify.env")
	original := fmt.Sprintf("DINGTALK_WEBHOOK=https://example.invalid/hook\nFILTER_INTERNAL_TITLE_TURNS=%t\n", !enabled)
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatalf("write original: %v", err)
	}
	ops := defaultAtomicFileOps
	inject(path, &ops)
	if _, err := setFilterEnabledWithOps(path, enabled, ops); err == nil {
		t.Fatal("set filter succeeded, want failure")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read original after failure: %v", err)
	}
	if string(got) != original {
		t.Fatalf("original changed after failure: %q", string(got))
	}
	newFiles, err := filepath.Glob(filepath.Join(dir, ".webhook-ainotify.env.filter-new.*"))
	if err != nil || len(newFiles) != 0 {
		t.Fatalf("owned temporary files = %v, err = %v; want none", newFiles, err)
	}
}

func stringPointer(value string) *string {
	return &value
}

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
