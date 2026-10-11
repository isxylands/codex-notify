# codex-notify

让 Codex 完成任务时主动告诉你。

用 Codex 工作时（不限于编码），一轮任务可能跑半小时、一小时，甚至更久（目前我让它跑的最长的一次编码，用了十几个小时）。我们不应该一直盯着屏幕，或是反复拿手机确认它有没有搞定，应该让它完成的时候通知我们。`codex-notify` 就是让它做这件事：当 Codex 本轮任务完成后，把“完成了、在哪个项目、结果摘要是什么”主动推送到钉钉，让你可以放心离开，等通知回来。

这是一个 Go 编写的 Codex `notify` 外部通知程序。Codex 触发 `agent-turn-complete` 事件后，本程序读取 Codex 传入的 JSON 参数，并向钉钉自定义机器人 webhook 发送一条 `text` 消息。

## 功能边界

- 目前只支持钉钉自定义机器人 webhook。（其他渠道的通知可按需自行Vibe Coding）
- webhook 配置优先读取 `~/webhook-ainotify.env`，其次读取环境变量。
- 支持钉钉加签机器人，密钥配置项为 `DING_SECTOKEN`。
- 摘要最大字符数可通过 `SUMMARY_MAX_CHARS` 配置，默认 800，取值范围 200 到 2048，越界会自动校准。
- 默认过滤两类 Codex 内部标题元数据完成事件；过滤必须同时满足同分支输入指纹和严格 JSON 输出合同，无法确认时继续发送（fail-open）。
- 配置文件每次执行都会重新读取，修改 webhook 后不需要重新编译，也不需要重启 Codex。
- 只处理 `type == "agent-turn-complete"`，其他事件直接忽略。
- 程序遇到配置缺失、JSON 错误、钉钉返回错误时都会返回退出码 `0`，避免阻断 Codex 主流程。
- 日志不会打印 webhook 地址，避免泄露 `access_token`。
- 无第三方 Go 依赖。

暂不支持Markdown 富文本、本地持久日志和重试队列。

另提供独立的 [GitLab 人员提交记录只读查询工具](docs/gitlab-readonly-query.md)，通过 REST API 与 Python 批量查询活动、提交和合并请求，用于工作记录核验。

## 构建

一键构建当前平台，产物默认输出到 `dist/`：

```bash
scripts/build.sh
```

按需构建指定平台，多个目标可一次传入：

```bash
scripts/build.sh darwin/arm64 linux/amd64
```

构建常用桌面/服务器目标：

```bash
scripts/build.sh all
```

脚本会使用 `CGO_ENABLED=0` 构建静态可执行程序。输出目录可通过 `DIST_DIR` 覆盖：

```bash
DIST_DIR=/tmp/codex-notify-dist scripts/build.sh linux/amd64
```

也可以直接使用 Go 构建：

```bash
go build ./cmd/webhook-ainotify
```

安装或更新到 Codex 常用本地 bin 目录时，使用目标同目录的唯一临时文件原子替换。执行以下命令即表示授权更新当前用户级通知程序：

```bash
target_dir="$HOME/.codex/bin"
mkdir -p "$target_dir" || exit 1
candidate=""
cleanup_candidate() {
  test -z "$candidate" || test ! -f "$candidate" || unlink -- "$candidate"
}
trap cleanup_candidate EXIT
candidate="$(mktemp "$target_dir/.webhook-ainotify.new.XXXXXX")" || exit 1
test -n "$candidate" && test -f "$candidate" || exit 1
go build -buildvcs=false -o "$candidate" ./cmd/webhook-ainotify || exit 1
chmod +x "$candidate" || exit 1
mv -- "$candidate" "$target_dir/webhook-ainotify" || exit 1
candidate=""
```

临时文件与目标文件必须位于同一目录、同一文件系统；最后一步 `mv` 才能以 rename 方式替换，避免通知恰好触发时读到写入一半的二进制。安装候选固定使用 `-buildvcs=false`，避免纯文档提交改变 Go 自动写入的 `vcs.revision`，导致相同源码在验证和安装阶段产生不同 SHA-256。不要直接以正在生效的目标路径或固定候选文件名作为 `go build -o` 输出。

