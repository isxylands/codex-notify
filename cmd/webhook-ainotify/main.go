package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const configPath = "~/webhook-ainotify.env"

var webhookKeys = []string{
	"DINGTALK_WEBHOOK",
	"DINGTALK_WEBHOOK_URL",
	"WEBHOOK_URL",
}

type CodexNotification struct {
	Type                 string   `json:"type"`
	ThreadID             string   `json:"thread-id"`
	TurnID               string   `json:"turn-id"`
	CWD                  string   `json:"cwd"`
	InputMessages        []string `json:"input-messages"`
	LastAssistantMessage string   `json:"last-assistant-message"`
}

type DingTalkResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

func main() {
	os.Exit(run(os.Args, os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "ainotify: missing Codex notification JSON argument")
		return 0
	}

	var notification CodexNotification
	if err := json.Unmarshal([]byte(args[1]), &notification); err != nil {
		fmt.Fprintf(stderr, "ainotify: invalid Codex notification JSON: %v\n", err)
		return 0
	}

	if notification.Type != "agent-turn-complete" {
		return 0
	}

	webhook, source, err := resolveWebhook()
	if err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to resolve webhook: %v\n", err)
		return 0
	}
	if webhook == "" {
		fmt.Fprintf(stderr, "ainotify: no DingTalk webhook configured; checked %s and environment variables\n", configPath)
		return 0
	}

	if err := sendDingTalkText(webhook, buildMessage(notification)); err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to send DingTalk notification via %s: %v\n", source, err)
		return 0
	}

	return 0
}

func resolveWebhook() (webhook string, source string, err error) {
	fileValues, err := readEnvFile(configPath)
	if err != nil {
		return "", "", err
	}

	for _, key := range webhookKeys {
		if value := strings.TrimSpace(fileValues[key]); value != "" {
			return value, configPath + ":" + key, nil
		}
	}

	for _, key := range webhookKeys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value, "env:" + key, nil
		}
	}

	return "", "", nil
}

func readEnvFile(path string) (map[string]string, error) {
	result := make(map[string]string)

	expanded, err := expandHome(path)
	if err != nil {
		return result, err
	}

	file, err := os.Open(expanded)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return result, nil
		}
		return result, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		result[key] = unquoteEnvValue(strings.TrimSpace(value))
	}

	if err := scanner.Err(); err != nil {
		return result, err
	}

	return result, nil
}

func expandHome(path string) (string, error) {
	if path == "~" {
		return os.UserHomeDir()
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return home + path[1:], nil
	}
	return path, nil
}

func unquoteEnvValue(value string) string {
	if len(value) < 2 {
		return value
	}

	first := value[0]
	last := value[len(value)-1]
	if first == '"' && last == '"' {
		unquoted, err := strconv.Unquote(value)
		if err == nil {
			return unquoted
		}
		return value[1 : len(value)-1]
	}
	if first == '\'' && last == '\'' {
		return value[1 : len(value)-1]
	}
	return value
}

func buildMessage(notification CodexNotification) string {
	summary := strings.TrimSpace(notification.LastAssistantMessage)
	if summary == "" {
		summary = "Codex 已完成本轮任务。"
	}

	cwd := valueOrDash(notification.CWD)
	threadID := valueOrDash(notification.ThreadID)
	turnID := valueOrDash(notification.TurnID)

	return fmt.Sprintf(
		"Codex 任务完成\n目录：%s\n线程：%s\n轮次：%s\n摘要：%s",
		cwd,
		threadID,
		turnID,
		truncateRunes(summary, 800),
	)
}

func valueOrDash(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "-"
	}
	return value
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "..."
}

func sendDingTalkText(webhook string, text string) error {
	payload := map[string]any{
		"msgtype": "text",
		"text": map[string]string{
			"content": text,
		},
		"at": map[string]any{
			"isAtAll": false,
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Post(webhook, "application/json; charset=utf-8", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("HTTP %s: %s", resp.Status, strings.TrimSpace(string(respBody)))
	}

	var dingtalkResp DingTalkResponse
	if err := json.Unmarshal(respBody, &dingtalkResp); err == nil && dingtalkResp.ErrCode != 0 {
		return fmt.Errorf("DingTalk errcode=%d errmsg=%s", dingtalkResp.ErrCode, dingtalkResp.ErrMsg)
	}

	return nil
}
