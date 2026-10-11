#!/usr/bin/env python3
"""通过 GitLab REST API 查询人员活动和提交；仅使用 Python 标准库。"""

import argparse
from datetime import date, datetime, time, timedelta
import getpass
import json
import os
from pathlib import Path
import sys
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener
from zoneinfo import ZoneInfo


TIMEZONE = ZoneInfo("Asia/Shanghai")
REPO_ROOT = Path(__file__).resolve().parent.parent
DEFAULT_CONFIG = Path.home() / ".config" / "gitlab-readonly" / "config.json"


class QueryError(Exception):
    pass


class NoRedirect(HTTPRedirectHandler):
    # 认证头不能随重定向流向其他服务；要求配置最终 API 地址。
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def external_path(value):
    path = Path(value).expanduser().resolve()
    if path == REPO_ROOT or REPO_ROOT in path.parents:
        raise QueryError("凭据和真实查询结果必须放在本仓库之外。")
    return path


def validate_base_url(value):
    parts = urlsplit(value)
    if parts.scheme not in ("http", "https") or not parts.hostname:
        raise QueryError("base_url 必须是有效的 HTTP 或 HTTPS 地址。")
    if parts.username or parts.password or parts.query or parts.fragment:
        raise QueryError("base_url 不得包含凭据、查询参数或 fragment。")
    return value.rstrip("/")


class GitLab:
    def __init__(self, base_url, token):
        self.base_url = validate_base_url(base_url)
        if not isinstance(token, str) or not token.strip() or "\n" in token or "\r" in token:
            raise QueryError("Token 缺失或格式无效。")
        self.token = token.strip()
        # 私域请求显式直连，不继承环境代理；保留正常 HTTPS 证书校验。
        self.opener = build_opener(ProxyHandler({}), NoRedirect())

    def get(self, path, params=None):
        url = self.base_url + "/api/v4" + path
        if params:
            url += "?" + urlencode(params)
        request = Request(url, headers={"PRIVATE-TOKEN": self.token, "Accept": "application/json"})
        try:
            with self.opener.open(request, timeout=30) as response:
                return json.load(response), response.headers
        except HTTPError as error:
            # 不打印响应正文、请求头或完整异常，以免外部响应回显凭据。
            raise QueryError(f"GET {path}: HTTP {error.code}；请核对 Token、read_api 权限和项目可见范围。") from None
        except URLError:
            raise QueryError(f"GET {path}: 直连失败，请核对服务地址和网络。") from None
        except (json.JSONDecodeError, UnicodeDecodeError):
            raise QueryError(f"GET {path}: 响应不是有效 JSON。") from None

    def pages(self, path, params=None):
        page = 1
        records = []
        while True:
            data, headers = self.get(path, {**(params or {}), "per_page": 100, "page": page})
            if not isinstance(data, list):
                raise QueryError(f"GET {path}: 预期列表响应。")
            records.extend(data)
            next_page = headers.get("X-Next-Page")
            if next_page == "" or (next_page is None and len(data) < 100):
                return records
            if next_page is not None and next_page != str(page + 1):
                raise QueryError(f"GET {path}: 分页响应不连续。")
            page += 1

    def authenticate(self):
        user, _ = self.get("/user")
        if not isinstance(user, dict) or "id" not in user or "username" not in user:
            raise QueryError("认证响应缺少用户身份，不能继续统计。")
        return user


def configure(args):
    path = external_path(args.config)
    if path.exists():
        raise QueryError("配置已存在；请使用 --config 指定新文件，不自动覆盖凭据。")
    base_url = validate_base_url(args.base_url)
    token = getpass.getpass("GitLab read_api Token（输入不回显）: ")
    client = GitLab(base_url, token)
    user = client.authenticate()
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as output:
        json.dump({"base_url": base_url, "token": token.strip()}, output)
        output.write("\n")
    print(f"认证通过：{user['username']}；配置已保存（0600）：{path}")


def read_config(value):
    path = external_path(value)
    if path.stat().st_mode & 0o077:
        raise QueryError("配置文件权限过宽，请先 chmod 600 后再读取。")
    with path.open(encoding="utf-8") as source:
        config = json.load(source)
    if not isinstance(config, dict) or not isinstance(config.get("base_url"), str):
        raise QueryError("配置必须含 base_url 和 token。")
    return GitLab(config["base_url"], config.get("token"))


def in_period(value, start, end):
    timestamp = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if timestamp.tzinfo is None:
        raise QueryError("API 时间戳缺少时区。")
    return start <= timestamp < end


