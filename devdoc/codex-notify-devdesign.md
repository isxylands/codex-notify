## 一、项目目标

开发一个 Go 编写的 Codex `notify` 外部通知程序。当 Codex 一轮回答完成并触发 `agent-turn-complete` 事件时，程序读取 Codex 传入的 JSON 参数，然后向钉钉自定义机器人 webhook 发送一条文本通知。

Codex 官方 `notify` 会把一个 JSON 通知对象作为单个命令行参数传给外部程序，字段通常包括 `type`、`thread-id`、`turn-id`、`cwd`、`input-messages`、`last-assistant-message`。([OpenAI 开发者][2])

## 二、功能范围

### 必须实现

1. 使用 Go 实现，编译成单个二进制文件。
2. 只支持钉钉 webhook，不支持飞书。
3. 支持两种 webhook 配置来源：

   * 环境变量。
   * 本机配置文件：`~/webhook-ainotify.env`。
4. 如果环境变量和配置文件都存在，**配置文件优先**。
5. 配置文件每次执行时重新读取。
6. 只处理 `type == "agent-turn-complete"` 的事件。
7. 钉钉消息使用 `text` 类型，消息内容以 `Codex 任务完成` 开头。
8. 不打印 webhook 地址，避免泄露 token。
9. 无第三方 Go 依赖。

### 暂不实现

1. 不实现飞书。
2. 不实现加签自动计算。
3. 不实现 Markdown 富文本。
4. 不实现本地持久日志文件。
5. 不实现重试队列。

钉钉文本消息格式使用 `msgtype: "text"` 和 `text.content`；如果自定义机器人启用了加签安全设置，则调用时需要拼接 `timestamp` 和 `sign`，这版先不处理加签。钉钉自定义机器人还有限流，每个机器人每分钟最多 20 条。([钉钉 API][3])

---

## 三、配置约定

### 1. 环境变量

优先识别：

```bash
DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=xxxx'
```

兼容识别：

```bash
DINGTALK_WEBHOOK_URL='https://oapi.dingtalk.com/robot/send?access_token=xxxx'
WEBHOOK_URL='https://oapi.dingtalk.com/robot/send?access_token=xxxx'
```

优先级：

```text
~/webhook-ainotify.env 中的 DINGTALK_WEBHOOK
> ~/webhook-ainotify.env 中的 DINGTALK_WEBHOOK_URL
> ~/webhook-ainotify.env 中的 WEBHOOK_URL
> 环境变量 DINGTALK_WEBHOOK
> 环境变量 DINGTALK_WEBHOOK_URL
> 环境变量 WEBHOOK_URL
```

### 2. 本机配置文件

路径固定为：

```bash
~/webhook-ainotify.env
```

示例内容：

```bash
DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=xxxx'
```

建议权限：

```bash
chmod 600 ~/webhook-ainotify.env
```

---

## 四、目标目录结构

```text
codex-dingtalk-notify/
├── go.mod
├── README.md
└── cmd/
    └── webhook-ainotify/
        └── main.go
```

---

## 五、`go.mod`

```go
module codex-dingtalk-notify

go 1.22
```

---

## 六、`cmd/webhook-ainotify/main.go`

```go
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

	var n CodexNotification
	if err := json.Unmarshal([]byte(args[1]), &n); err != nil {
		fmt.Fprintf(stderr, "ainotify: invalid Codex notification JSON: %v\n", err)
		return 0
	}

	if n.Type != "agent-turn-complete" {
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

	text := buildMessage(n)

	if err := sendDingTalkText(webhook, text); err != nil {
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

		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)

		if key == "" {
			continue
		}

		result[key] = unquoteEnvValue(value)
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

func buildMessage(n CodexNotification) string {
	summary := strings.TrimSpace(n.LastAssistantMessage)
	if summary == "" {
		summary = "Codex 已完成本轮任务。"
	}

	cwd := strings.TrimSpace(n.CWD)
	if cwd == "" {
		cwd = "-"
	}

	threadID := strings.TrimSpace(n.ThreadID)
	if threadID == "" {
		threadID = "-"
	}

	turnID := strings.TrimSpace(n.TurnID)
	if turnID == "" {
		turnID = "-"
	}

	return fmt.Sprintf(
		"Codex 任务完成\n目录：%s\n线程：%s\n轮次：%s\n摘要：%s",
		cwd,
		threadID,
		turnID,
		truncateRunes(summary, 800),
	)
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

	client := &http.Client{
		Timeout: 8 * time.Second,
	}

	resp, err := client.Post(webhook, "application/json; charset=utf-8", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %s: %s", resp.Status, strings.TrimSpace(string(respBody)))
	}

	var dingtalkResp DingTalkResponse
	if err := json.Unmarshal(respBody, &dingtalkResp); err == nil {
		if dingtalkResp.ErrCode != 0 {
			return fmt.Errorf("DingTalk errcode=%d errmsg=%s", dingtalkResp.ErrCode, dingtalkResp.ErrMsg)
		}
	}

	return nil
}
```

