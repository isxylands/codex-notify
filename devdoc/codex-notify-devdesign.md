## 一、项目目标

开发一个 Go 编写的 Codex `notify` 外部通知程序。当 Codex 一轮回答完成并触发 `agent-turn-complete` 事件时，程序读取 Codex 传入的 JSON 参数，然后向钉钉自定义机器人 webhook 发送一条文本通知。

Codex 官方 `notify` 会把一个 JSON 通知对象作为单个命令行参数传给外部程序，字段通常包括 `type`、`thread-id`、`turn-id`、`cwd`、`input-messages`、`last-assistant-message`。([OpenAI 开发者][2])

本项目已经进入本机实际使用阶段，后续修改必须优先保证：

1. 不影响 Codex 主流程，所有异常均返回退出码 `0`。
2. 不泄露 webhook、`access_token`、`DING_SECTOKEN`。
3. 不覆盖已有 Codex `notify` 配置，尤其是官方内置 `SkyComputerUseClient`。

---

## 二、功能范围

### 必须实现

1. 使用 Go 实现，编译成单个二进制文件。
2. 只支持钉钉 webhook，不支持飞书。
3. 支持两种配置来源：

   * 环境变量。
   * 本机配置文件：`~/webhook-ainotify.env`。

4. 如果环境变量和配置文件都存在，**配置文件优先**。
5. 配置文件每次执行时重新读取。
6. 只处理 `type == "agent-turn-complete"` 的事件。
7. 钉钉消息使用 `text` 类型。
8. 消息内容以 `Codex 任务完成` 开头。
9. 通知格式优先展示手机侧最有价值的信息：项目、摘要、目录、线程、轮次。
10. 支持钉钉加签机器人，密钥配置项统一为 `DING_SECTOKEN`。
11. 摘要最大字符数支持通过 `SUMMARY_MAX_CHARS` 配置，默认 800，取值范围 200 到 2048，越界自动校准。
12. 支持 `--config` 自动配置 Codex `~/.codex/config.toml`，写入前备份原文件。
13. 提供 `scripts/build.sh` 一键构建脚本，支持按需构建一个或多个平台的静态可执行程序，默认输出到 `dist/`。
14. 不打印 webhook 地址或加签密钥，避免泄露 token。
15. 无第三方 Go 依赖。
16. 默认过滤已确认的内部标题生成与标题描述更新事件；只有同分支输入指纹和严格 JSON 输出合同同时命中才跳过，其他情况 fail-open。
17. 提供只关闭 `FILTER_INTERNAL_TITLE_TURNS` 的原子单键命令，不实现通用凭据编辑器。

### 暂不实现

1. 不实现飞书。
2. 不实现 Markdown 富文本。
3. 不实现本地持久日志文件。
4. 不实现重试队列。

钉钉文本消息格式使用 `msgtype: "text"` 和 `text.content`。钉钉自定义机器人有限流，每个机器人每分钟最多 20 条。启用加签安全设置时，需要拼接 `timestamp` 和 `sign`。([钉钉 API][3])

---

## 三、配置约定

### 1. webhook 配置

优先识别：

```bash
DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=<your-dingtalk-access-token>'
```

兼容识别：

