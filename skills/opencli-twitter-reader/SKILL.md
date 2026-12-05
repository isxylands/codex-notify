---
name: opencli-twitter-reader
description: 通过本机已安装的 OpenCLI 读取、搜索、查看或保存 X/Twitter 推文、讨论串、X Article、用户近期推文及指定推文媒体；执行前必须检查 OpenCLI browser bridge 和当前 Chrome 的 X 登录态，未登录时停止并请用户手动登录。Use when the user provides an x.com/twitter.com URL or asks to read, summarize, search, export, save, or download a tweet; do not use for posting, replying, liking, following, or other write actions.
---

# 用 OpenCLI 读取和保存 X/Twitter 推文

## 适用范围

使用本 skill 通过本机 `opencli twitter` 读取 X/Twitter 内容，或在用户明确要求时保存文本、Markdown、JSON 或推文媒体。只使用读取类命令；“保存”仅指写入用户指定的本地文件或目录，不代表对 X 执行写操作。

不要用本 skill 发帖、回复、引用、点赞、转发、关注、收藏、屏蔽、私信或主动调用 X 登录。对应命令在 `opencli twitter -h` 中标为 `[write]`；除非用户明确提出其他任务，否则一律不调用。

## 强制登录门禁

在任何目标推文读取、搜索、用户时间线或媒体下载之前，严格按以下顺序执行：

1. 运行 `opencli doctor`，确认 OpenCLI browser bridge 可用。2.0.3 默认返回 JSON：要求退出码为 0、顶层 `ok=true`，且 `data.daemonRunning=true`、`data.extensionConnected=true`、`data.connectivity.ok=true`。顶层 `ok=true` 仅表示诊断命令执行成功，不能代替连接检查。若连接失败，停止并说明实际诊断结果；不要继续试读目标 URL。
2. 仅把下面的命令作为登录态探针运行一次：

   ```bash
   opencli twitter whoami -f json
   ```

   仅当退出码为 0、顶层 `ok=true`，且 `data.logged_in=true`、`data.username` 可识别当前 X 用户时，才允许继续。
3. 如果探针返回 `AuthRequiredError`、`not logged in`、缺少 `ct0`、`logged_in=false` 或等价结果，立即停止并告诉用户：
   “当前 Chrome 未登录 X，请先在当前 Chrome 手动登录 X；完成后告诉我，我再继续。”
   不要调用目标读取命令，不要自动执行 `opencli twitter login`，不要反复重试。
4. 用户确认已登录后，重新执行 `opencli doctor` 和 `opencli twitter whoami -f json`，再次通过门禁后再读取。

`whoami` 是登录态检查，不是目标内容读取；除 `doctor` 和 `whoami` 外，未通过门禁不得调用任何 `twitter` 业务命令。不要读取、打印或猜测 Cookie、token、`ct0` 或其他认证材料。

## 输入校验

先解析用户意图，再校验输入；不要把未经校验的 URL 拼成 shell 命令。

- 指定推文接受数字 Tweet ID，或 HTTPS URL：
  - `https://x.com/<user>/status/<digits>`
  - `https://twitter.com/<user>/status/<digits>`
- X 长文接受：`https://x.com/i/article/<digits>`，也可传包含 Article 的 status URL。
- 拒绝非 HTTP(S) scheme、带 userinfo/凭据的 URL、主机名不是 `x.com` 或 `twitter.com` 的 URL，以及无法提取数字 ID 的路径。不要只按字符串前缀判断域名，避免接受相似域名。
- 保持用户给出的 URL 与 ID 的对应关系；读取后核对返回的 `id`、`url` 或 `source URL`，避免把搜索结果、引用推文或转发内容误当成目标推文。
- 多个 URL 先去重并保持原顺序；按单条串行处理，不并发，不自动无限重试。出现登录、限流或站点错误时停止并报告，不通过代理、换 UA 或轮换账号规避。

OpenCLI 2.0.3 的 JSON 结果使用顶层 `ok` 和 `data`；失败使用 `ok=false`、`error` 和非零退出码。先核对退出码与 `ok`，再解析 `data`：`whoami` 是对象，`thread`、`search`、`tweets` 通常是数组，`collection` 是含 `posts`、`receipt` 的对象。实际结果字段以运行时输出为准；不要把外层包装当成推文、评论或登录状态。

参数和命令行为以当前安装版本为准。开始前可运行：

```bash
opencli twitter -h
opencli twitter <command> -h
```

