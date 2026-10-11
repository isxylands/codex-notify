import importlib.util
import io
from pathlib import Path
import tempfile
import unittest
from urllib.error import HTTPError
from unittest.mock import Mock


SPEC = importlib.util.spec_from_file_location(
    "gitlab_activity", Path(__file__).resolve().parents[1] / "scripts" / "gitlab_activity.py")
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class PaginationTests(unittest.TestCase):
    def test_missing_pagination_headers_still_reads_full_pages(self):
        client = MODULE.GitLab("http://example.invalid", "dummy-access-token-for-test")
        client.get = Mock(side_effect=[([{}] * 100, {}), ([{"id": 101}], {})])
        self.assertEqual(len(client.pages("/events")), 101)
        self.assertEqual(client.get.call_args_list[-1].args[1]["page"], 2)

    def test_explicit_final_page_stops_at_exact_page_size(self):
        client = MODULE.GitLab("http://example.invalid", "dummy-access-token-for-test")
        client.get = Mock(return_value=([{}] * 100, {"X-Next-Page": ""}))
        self.assertEqual(len(client.pages("/events")), 100)
        self.assertEqual(client.get.call_count, 1)


class CollectionTests(unittest.TestCase):
    def test_author_filter_period_boundaries_and_project_alias_deduplication(self):
        start = MODULE.datetime.fromisoformat("2026-10-05T00:00:00+08:00")
        end = MODULE.datetime.fromisoformat("2026-10-12T00:00:00+08:00")
        project = {"id": 10, "path_with_namespace": "example/demo"}
        user = {"id": 7, "username": "example-user", "name": "Example User"}
        event = {"project_id": 10, "created_at": "2026-10-06T08:00:00+08:00",
                 "push_data": {"commit_count": 3}}

        def commit(identifier, author, timestamp):
            return {"id": identifier, "title": identifier, "message": identifier,
                    "author_name": author, "author_email": "author@example.invalid",
                    "authored_date": timestamp, "committed_date": timestamp,
                    "web_url": "http://example.invalid/example/demo/-/commit/" + identifier}

        commits = [commit("included", "example-user", start.isoformat()),
                   commit("other-author", "someone-else", start.isoformat()),
                   commit("excluded-end", "example-user", end.isoformat())]
        client = Mock()
        client.authenticate.return_value = {"username": "reader"}
        client.get.return_value = (project, {})

        def pages(path, params):
            if path == "/users":
                return [user]
            if path == "/users/7/events":
                return [event, {**event, "created_at": end.isoformat()}]
            if path.endswith("/repository/commits"):
                self.assertEqual(params["all"], "true")
                return commits
            if path == "/merge_requests":
                self.assertEqual(params["scope"], "all")
                return []
            self.fail(path)

        client.pages.side_effect = pages
        report = MODULE.collect(client, "example-user", start, end, projects=["example/demo"])
        self.assertEqual(report["counts"], {"events": 1, "push_events": 1, "projects": 1,
                                           "commits": 1, "merge_requests": 0})
        self.assertEqual([entry["id"] for entry in report["commits"]], ["included"])
        self.assertEqual(len(report["coverage"]), 1)
        self.assertEqual(sum(call.args[0].endswith("/repository/commits")
                             for call in client.pages.call_args_list), 1)
        email_report = MODULE.collect(client, "example-user", start, end,
                                      author_emails=["AUTHOR@EXAMPLE.INVALID"])
        self.assertEqual(email_report["counts"]["commits"], 2)


class CredentialTests(unittest.TestCase):
    def test_failure_does_not_echo_token_or_response(self):
        token = "dummy-access-token-for-test"
        client = MODULE.GitLab("http://example.invalid", token)
        client.opener.open = Mock(side_effect=HTTPError(
            "http://example.invalid/api/v4/user", 401, token, {}, io.BytesIO(token.encode())))
        with self.assertRaises(MODULE.QueryError) as caught:
            client.authenticate()
        self.assertIn("HTTP 401", str(caught.exception))
        self.assertNotIn(token, str(caught.exception))

    def test_repo_output_and_world_readable_config_are_rejected(self):
        with self.assertRaises(MODULE.QueryError):
            MODULE.external_path(MODULE.REPO_ROOT / "config.json")
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / "config.json"
            config.write_text("{}")
            config.chmod(0o644)
            with self.assertRaises(MODULE.QueryError):
                MODULE.read_config(config)

    def test_redirect_never_forwards_private_token(self):
        redirect = MODULE.NoRedirect()
        self.assertIsNone(redirect.redirect_request(None, None, 302, "Found", {},
                                                     "http://other.example.invalid"))


if __name__ == "__main__":
    unittest.main()