def collect(client, username, start, end, author_names=None, author_emails=None, projects=None):
    authenticated = client.authenticate()
    users = client.pages("/users", {"username": username})
    users = [user for user in users if user["username"].casefold() == username.casefold()]
    if len(users) != 1:
        raise QueryError("未找到唯一目标用户；请使用 GitLab username。")
    user = users[0]
    # Events 的筛选仅精确到日期，扩大一天后按带时区的 created_at 做半开区间过滤。
    events = client.pages(f"/users/{user['id']}/events", {
        "after": (start.date() - timedelta(days=1)).isoformat(),
        "before": (end.date() + timedelta(days=1)).isoformat(),
        "sort": "asc",
    })
    events = [event for event in events if in_period(event["created_at"], start, end)]
    project_ids = {str(event["project_id"]) for event in events if event.get("project_id") is not None}
    project_ids.update(projects or [])
    names = {name.casefold() for name in (author_names or [user["username"], user["name"]])}
    emails = {email.casefold() for email in (author_emails or [])}
    selected = []
    coverage = []
    seen_projects = set()
    for project_id in sorted(project_ids):
        encoded = quote(project_id, safe="")
        project, _ = client.get(f"/projects/{encoded}")
        if project["id"] in seen_projects:
            continue
        seen_projects.add(project["id"])
        commits = client.pages(f"/projects/{encoded}/repository/commits", {
            "all": "true", "since": start.isoformat(), "until": end.isoformat(),
        })
        # 同一提交可能被多个分支或项目标识命中；项目与 SHA 是统计身份。
        matched = [commit for commit in commits
                   if in_period(commit["committed_date"], start, end)
                   and (commit["author_email"].casefold() in emails if emails
                        else commit["author_name"].casefold() in names)]
        coverage.append({"id": project["id"], "path": project["path_with_namespace"],
                         "scanned_commits": len(commits), "matched_commits": len(matched)})
        for commit in matched:
            selected.append({"project_id": project["id"], "project": project["path_with_namespace"],
                             **{field: commit[field] for field in (
                                 "id", "title", "message", "author_name", "author_email",
                                 "authored_date", "committed_date", "web_url")}})
    selected = list({(commit["project_id"], commit["id"]): commit for commit in selected}.values())
    selected.sort(key=lambda commit: (datetime.fromisoformat(commit["committed_date"].replace("Z", "+00:00")),
                                      commit["project"], commit["id"]))
    merge_requests = client.pages("/merge_requests", {
        "scope": "all", "author_id": user["id"], "updated_after": start.isoformat(),
        "updated_before": end.isoformat(),
    })
    merge_requests = [{field: mr[field] for field in (
        "project_id", "iid", "title", "state", "updated_at", "merged_at", "web_url")}
        for mr in merge_requests if in_period(mr["updated_at"], start, end)]
    return {
        "period": {"start_inclusive": start.isoformat(), "end_exclusive": end.isoformat()},
        "authenticated_username": authenticated["username"],
        "user": {"id": user["id"], "username": user["username"], "name": user["name"]},
        "matching": {"author_names": sorted(names), "author_emails": sorted(emails)},
        "coverage": coverage,
        "counts": {"events": len(events), "push_events": sum(bool(e.get("push_data")) for e in events),
                   "projects": len({p["id"] for p in coverage}), "commits": len(selected),
                   "merge_requests": len(merge_requests)},
        "commits": selected, "merge_requests": merge_requests,
        "push_events": [{"project_id": e["project_id"], "created_at": e["created_at"],
                         "push_data": e["push_data"]} for e in events if e.get("push_data")],
        "limits": ["项目范围为该用户期间活动涉及的项目，加显式 --project 指定的项目。",
                   "提交按 committed_date 与作者元数据统计；push 时间、authored_date 单独保留。",
                   "若他人推送该用户代码，须用 --project 补充项目；同名作者可用 --author-email 精确筛选。",
                   "MR 为该作者期间最后更新的请求，不能代替完整协作记录或发布、业务验收。"],
    }


def query(args):
    start = datetime.combine(date.fromisoformat(args.start), time.min, TIMEZONE)
    end = datetime.combine(date.fromisoformat(args.end), time.min, TIMEZONE)
    if start >= end:
        raise QueryError("--end 必须晚于 --start，且为不包含的结束日期。")
    output = external_path(args.output) if args.output else None
    if output and output.exists():
        raise QueryError("输出文件已存在；请指定新文件，避免覆盖已有记录。")
    report = collect(read_config(args.config), args.username, start, end,
                     args.author_name, args.author_email, args.project)
    body = json.dumps(report, ensure_ascii=False, indent=2) + "\n"
    if output:
        fd = os.open(output, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as destination:
            destination.write(body)
        print(json.dumps({"counts": report["counts"], "output": str(output)}, ensure_ascii=False))
    else:
        print(body, end="")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    config = commands.add_parser("configure", help="交互式配置并验证只读 Token")
    config.add_argument("--config", default=str(DEFAULT_CONFIG))
    config.add_argument("--base-url", required=True)
    config.set_defaults(run=configure)
    query_parser = commands.add_parser("query", help="按上海时区查询日期区间，结束日期不包含")
    query_parser.add_argument("--config", default=str(DEFAULT_CONFIG))
    query_parser.add_argument("--username", required=True)
    today = datetime.now(TIMEZONE).date()
    query_parser.add_argument("--start", default=(today - timedelta(days=6)).isoformat())
    query_parser.add_argument("--end", default=(today + timedelta(days=1)).isoformat())
    query_parser.add_argument("--author-name", action="append")
    query_parser.add_argument("--author-email", action="append")
    query_parser.add_argument("--project", action="append")
    query_parser.add_argument("--output")
    query_parser.set_defaults(run=query)
    args = parser.parse_args()
    try:
        args.run(args)
    except (QueryError, OSError, ValueError) as error:
        # OSError 只报告类别，不打印可能包含服务响应或真实配置内容的异常文本。
        message = str(error) if isinstance(error, QueryError) else type(error).__name__
        print(f"错误：{message}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
