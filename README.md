# codex-notify

Go 编写的 Codex `notify` 外部通知程序。Codex 触发 `agent-turn-complete` 事件后，本程序读取 Codex 传入的 JSON 参数，并向钉钉自定义机器人 webhook 发送一条 `text` 消息。

## 功能边界

- 只支持钉钉自定义机器人 webhook。
- webhook 配置优先读取 `~/webhook-ainotify.env`，其次读取环境变量。
- 配置文件每次执行都会重新读取，修改 webhook 后不需要重新编译，也不需要重启 Codex。
- 只处理 `type == "agent-turn-complete"`，其他事件直接忽略。
- 程序遇到配置缺失、JSON 错误、钉钉返回错误时都会返回退出码 `0`，避免阻断 Codex 主流程。
- 日志不会打印 webhook 地址，避免泄露 `access_token`。
- 无第三方 Go 依赖。

暂不支持飞书、钉钉加签自动计算、Markdown 富文本、本地持久日志和重试队列。

## 构建

```bash
go build ./cmd/webhook-ainotify
```

安装到 Codex 常用本地 bin 目录：

```bash
mkdir -p ~/.codex/bin
go build -o ~/.codex/bin/webhook-ainotify ./cmd/webhook-ainotify
chmod +x ~/.codex/bin/webhook-ainotify
```

## 配置钉钉 webhook

创建固定配置文件：

```bash
cat > ~/webhook-ainotify.env <<'EOF'
DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=xxxx'
EOF

chmod 600 ~/webhook-ainotify.env
```

支持的键和优先级如下：

```text
~/webhook-ainotify.env 中的 DINGTALK_WEBHOOK
> ~/webhook-ainotify.env 中的 DINGTALK_WEBHOOK_URL
> ~/webhook-ainotify.env 中的 WEBHOOK_URL
> 环境变量 DINGTALK_WEBHOOK
> 环境变量 DINGTALK_WEBHOOK_URL
> 环境变量 WEBHOOK_URL
```

建议钉钉机器人安全设置使用“关键词”，关键词配置为：

```text
Codex
```

程序发送的消息固定以 `Codex 任务完成` 开头。

## 配置 Codex

编辑用户级配置文件：

```bash
~/.codex/config.toml
```

增加：

```toml
notify = ["/Users/liushen/.codex/bin/webhook-ainotify"]
```

不要写成 `~/.codex/bin/webhook-ainotify`，因为 Codex 不一定像 shell 一样展开 `~`。

修改 `~/.codex/config.toml` 后，建议重启 Codex App。修改 `~/webhook-ainotify.env` 后不需要重启 Codex App，因为程序每次执行都会重新读取配置文件。

## 手工测试

使用当前 `~/webhook-ainotify.env` 发送一次测试通知：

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

预期：钉钉群收到一条文本消息，内容包含 `Codex 任务完成`、目录、线程、轮次和摘要。

## 验证

```bash
go test ./...
go build -o /tmp/webhook-ainotify ./cmd/webhook-ainotify
```