不要把旧文档中不存在的参数硬套到当前版本。默认保持 `--trace off`，不要使用 `-v/--verbose` 输出可能包含敏感请求信息的诊断日志。

## 命令选择

### 读取指定推文或讨论串

优先使用 `thread`，它接受 Tweet ID 或完整 status URL，返回原推文及回复：

```bash
opencli twitter thread "https://x.com/<user>/status/<tweet-id>" -f json
```

常用参数：

- `--limit N`：限制返回条数，默认 50。
- `--top-by-engagement N`：按加权互动量重排并返回前 N 条；只有用户明确要求“按热度/互动排序”时使用。默认保留讨论串结构顺序。
- `-f json`：供解析和事实字段核对；`-f md`：供人阅读或保存；也支持 `table`、`plain`、`yaml`、`csv`。

如果用户只要首条内容，可以尝试 `--limit 1`，但仍需核对返回的 ID/URL；不要把该参数描述成 X 官方“只返回原帖”的保证。

### 读取 X Article 或长文推文

使用 `article`，它会提取长文内容并输出 Markdown 结构：

```bash
opencli twitter article "https://x.com/<user>/status/<tweet-id>" -f md
opencli twitter article "https://x.com/i/article/<article-id>" -f md
```

如果结果标题为 `(Note Tweet)` 或只返回普通 Note Tweet 文本，应明确说明“未识别到独立 X Article，返回的是推文文本”，不要宣称已获取完整长文。

### 搜索推文

用户给出关键词、作者、标签或时间条件而没有指定 URL 时使用 `search`：

```bash
opencli twitter search "from:<user> lang:en" --product live --limit 15 -f json
```

可用参数包括：

- `--product top|live|photos|videos`：选择 Top、Latest、图片或视频结果；需要实时结果时使用 `live`。
- `--from <user>`：按作者过滤；也可直接在 query 中使用 `from:`。
- `--has media|images|videos|links|replies`：按内容类型过滤。
- `--exclude replies|retweets|media|links`：排除指定类型。
- `--limit N`：最大结果数，默认 15；`--top-by-engagement N` 只在用户明确要求互动排序时使用。

优先使用 `--product`，不要把兼容用的旧别名 `--filter` 当作首选。2.0.3 的搜索结果可能包含回复和转发；按用户要求核对作者与关系，必要时用 `--exclude` 排除。结果不保证提供 `is_retweet`，无法确认关系时标为未知。搜索结果不是指定推文的确定证明；需要精确读取时，拿到结果 URL 后再走 `thread` 或 `article`。

### 读取某用户近期推文

使用 `tweets`，不传用户名时读取当前登录用户：

```bash
opencli twitter tweets <username> --limit 20 --page-delay 2 -f json
```

`--limit` 可跨分页获取较多结果，`--page-delay` 用于分页间隔。默认使用合理的小批量；不要为了“查全”直接请求极大数量。若用户要求按互动量排序，再使用 `--top-by-engagement N`，否则保留时间顺序。

### 下载指定推文媒体

只有用户明确要求下载图片或视频时才调用 `download`；保存推文文本不等于下载媒体：

```bash
opencli twitter download \
  --tweet-url "https://x.com/<user>/status/<tweet-id>" \
  --output "$HOME/Documents/x-posts/media" \
  -f json
```

始终显式指定 `--output`，避免把媒体写入当前项目；不要用按用户名扫描全量媒体的形式替代用户给出的单条推文范围。下载结果仍需检查 `status`、文件数量和实际路径，失败时不要报告“已保存”。

## 查看流程

1. 识别用户要看的是单条推文、讨论串、X Article、搜索结果、用户时间线还是媒体。
2. 校验 URL/ID 和操作范围。
3. 执行“强制登录门禁”；未登录时停下等待用户，不自行试读。
4. 用 `-f json` 获取结构化结果；只有用户明确需要 Markdown 展示或保存时使用 `-f md`。
5. 检查退出状态、错误对象、返回条数、目标 ID/URL、作者、正文和媒体字段。HTTP/命令成功本身不等于正文可读；空结果、`Tweet not found`、过期 query ID、权限限制、限流或风控均要如实报告。
6. 输出时区分：目标推文正文、回复、引用推文、转发内容、卡片/外链和媒体 URL。不要把 `quoted_tweet`、`card` 或回复自动拼进原文。
7. 总结时使用“推文中称/推文内容显示”等表述。除非另行完成事实核验，不把作者观点、链接标题或互动数字写成已独立确认的事实。

## 保存流程

仅在用户明确说“保存”“导出”“下载到文件”等持久化意图时写本地文件。