---

## 七、构建与安装

```bash
mkdir -p ~/.codex/bin
go build -o ~/.codex/bin/webhook-ainotify ./cmd/webhook-ainotify
chmod +x ~/.codex/bin/webhook-ainotify
```

---

## 八、配置 Codex App

编辑用户级配置：

```bash
~/.codex/config.toml
```

增加：

```toml
notify = ["/Users/你的用户名/.codex/bin/webhook-ainotify"]
```

注意必须替换成真实绝对路径。不要写成：

```toml
notify = ["~/.codex/bin/webhook-ainotify"]
```

因为 `~` 不一定会被 Codex 当成 shell 一样展开。

修改 `~/.codex/config.toml` 后，重启 Codex App。

---

## 九、配置钉钉 webhook

创建：

```bash
cat > ~/webhook-ainotify.env <<'EOF'
DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=xxxx'
EOF

chmod 600 ~/webhook-ainotify.env
```

建议钉钉机器人安全设置使用“关键词”，关键词配置为：

```text
Codex
```

因为程序发出的通知固定包含：

```text
Codex 任务完成
```

---

## 十、手工测试

```bash
~/.codex/bin/webhook-ainotify '{
  "type": "agent-turn-complete",
  "thread-id": "test-thread",
  "turn-id": "test-turn",
  "cwd": "/tmp/demo-project",
  "input-messages": ["测试 Codex 通知"],
  "last-assistant-message": "这是一次手工测试通知。"
}'
```

预期结果：钉钉群收到一条文本消息。

测试环境变量兜底：

```bash
mv ~/webhook-ainotify.env ~/webhook-ainotify.env.bak

DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=xxxx' \
~/.codex/bin/webhook-ainotify '{
  "type": "agent-turn-complete",
  "thread-id": "env-test-thread",
  "turn-id": "env-test-turn",
  "cwd": "/tmp/demo-project",
  "last-assistant-message": "这是环境变量兜底测试。"
}'

mv ~/webhook-ainotify.env.bak ~/webhook-ainotify.env
```

---

## 十一、验收标准

1. `go build ./cmd/webhook-ainotify` 成功。
2. 未配置 webhook 时，程序不崩溃，不打印 token，退出码为 0。
3. 配置 `DINGTALK_WEBHOOK` 环境变量时，可以发送通知。
4. 配置 `~/webhook-ainotify.env` 时，可以发送通知。
5. 环境变量和配置文件都存在时，使用配置文件中的 webhook。
6. 非 `agent-turn-complete` 事件不发送通知。
7. 钉钉返回非 0 `errcode` 时，程序向 stderr 输出错误，但不影响 Codex 主流程。
8. 修改 `~/webhook-ainotify.env` 后，不需要重新编译程序。
9. 修改 `~/.codex/config.toml` 后，重启 Codex App 再验证。

---

## 十二、编写README

在 README.md 中写清：

```text
1. 如何 go build。
2. 如何安装到 ~/.codex/bin/webhook-ainotify。
3. 如何配置 ~/webhook-ainotify.env。
4. 如何配置 ~/.codex/config.toml 的 notify。
5. 如何手工构造 Codex JSON 测试。
6. 说明修改 ~/.codex/config.toml 后建议重启 Codex App；修改 ~/webhook-ainotify.env 后不需要重启，因为程序每次执行都会重新读取。
```

结论：**`notify` 配置变更本身建议重启 Codex App；Go 通知程序可以按上面的交接包实现，并且 webhook 配置文件变更可以做到下一次通知即时生效。**

[1]: https://developers.openai.com/codex/app/settings "Settings – Codex app | OpenAI Developers"
[2]: https://developers.openai.com/codex/config-advanced "Advanced Configuration – Codex | OpenAI Developers"
[3]: https://dingtalk.apifox.cn/api-140275634 "自定义机器人发送群消息 - 钉钉 API"