## 配置钉钉 webhook

创建固定配置文件：

```bash
cat > ~/webhook-ainotify.env <<'EOF'
DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=<your-dingtalk-access-token>'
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

如果钉钉机器人启用了“加签”，在同一个文件中增加：

```bash
DING_SECTOKEN='<your-dingtalk-signing-secret>'
```

`DING_SECTOKEN` 同样支持环境变量，但配置文件优先。程序不会在 stderr 中打印 webhook 或 `DING_SECTOKEN`。

如果需要调整摘要最大字符数，在同一个文件中增加：

```bash
SUMMARY_MAX_CHARS=800
```

`SUMMARY_MAX_CHARS` 同样支持环境变量，但配置文件优先。未配置时默认 800；低于 200 时自动按 200 处理，高于 2048 时自动按 2048 处理。

内部标题元数据过滤默认开启，可在同一文件中配置：

```bash
FILTER_INTERNAL_TITLE_TURNS=true
```

配置文件中的值优先于同名环境变量；未配置时为 `true`。合法值遵循 Go `strconv.ParseBool`，支持 `1`、`t`、`T`、`true`、`TRUE`、`True`、`0`、`f`、`F`、`false`、`FALSE`、`False`。显式非法值会 fail-safe 关闭过滤，并且只输出固定告警，不打印原值。

过滤规则是高置信启发式，因为上游事件没有显式 `purpose` 字段：

- 标题生成：同一条输入同时包含 `provide a short title for a task`、`shown in the UI to represent the prompt`、`structured title field` 和 `structured description field`，且输出是只含非空字符串 `title`、`description` 的 JSON 对象；跳过原因是 `internal-title-generation`。
- 标题描述更新：同一条输入按 ASCII 大小写不敏感方式同时包含 `current title`、`do not respond` 和 `structured description field`，且输出是只含非空字符串 `description` 的 JSON 对象；跳过原因是 `internal-title-description-update`。只忽略这三个固定片段的大小写，不做模糊匹配；标题生成分支仍保持大小写敏感。
- 两类输入同时命中（无论同一条还是不同条 message）、输入片段跨 message、输入输出跨分支、JSON 多字段或格式异常时均继续发送。两类输出合同是 `DISTINCT`，分别使用严格 parser，不能互换。

过滤开关只使用专用单键命令切换；不要用会回显或整体覆盖凭据文件的临时 shell 管道。立即关闭过滤：

```bash
~/.codex/bin/webhook-ainotify --set-filter-enabled=false
```

修复验证通过后重新开启过滤：

```bash
~/.codex/bin/webhook-ainotify --set-filter-enabled=true
```

测试或维护其他文件时可显式指定：

```bash
webhook-ainotify --set-filter-enabled=true --env-file /Users/your-user/path/to/webhook-ainotify.env
```

两个命令都只收敛未注释的 `FILTER_INTERNAL_TITLE_TURNS` 赋值，其他字节保持原顺序；使用同目录唯一 `0600` 临时文件、`Sync` 和 `Rename`，原文件存在时保留唯一短期备份。替换前失败不改变原文件，替换后验证失败会从本轮备份原子恢复；成功只输出固定脱敏结果。备份应保留到回归完成后再由用户决定清理。配置每次调用都会重读，开启或关闭过滤都无需重启 Codex App。

如果钉钉机器人使用“关键词”，建议关键词配置为：

```text
Codex
```

程序发送的消息固定以 `Codex 任务完成` 开头。

## 配置 Codex

推荐使用程序自动配置 Codex：

```bash
~/.codex/bin/webhook-ainotify --config
```

自动配置会读写用户级配置文件：

```bash
~/.codex/config.toml
```

写入前会先备份已有配置文件，备份文件名带时间戳，例如：

```text
~/.codex/config.toml.20260604-101112.bak
```

自动配置会按当前配置状态处理：

- 没有 `config.toml`：创建文件并写入本程序的 `notify` 配置。
- 已有 `config.toml` 但没有 `notify`：追加本程序的 `notify` 配置，并备份原文件。
- 已经配置成本程序：不重复写入，也不生成备份。
- 已有 Codex 官方内置 `SkyComputerUseClient`：自动通过 `--previous-notify` 串联本程序，并备份原文件。
- 已有未知 `notify`：拒绝覆盖，提示手工处理，避免破坏现有通知链路。

如果需要指定 Codex 配置文件或通知程序路径，可使用：

```bash
~/.codex/bin/webhook-ainotify --config \
  --codex-config ~/.codex/config.toml \
  --notify-bin ~/.codex/bin/webhook-ainotify