```bash
DINGTALK_WEBHOOK_URL='https://oapi.dingtalk.com/robot/send?access_token=<your-dingtalk-access-token>'
WEBHOOK_URL='https://oapi.dingtalk.com/robot/send?access_token=<your-dingtalk-access-token>'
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

### 2. 加签密钥配置

如果钉钉自定义机器人开启“加签”，配置：

```bash
DING_SECTOKEN='<your-dingtalk-signing-secret>'
```

优先级：

```text
~/webhook-ainotify.env 中的 DING_SECTOKEN
> 环境变量 DING_SECTOKEN
```

加签计算规则：

1. 当前时间戳使用毫秒。
2. 签名字符串为 `timestamp + "\n" + DING_SECTOKEN`。
3. 使用 HMAC-SHA256，key 为 `DING_SECTOKEN`。
4. 对摘要结果做 Base64。
5. 通过 URL query 拼接 `timestamp` 和 `sign`。

实现必须使用结构化 URL 解析和 query 写入，不能用简单字符串拼接，否则容易破坏已有 `access_token` 或重复 query。

### 3. 摘要长度配置

如果需要调整摘要最大字符数，配置：

```bash
SUMMARY_MAX_CHARS=800
```

优先级：

```text
~/webhook-ainotify.env 中的 SUMMARY_MAX_CHARS
> 环境变量 SUMMARY_MAX_CHARS
```

规则：

1. 未配置时使用默认值 800。
2. 配置值低于 200 时，自动按 200 处理。
3. 配置值高于 2048 时，自动按 2048 处理。

### 4. 内部标题元数据过滤

配置项：

```bash
FILTER_INTERNAL_TITLE_TURNS=true
```

优先级为配置文件高于同名环境变量；未配置时默认 `true`。值使用 `strconv.ParseBool` 解析。显式非法值返回 `enabled=false, invalid=true`，运行时关闭过滤并只输出 `ainotify: invalid FILTER_INTERNAL_TITLE_TURNS; filtering disabled`，不得记录原值。

判定合同：

1. 分支 A 要求同一条输入包含 `provide a short title for a task`、`shown in the UI to represent the prompt`、`structured title field`、`structured description field`，输出必须是只含非空字符串 `title`、`description` 的 JSON 对象；reason code 为 `internal-title-generation`。
2. 分支 B 将同一条输入归一化为小写后匹配 `current title`、`do not respond`、`structured description field`，输出必须是只含非空字符串 `description` 的 JSON 对象；reason code 为 `internal-title-description-update`。归一化只用于三个固定 ASCII 片段的大小写兼容，不放宽空格、标点、缺词、翻译或近义表达；分支 A 仍大小写敏感。
3. 两分支输出关系为 `DISTINCT`，各自使用独立严格 parser。跨分支输入输出组合不跳过。
4. A/B 输入同时命中、片段跨 message、JSON 外文本、额外字段、空值、类型错误或解析失败均 fail-open。
5. 上游没有显式 `purpose` 字段，因此这是高置信启发式；上游漂移时优先关闭过滤并重新取证，不能扩大为模糊匹配。

专用切换命令：

```bash
webhook-ainotify --set-filter-enabled=false --env-file /Users/your-user/path/to/webhook-ainotify.env
webhook-ainotify --set-filter-enabled=true --env-file /Users/your-user/path/to/webhook-ainotify.env
```

它们只修改目标键：重复的未注释赋值收敛为唯一 `FILTER_INTERNAL_TITLE_TURNS=true` 或 `false`，其他字节保持原顺序。源文件存在时先建立同目录、exclusive-create、`0600` 的唯一备份；新内容写入同目录唯一临时文件并完成 `Sync`、关闭后，才以 `Rename` 替换。替换前失败保持原文件，替换后验证失败从本轮备份经另一唯一临时文件原子恢复。成功输出固定脱敏文本，备份保留到回归完成后由用户决定清理。两种切换每次调用都会重读配置，无需重启 Codex App。

### 5. 本机配置文件

路径固定为：

```bash
~/webhook-ainotify.env
```

示例内容：

```bash
DINGTALK_WEBHOOK='https://oapi.dingtalk.com/robot/send?access_token=<your-dingtalk-access-token>'
DING_SECTOKEN='<your-dingtalk-signing-secret>'
SUMMARY_MAX_CHARS=800
FILTER_INTERNAL_TITLE_TURNS=true
```

建议权限：

```bash
chmod 600 ~/webhook-ainotify.env
```

---

## 四、通知内容格式

目标格式：

```text
Codex 任务完成
项目：demo-project
摘要：【摘要前 N 字】
目录：/tmp/demo-project
线程：example-thread-id
轮次：example-turn-id
```

字段规则：

1. `项目` 从 `cwd` 的最后一级目录提取。
2. `摘要` 使用 `last-assistant-message` 去首尾空白后前 N 个 Unicode 字符，N 由 `SUMMARY_MAX_CHARS` 决定，默认 800。
3. `last-assistant-message` 为空时，摘要使用 `Codex 已完成本轮任务。`。
4. `cwd`、`thread-id`、`turn-id` 为空时显示 `-`。

这样手机弹窗优先展示项目和摘要，完整目录与 ID 留作追踪。

---

## 五、目标目录结构

```text
codex-dingtalk-notify/
├── go.mod
├── README.md
├── scripts/
│   └── build.sh
├── devdoc/
│   └── codex-notify-devdesign.md
└── cmd/
    └── webhook-ainotify/
        ├── main.go
        └── main_test.go
