package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	configPath             = "~/webhook-ainotify.env"
	defaultSummaryMaxChars = 800
	minSummaryMaxChars     = 200
	maxSummaryMaxChars     = 2048
)

var webhookKeys = []string{
	"DINGTALK_WEBHOOK",
	"DINGTALK_WEBHOOK_URL",
	"WEBHOOK_URL",
}

var now = time.Now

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

type DingTalkConfig struct {
	Webhook         string
	Secret          string
	Source          string
	SummaryMaxChars int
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

	config, err := resolveDingTalkConfig()
	if err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to resolve webhook: %v\n", err)
		return 0
	}
	if config.Webhook == "" {
		fmt.Fprintf(stderr, "ainotify: no DingTalk webhook configured; checked %s and environment variables\n", configPath)
		return 0
	}

	if err := sendDingTalkText(config, buildMessage(notification, config.SummaryMaxChars)); err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to send DingTalk notification via %s: %v\n", config.Source, err)
		return 0
	}

	return 0
}

func resolveDingTalkConfig() (DingTalkConfig, error) {
	fileValues, err := readEnvFile(configPath)
	if err != nil {
		return DingTalkConfig{}, err
	}

	// webhook 兼容历史键名；DING_SECTOKEN 只用于钉钉加签，不参与日志输出。
	webhook, source := resolveValue(fileValues, webhookKeys)
	secret, _ := resolveValue(fileValues, []string{"DING_SECTOKEN"})
	summaryMaxChars := resolveSummaryMaxChars(fileValues)

	return DingTalkConfig{
		Webhook:         webhook,
		Secret:          secret,
		Source:          source,
		SummaryMaxChars: summaryMaxChars,
	}, nil
}

func resolveWebhook() (webhook string, source string, err error) {
	config, err := resolveDingTalkConfig()
	if err != nil {
		return "", "", err
	}
	return config.Webhook, config.Source, nil
}

func resolveValue(fileValues map[string]string, keys []string) (value string, source string) {
	// 配置文件优先，便于用户不重启 Codex 就切换 webhook 或加签密钥。
	for _, key := range keys {
		if value := strings.TrimSpace(fileValues[key]); value != "" {
			return value, configPath + ":" + key
		}
	}

	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value, "env:" + key
		}
	}

	return "", ""
}

func resolveSummaryMaxChars(fileValues map[string]string) int {
	raw, _ := resolveValue(fileValues, []string{"SUMMARY_MAX_CHARS"})
	if raw == "" {
		return defaultSummaryMaxChars
	}

	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return defaultSummaryMaxChars
	}
	return clampSummaryMaxChars(value)
}

func clampSummaryMaxChars(value int) int {
	if value < minSummaryMaxChars {
		return minSummaryMaxChars
	}
	if value > maxSummaryMaxChars {
		return maxSummaryMaxChars
	}
	return value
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

func buildMessage(notification CodexNotification, summaryMaxChars int) string {
	summary := strings.TrimSpace(notification.LastAssistantMessage)
	if summary == "" {
		summary = "Codex 已完成本轮任务。"
	}

	cwd := valueOrDash(notification.CWD)
	project := projectName(notification.CWD)
	threadID := valueOrDash(notification.ThreadID)
	turnID := valueOrDash(notification.TurnID)

	// 手机通知优先展示项目名和摘要，完整路径与 ID 放在后面供追踪。
	return fmt.Sprintf(
		"Codex 任务完成\n项目：%s\n摘要：%s\n目录：%s\n线程：%s\n轮次：%s",
		project,
		truncateRunes(summary, clampSummaryMaxChars(summaryMaxChars)),
		cwd,
		threadID,
		turnID,
	)
}

func projectName(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "-"
	}
	base := filepath.Base(filepath.Clean(cwd))
	if base == "." || base == string(filepath.Separator) {
		return "-"
	}
	return base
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

func sendDingTalkText(config DingTalkConfig, text string) error {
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

	webhook, err := signedWebhookURL(config)
	if err != nil {
		return errors.New("invalid DingTalk webhook URL")
	}

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Post(webhook, "application/json; charset=utf-8", bytes.NewReader(body))
	if err != nil {
		return errors.New("DingTalk request failed")
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("HTTP %s", resp.Status)
	}

	var dingtalkResp DingTalkResponse
	if err := json.Unmarshal(respBody, &dingtalkResp); err == nil && dingtalkResp.ErrCode != 0 {
		return fmt.Errorf("DingTalk errcode=%d errmsg=%s", dingtalkResp.ErrCode, dingtalkResp.ErrMsg)
	}

	return nil
}

func signedWebhookURL(config DingTalkConfig) (string, error) {
	webhook := strings.TrimSpace(config.Webhook)
	secret := strings.TrimSpace(config.Secret)
	if secret == "" {
		return webhook, nil
	}

	parsed, err := url.Parse(webhook)
	if err != nil {
		return "", err
	}

	timestamp := strconv.FormatInt(now().UnixMilli(), 10)
	sign, err := buildDingTalkSign(timestamp, secret)
	if err != nil {
		return "", err
	}

	// 钉钉加签要求 timestamp 与 sign 拼在 webhook query 中；这里用 net/url 避免破坏已有 access_token。
	query := parsed.Query()
	query.Set("timestamp", timestamp)
	query.Set("sign", sign)
	parsed.RawQuery = query.Encode()

	return parsed.String(), nil
}

func buildDingTalkSign(timestamp string, secret string) (string, error) {
	if timestamp == "" || secret == "" {
		return "", errors.New("missing timestamp or DingTalk secret")
	}

	// 钉钉官方规则：用 timestamp + "\n" + secret 作为签名串，secret 作为 HMAC-SHA256 key。
	stringToSign := timestamp + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	if _, err := mac.Write([]byte(stringToSign)); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}