```

替换 `notify` 指向的二进制后，下一次通知会启动新程序，无需重启 Codex App。修改 `~/webhook-ainotify.env` 后同样无需重启，因为程序每次执行都会重新读取配置文件。只有修改 `~/.codex/config.toml` 中的 `notify` 命令或参数时才建议重启 Codex App。

手工配置时，如果你没有其他 `notify` 程序，可以直接增加：

```toml
notify = ["/Users/your-user/.codex/bin/webhook-ainotify"]
```

如果本机已经有 Codex 官方内置的 `SkyComputerUseClient`，不要覆盖它，需要用 `--previous-notify` 串联本程序。例如：

```toml
notify = ["/Users/your-user/.codex/computer-use/Codex Computer Use.app/Contents/SharedSupport/SkyComputerUseClient.app/Contents/MacOS/SkyComputerUseClient", "turn-ended", "--previous-notify", "[\"/Users/your-user/.codex/bin/webhook-ainotify\"]"]
```

不要写成 `~/.codex/bin/webhook-ainotify`，因为 Codex 不一定像 shell 一样展开 `~`。`--previous-notify` 的值是一个 JSON 数组字符串，内部双引号需要按上例转义。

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

预期：钉钉群收到一条文本消息，格式如下：

```text
Codex 任务完成
项目：demo-project
摘要：这是一次手工测试通知。
目录：/tmp/demo-project
线程：test-thread
轮次：test-turn
```

摘要默认最多保留前 800 个 Unicode 字符，可通过 `SUMMARY_MAX_CHARS` 调整。

## 风险与排查

- 钉钉自定义机器人每分钟最多 20 条消息，超过后可能被限流。
- 加签机器人要求本机时间基本准确，钉钉要求 `timestamp` 与请求调用时间误差不能超过 1 小时。
- 如果 stderr 出现 `DingTalk errcode=310000`，通常是关键词不匹配、`timestamp` 无效、签名不匹配或 IP 白名单不匹配。
- `~/webhook-ainotify.env` 建议使用 `chmod 600`，避免 webhook token 或 `DING_SECTOKEN` 被其他本机用户读取。

二进制回滚也必须采用同目录唯一临时文件和 `mv`，不能用固定 `.rollback` 文件名，也不能覆盖写正在使用的文件。以下 `<retained-backup>` 必须替换为已核验的保留备份：

```bash
target_dir="$HOME/.codex/bin"
rollback_candidate=""
cleanup_rollback() {
  test -z "$rollback_candidate" || test ! -f "$rollback_candidate" || unlink -- "$rollback_candidate"
}
trap cleanup_rollback EXIT
test -f "$target_dir/<retained-backup>" || exit 1
rollback_candidate="$(mktemp "$target_dir/.webhook-ainotify.rollback.XXXXXX")" || exit 1
test -n "$rollback_candidate" && test -f "$rollback_candidate" || exit 1
cp -p "$target_dir/<retained-backup>" "$rollback_candidate" || exit 1
chmod +x "$rollback_candidate" || exit 1
mv -- "$rollback_candidate" "$target_dir/webhook-ainotify" || exit 1
rollback_candidate=""
```

## 验证

```bash
go test ./...
go build -o /tmp/webhook-ainotify ./cmd/webhook-ainotify
```