```

---

## 六、构建与安装

一键构建当前平台：

```bash
scripts/build.sh
```

构建多个指定平台：

```bash
scripts/build.sh darwin/arm64 linux/amd64
```

构建常用平台集合：

```bash
scripts/build.sh all
```

构建脚本要求：

1. 默认输出到 `dist/`。
2. `dist/` 必须加入 `.gitignore`。
3. 使用 `CGO_ENABLED=0` 构建静态可执行程序。
4. 支持 `DIST_DIR` 环境变量覆盖输出目录。

安装或更新到本机 Codex bin 时，禁止直接覆盖写生效文件；明确获得安装授权后，使用目标同目录唯一候选和 `mv`：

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

候选与目标必须处于同一目录/文件系统，最后的 `mv` 才能以 rename 方式原子替换，避免并发通知读取半写入二进制。跨 T4/T5/T8 比较 SHA-256 的候选统一使用 `-buildvcs=false`；否则 Go 默认写入当前 `vcs.revision`，纯文档提交也会让相同 Go 源码得到不同二进制。该参数不代替源码 Gate：构建前仍须确认工作区干净、Go 构建输入相对 T4 source commit 无漂移且工具链一致。二进制回滚遵守同一约束：从已核验备份复制到同目录唯一临时文件，校验并设置可执行权限后再 `mv`；禁止固定 `.rollback` 名称，只清理本轮可证明所有权的临时文件。

---

## 七、配置 Codex App

推荐使用程序自动配置：

```bash
~/.codex/bin/webhook-ainotify --config
```

默认读写用户级配置：

```bash
~/.codex/config.toml
```

自动配置规则：

1. 没有 `config.toml`：创建文件并写入 `notify = ["/path/to/webhook-ainotify"]`。
2. 已有 `config.toml` 但没有 `notify`：追加本程序的 `notify` 配置。
3. 已经配置成本程序：保持不变，不生成备份。
4. 已有 Codex 官方内置 `SkyComputerUseClient`：自动追加 `--previous-notify`，其值为本程序 notify 数组的 JSON 字符串。
5. 已有未知 `notify`：拒绝覆盖，提示手工处理，避免破坏现有通知链路。

写入前必须把原配置备份为：

```text
~/.codex/config.toml.YYYYMMDD-HHMMSS.bak
```

`--config` 支持测试和特殊路径参数：

```bash
webhook-ainotify --config \
  --codex-config ~/.codex/config.toml \
  --notify-bin ~/.codex/bin/webhook-ainotify
