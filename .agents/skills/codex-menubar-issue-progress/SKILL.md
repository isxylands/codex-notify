---
name: codex-menubar-issue-progress
description: "检查 Codex macOS menubar 可用性 Issue #41383 的处理进展；当用户说‘检查 Codex 的 menubar 可用性问题处理进展’、询问菜单栏线程列表恢复情况，或要求在问题仍开放时向 Tibo 跟进时使用。"
---

# 检查 Codex Menubar Issue 并跟进

## 固定目标

- GitHub Issue：`https://github.com/openai/codex/issues/41383`
- Tibo 的 X 账号：`@thsottiaux`
- 回复正文必须原样使用：

  ```text
  Thank you for considering this issue https://github.com/openai/codex/issues/41383 and for continuing to improve the Codex App.
  ```

用户触发本 Skill 即授权：读取 Issue 和公开帖子；仅当 Issue 仍为 Open 时，在筛选出的一个帖子下发送上述一条回复。该授权不包含删除旧回复、点赞、转发、关注或其他 X 写操作。

## 执行流程

### 1. 查询 Issue

使用本机 `gh` 获取实时状态和时间字段：

```bash
gh issue view 41383 --repo openai/codex \
  --json number,title,state,updatedAt,url,closedAt
```

- 如果状态不是 `OPEN`：报告当前状态、最后更新时间和关闭时间（如有），停止，不访问 X、不发送回复。
- 如果状态为 `OPEN`：报告状态和最后更新时间，然后继续。
- 查询失败时报告实际错误并停止，不根据旧结果发送回复。

### 2. 检查 X 登录门禁

必须依次执行 Chrome Bridge 与登录态门禁：

```bash
opencli doctor
opencli twitter whoami -f json
```

只有 Bridge 正常且 `logged_in=true` 时才能继续。不得自动登录、读取认证材料或绕过当前 Chrome 登录态。

### 3. 从最新 10 条帖子选择目标

读取 Tibo 本人最新 10 条帖子，不用关键词搜索替代完整样本：

```bash
opencli twitter tweets thsottiaux --limit 10 --page-delay 2 -f json
```

逐条核对作者、正文、时间、URL、`is_retweet` 和 `quoted_tweet`，只从这 10 条本人帖子中选择一个目标，按以下优先级取最新且语义最贴近者：

1. 明确征集 Codex/Codex App 功能、体验或改进反馈的帖子；
2. 讨论 Codex/Codex App 质量问题、修复、用户案例或社区反馈的帖子；
3. 其他 Codex/Codex App 相关动态。

必须排除：

- 征集“应删除、移除、不再需要哪些 Codex 功能”的帖子，例如包含 `feature we should remove`、`isn't useful anymore` 或同义表达；
- 转发或仅引用他人正文、且 Tibo 本人没有提供相关语境的帖子；Tibo 引用自己的 Codex 质量更新时，可结合被引正文判断整个帖子；
- 与 Codex/Codex App 无关的普通动态。

若最新 10 条中没有合适目标，报告“未找到适合承接该 Issue 的帖子”并停止；不要为完成发送而评论无关帖子。

### 4. 避免同帖重复并发送

发送前先只读检查目标讨论串，确认当前登录账号没有在该帖子下发布过包含 Issue URL 的相同回复。若已存在，报告已有回复 URL，不重复发送。

确认没有重复后，仅发送一次：

```bash
opencli twitter reply <目标帖子URL> \
  'Thank you for considering this issue https://github.com/openai/codex/issues/41383 and for continuing to improve the Codex App.' \
  -f json
```

核对返回的状态、正文和回复 URL。若写命令超时或结果不确定，不得直接重试；先用 `opencli twitter thread <目标帖子URL> -f json` 回查当前账号和 Issue URL：

- 已找到回复：视为成功，返回可点击的回复 URL；
- 未找到或读取失败：报告结果不确定并停止，避免重复发布。

## 输出

简洁报告：

- Issue 当前状态及最后更新时间；
- 选择的帖子 URL 与选择理由，或未发送原因；
- 实际回复 URL，或已存在的回复 URL；
- 任何未完成步骤及真实错误。