1. 未指定目录时使用 `$HOME/Documents/x-posts`；不要默认写入仓库。未指定格式时使用 Markdown；用户指定 `JSON`、`TXT` 或 `Markdown` 时严格遵循。
2. 先通过登录门禁和一次成功读取确认内容，再用相同的只读命令输出目标格式。保存 Markdown 的典型形式是：

   ```bash
   opencli twitter thread "https://x.com/<user>/status/<tweet-id>" -f md
   ```

   将输出写入文件时，先写入临时文件，确认命令成功且文件非空，再移动到最终路径；不要把错误信息或半截结果当成正文保存。
3. 根据保存范围命名；评论按 X 的 replies 处理，排除原推文，序号从 1 开始且区间两端均包含。扩展名随格式替换为 `.md`、`.json` 或 `.txt`：
   - 原推文：`<tweet-id>.<ext>`；长文：`<tweet-id>-article.md`。
   - 全部评论：`<tweet-id>-replies.<ext>`。
   - 仅首条评论：`<tweet-id>-reply-01.<ext>`。
   - 第 N 到第 M 条评论：`<tweet-id>-reply-NN-MM.<ext>`，例如第 3 到第 7 条为 `<tweet-id>-reply-03-07.md`；序号至少使用两位，不足前补 `0`。
   - 区间默认保存为一个聚合文件；只有用户明确要求拆分时，才为每条评论分别使用单条格式命名。文件名只使用经校验的 ID、评论范围和固定后缀，不把作者提供的未清洗文本直接当路径。
4. 用户要求保存评论或评论区间时，不要直接把 `thread -f md` 的完整输出写入文件。先用 `thread -f json` 获取足够结果：第 M 条评论至少请求 `--limit M+1`（原推文占首个结构位置），首条评论至少请求 `--limit 2`；保持结构顺序，不使用会改变顺序的 `--top-by-engagement`。以目标 Tweet ID 识别并排除原推文，优先依据 `in_reply_to` 等结构字段筛选 replies，再按 1-based 顺序选取范围；不要把 `quoted_tweet`、`card`、转发或媒体项计为评论。若实际获取的评论少于用户要求的 M 条，先报告结果不完整，不得用较少结果冒充完整区间。
5. 目标文件已存在时：用户指定了精确路径则先询问是否覆盖；用户未指定精确路径则保留旧文件，追加上海时区的 `-yyMMdd-HHmm`，仍冲突时追加 `-2`、`-3`，不得静默覆盖。
6. 用户明确要求下载媒体时，单独调用 `download --tweet-url` 写入指定媒体目录；不要把媒体下载和 Markdown 保存混为一个“保存成功”结论。
7. 保存后回读文件，至少核对：文件存在且非空、格式正确、目标 Tweet ID/URL 可对应、正文或 Article/评论内容存在、选取范围与文件名一致、媒体文件状态与数量符合命令结果。任一项失败都要报告为未完成，并保留可定位的错误信息，不宣称保存成功。

## 失败处理与边界

- `doctor` 失败：报告 browser bridge/Chrome 连接问题，请用户先修复当前 Chrome 环境。
- `whoami` 未登录：只请用户在当前 Chrome 手动登录 X；不要自动调用 `login`、不要继续目标命令、不要循环尝试。
- `AuthRequiredError`、缺少 `ct0` 或登录态中途失效：停止本批任务，要求重新登录后再从登录门禁开始。
- `Tweet not found`、内容被删除、权限不可见或查询 ID 过期：区分“目标不可读”和“OpenCLI/站点适配器失败”，不要推断为目标不存在的唯一原因。
- 限流、网络、TLS、DNS 或 bridge 超时：停止自动重试，报告已完成和未完成的条目；不要用并发、代理、UA 轮换或新账号绕过限制。
- 结果为空但命令退出成功：判为“未获取到可验证内容”，回读原始结构化输出后再报告，不能写成“该推文没有内容”。
- 不读取或暴露 Cookie、token、请求头、完整 `--trace` 数据、临时认证文件或无关个人信息。

## 当前命令参考

`opencli twitter -h` 是命令总入口；参数可能随 OpenCLI 版本变化。需要更细参数时按需读取：

```bash
opencli twitter thread -h
opencli twitter article -h
opencli twitter search -h
opencli twitter tweets -h
opencli twitter download -h
```

如果帮助文本与本 skill 示例不一致，以当前命令帮助为准，并保留本 skill 的登录门禁、只读边界、串行执行、错误核验和保存后回读要求。