```

手工配置参考如下。

如果没有其他 `notify` 程序：

```toml
notify = ["/Users/your-user/.codex/bin/webhook-ainotify"]
```

如果本机已经有 Codex 官方内置 `SkyComputerUseClient`：

```toml
notify = ["/Users/your-user/.codex/computer-use/Codex Computer Use.app/Contents/SharedSupport/SkyComputerUseClient.app/Contents/MacOS/SkyComputerUseClient", "turn-ended", "--previous-notify", "[\"/Users/your-user/.codex/bin/webhook-ainotify\"]"]
```

注意：

1. 不要写成 `~/.codex/bin/webhook-ainotify`，因为 `~` 不一定会被 Codex 当成 shell 一样展开。
2. `--previous-notify` 的值是一个 JSON 数组字符串，内部双引号必须转义。
3. 只有修改 `~/.codex/config.toml` 中的 `notify` 命令或参数后，才建议重启 Codex App。
4. 替换 `notify` 已指向的二进制后，下一次事件会启动新程序，无需重启 Codex App。
5. 修改 `~/webhook-ainotify.env`（包括关闭过滤）后无需重启 Codex App，程序每次执行都会重新读取。

---

## 八、手工测试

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

---

## 九、验收标准

1. `go test -count=1 ./...` 成功。
2. `go build -o /tmp/webhook-ainotify ./cmd/webhook-ainotify` 成功。
3. `scripts/build.sh current` 成功，并在 `dist/` 生成当前平台二进制。
4. 未配置 webhook 时，程序不崩溃，不打印 token，退出码为 0。
5. 配置 `~/webhook-ainotify.env` 时，可以发送通知。
6. 环境变量和配置文件都存在时，使用配置文件中的 webhook。
7. 配置 `DING_SECTOKEN` 时，webhook 请求 URL 自动追加新的 `timestamp` 和 `sign`。
8. 配置 `SUMMARY_MAX_CHARS` 时，摘要按配置值截断；未配置默认 800；低于 200 或高于 2048 时自动校准到边界值。
9. 默认开启过滤时，A/B 同分支联合命中不发送 HTTP；关闭、非法、双分支或跨分支组合继续发送。
10. 专用关闭命令只改变目标键，最终 mode 为 `0600`，写入、rename 或替换后验证失败均不破坏原配置。
11. `--config` 对无 notify、直接 notify、SkyComputerUseClient、未知 notify 场景均有测试覆盖。
12. 非 `agent-turn-complete` 事件不发送通知。
13. 钉钉返回非 0 `errcode` 时，程序向 stderr 输出错误，但不影响 Codex 主流程。
14. 修改 `~/webhook-ainotify.env` 或替换既有通知二进制后无需重启 Codex App。
15. 修改 `~/.codex/config.toml` 的 `notify` 命令或参数后，重启 Codex App 再验证。

---

## 十、风险与防护

1. **配置覆盖风险**：已有 `SkyComputerUseClient` 时必须使用 `--previous-notify`，不能直接覆盖为单独的 `webhook-ainotify`。
2. **自动配置风险**：`--config` 写入前必须备份；未知 notify 必须拒绝覆盖，避免破坏其他通知程序。
3. **密钥泄露风险**：stderr 只允许输出配置来源键名和错误原因，不能输出 webhook URL、`access_token` 或 `DING_SECTOKEN`。
4. **加签失败风险**：本机时间不准会导致 `timestamp` 无效；钉钉要求时间误差不能超过 1 小时。
5. **限流风险**：钉钉自定义机器人每分钟最多 20 条消息，超过后可能被限流 10 分钟。
6. **兼容性风险**：程序不依赖第三方 Go 包，减少构建和分发风险。
7. **启发式漂移风险**：输入指纹或输出合同不匹配时必须 fail-open；发现漏过滤后可用专用命令即时关闭，再按新样本复审。
8. **原子替换风险**：构建、安装和回滚候选不得使用正在生效的目标或固定临时名；候选与目标必须同目录，只清理本轮所有的唯一临时文件。

[1]: https://developers.openai.com/codex/app/settings "Settings – Codex app | OpenAI Developers"
[2]: https://developers.openai.com/codex/config-advanced "Advanced Configuration – Codex | OpenAI Developers"
[3]: https://dingtalk.apifox.cn/api-140275634 "自定义机器人发送群消息 - 钉钉 API"
