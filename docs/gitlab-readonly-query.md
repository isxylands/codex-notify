# GitLab 人员提交记录只读查询

使用 `scripts/gitlab_activity.py` 查询指定人员在一个日期区间内的活动、提交和合并请求。只使用 Python 3.9+ 标准库与 REST API v4，适用于 GitLab CE 13.12；不需要浏览器登录态、`glab` 或 MCP 服务。

脚本仅发送 GET 请求，显式绕过环境代理直连服务。`http://` 与 `https://` 都可配置，HTTP 服务不需要 HTTPS 证书配置。

## 配置只读 Token

在 GitLab 右上角头像 → **Edit profile → Access Tokens** 创建 Personal Access Token：

- Name：例如 `weekly-readonly`。
- Expires at：设置所需有效期。
- Scopes：只勾选 `read_api`，不勾选 `api`、`sudo` 或写权限。

GitLab 13.12 支持 `read_api`，此权限可读取当前账号有权访问的 API 数据。脚本仍受账号的项目可见范围限制；不要把没有权限、401 或 404 当成没有提交。建议使用权限范围合适的账号。

在本机终端运行（下列地址为不可用的占位符，请替换为自己的 GitLab HTTP 地址）：

```bash
python3 scripts/gitlab_activity.py configure --base-url http://gitlab.example.invalid
```

按照提示粘贴 Token，输入不会回显。命令先通过 `/user` 验证认证，再将地址和 Token 保存到仓库外的 `~/.config/gitlab-readonly/config.json`，权限为 `0600`。不要把 Token 放进命令参数、聊天、仓库或查询结果。文件已存在时命令拒绝覆盖；如需重新配置，可用 `--config` 指定新的仓库外文件。

## 查询与统计口径

默认查询上海时区最近七个自然日，含今天。截至查询时的今天可能不完整。以下 username、项目与文件名均为占位示例：

```bash
python3 scripts/gitlab_activity.py query \
  --username example-user \
  --output /tmp/gitlab-example-week.json
```

固定区间时，`--start` 包含、`--end` 不包含。例如查询 10 月 5 至 11 日：

```bash
python3 scripts/gitlab_activity.py query \
  --username example-user \
  --start 2026-10-05 --end 2026-10-12 \
  --output /tmp/gitlab-example-period.json
```

结果为 JSON，包括项目覆盖范围、统计数、完整提交消息、作者、时间、证据链接、push 元数据与合并请求状态。结果可能含内部信息和作者邮箱，文件使用 `0600` 权限，且必须保存到仓库外；已存在的结果不自动覆盖。

脚本先按 username 解析用户，完整分页读取该用户的活动，发现涉及的项目，再查询各项目所有分支可达的提交。提交按 **committed_date** 过滤，并按项目 ID 与 SHA 去重；`authored_date` 与 push 时间分别保留，不将一次 push 算成一次 commit，也不将推送人的身份直接当成提交作者。

默认将 GitLab username、显示姓名与提交的 `author_name` 做完整匹配。GitLab 13.12 的提交列表接口没有文档化的 `author` 参数，脚本在本地筛选作者。如果提交用了其他名字，添加可重复的 `--author-name`；需要区分同名作者时添加可重复的 `--author-email`，此时只按邮箱匹配：

```bash
python3 scripts/gitlab_activity.py query \
  --username example-user \
  --author-email author@example.invalid \
  --project example/demo \
  --output /tmp/gitlab-example-author.json
```

项目范围默认由该用户期间活动发现。若他人推送了该用户编写的代码，或已知其他需检查的仓库，用可重复的 `--project` 补充项目 ID 或完整命名空间路径。结果会明确记录实际扫描范围，不能声称覆盖整个实例的全部作者提交。读取任一项目失败时本次查询失败，不静默漏项。

合并请求取该作者在期间内最后更新的请求，使用 `scope=all` 避免落入“当前认证账号创建的请求”默认范围。没有合并请求不等于没有代码；合并状态也不能证明部署成功或业务验收通过。需要编写工作总结时，进一步查阅关键提交、实施记录与实际验证证据。

## 定向验证

```bash
python3 -m unittest discover -s tests -p 'test_gitlab_activity.py' -v
```

单元测试覆盖分页、日期边界、人员筛选、项目标识去重，以及凭据错误脱敏。这些是本地验证；真实环境验证还必须使用实际 Token 查询，并与已知提交链接及项目列表核对。真实配置和查询数据不提交到 Git。
