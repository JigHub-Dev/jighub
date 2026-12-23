import io
import json
import sys
import unittest
import urllib.error
from email.message import Message
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from jighub import Client, JighubError, NotModifiedError, RequestOptions  # noqa: E402
from jighub.client import _KeepTokenAtHome  # noqa: E402


def headers(values):
    message = Message()
    for key, value in values.items():
        message[key] = value
    return message


class Reply(io.BytesIO):
    def __init__(self, status, body, extra):
        super().__init__(body)
        self.status = status
        self.headers = headers(extra)


class FakeOpener:
    def __init__(self, *replies):
        self.replies = list(replies)
        self.requests = []

    def open(self, request, timeout=None):
        self.requests.append(request)
        status, body, extra = self.replies.pop(0)
        if 200 <= status <= 299:
            return Reply(status, body, extra)
        raise urllib.error.HTTPError(request.full_url, status, "", headers(extra), io.BytesIO(body))


def reply(body=None, status=200, extra=None):
    return status, b"" if body is None else json.dumps(body).encode(), extra or {}


def empty_page():
    return reply({"data": [], "next_cursor": None})


class ClientTest(unittest.TestCase):
    def client(self, *replies, **kwargs):
        opener = FakeOpener(*replies)
        return Client("https://hub.example.com/", opener=opener, **kwargs), opener

    def test_token_path_and_only_the_given_parameters(self):
        client, opener = self.client(empty_page(), token="jh_pat_prueba")
        client.issues.list("acme", "a/b", limit=5)
        sent = opener.requests[0]
        self.assertEqual(sent.full_url, "https://hub.example.com/api/v1/projects/acme/a%2Fb/issues?limit=5")
        self.assertEqual(sent.unredirected_hdrs["Authorization"], "Bearer jh_pat_prueba")

    def test_list_all_follows_the_cursor(self):
        client, opener = self.client(
            reply({"data": [{"number": 1}], "next_cursor": "c2"}), reply({"data": [{"number": 2}], "next_cursor": None})
        )
        self.assertEqual([i["number"] for i in client.issues.list_all("acme", "web")], [1, 2])
        self.assertIn("cursor=c2", opener.requests[1].full_url)

    def test_retries_429_after_retry_after(self):
        waits = []
        client, _ = self.client(reply({}, 429, {"Retry-After": "7"}), empty_page(), sleep=waits.append)
        client.issues.list("acme", "web")
        self.assertEqual(waits, [7.0])

    def test_does_not_wait_longer_than_allowed(self):
        limited = {"error": {"code": "rate_limited", "message": "espera"}}
        client, _ = self.client(reply(limited, 429, {"Retry-After": "600"}))
        with self.assertRaises(JighubError) as caught:
            client.issues.list("acme", "web")
        self.assertEqual((caught.exception.code, caught.exception.retry_after), ("rate_limited", 600.0))

    def test_api_error_has_code_message_and_request_id(self):
        missing = {"error": {"code": "not_found", "message": "No existe.", "request_id": "r1"}}
        client, _ = self.client(reply(missing, 404))
        with self.assertRaises(JighubError) as caught:
            client.issues.list("acme", "web")
        error = caught.exception
        self.assertEqual((error.status, error.code, error.message, error.request_id), (404, "not_found", "No existe.", "r1"))

    def test_304_raises_or_answers_from_the_cache(self):
        client, opener = self.client(
            reply(status=304),
            reply({"data": [{"number": 1}], "next_cursor": None}, extra={"ETag": '"a"'}),
            reply(status=304),
            etag_cache=True,
        )
        with self.assertRaises(NotModifiedError):
            client.issues.list("acme", "web", options=RequestOptions(if_none_match='"x"'))
        client.issues.list("acme", "web")
        self.assertEqual(len(client.issues.list("acme", "web").data), 1)
        self.assertEqual(opener.requests[2].get_header("If-none-match"), '"a"')

    def test_empty_or_dot_path_parameter_is_not_sent(self):
        client, opener = self.client()
        for org, project in (("acme", ".."), ("", "web")):
            with self.assertRaises(ValueError):
                client.issues.list(org, project)
        self.assertEqual(opener.requests, [])

    def test_file_raw_returns_the_bytes(self):
        client, opener = self.client((200, b"hola", {}))
        self.assertEqual(client.code.file_raw("acme", "web", "a.txt"), b"hola")
        self.assertTrue(opener.requests[0].full_url.endswith("format=raw&path=a.txt"))

    def test_the_token_does_not_follow_a_redirect_to_another_origin(self):
        client, opener = self.client(empty_page(), token="jh_pat_prueba")
        client.issues.list("acme", "web")
        sent = opener.requests[0]
        handler = _KeepTokenAtHome()
        away = handler.redirect_request(sent, None, 302, "", {}, "https://otro.example.com/x")
        home = handler.redirect_request(sent, None, 302, "", {}, "https://hub.example.com/x")
        self.assertNotIn("Authorization", {**away.headers, **away.unredirected_hdrs})
        self.assertEqual(home.unredirected_hdrs["Authorization"], "Bearer jh_pat_prueba")

    def test_base_url_must_be_http(self):
        with self.assertRaises(ValueError):
            Client("file:///tmp")


if __name__ == "__main__":
    unittest.main()
