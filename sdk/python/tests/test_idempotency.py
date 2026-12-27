import sys
import unittest
import urllib.error
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from jighub import Client, RequestOptions  # noqa: E402
from jighub.idempotency import is_creation  # noqa: E402
from test_client import FakeOpener, reply  # noqa: E402

ISSUES = "/api/v1/projects/acme/api/issues"


class CutOpener(FakeOpener):
    """Como FakeOpener; una excepción en la cola es un corte de red."""

    def open(self, request, timeout=None):
        if isinstance(self.replies[0], Exception):
            self.requests.append(request)
            raise self.replies.pop(0)
        return super().open(request, timeout)


class IdempotencyTest(unittest.TestCase):
    def client(self, *replies):
        opener, waits = CutOpener(*replies), []
        return Client("https://hub.example.com", opener=opener, sleep=waits.append), opener, waits

    def keys(self, opener):
        # urllib guarda los nombres con solo la primera letra en mayúscula
        return [request.get_header("Idempotency-key") for request in opener.requests]

    def test_same_key_on_every_retry_and_another_on_the_next_call(self):
        client, opener, waits = self.client(
            urllib.error.URLError("corte"),
            reply({"error": {"code": "request_in_progress"}}, 409, {"Retry-After": "5"}),
            reply({}, 429, {"Retry-After": "1"}),
            reply({"number": 1}, 201),
            reply({"number": 2}, 201),
        )
        self.assertEqual(client.request("POST", ISSUES, body={}), {"number": 1})
        client.request("POST", ISSUES, body={})
        keys = self.keys(opener)
        self.assertRegex(keys[0], "^[0-9a-f]{32}$")
        self.assertEqual(keys[1:4], keys[:1] * 3)
        self.assertNotEqual(keys[4], keys[0])
        self.assertEqual(waits, [1.0, 5.0, 1.0])

    def test_the_callers_key_wins(self):
        client, opener, _ = self.client(reply({}, 201))
        client.request("POST", ISSUES, body={}, options=RequestOptions(headers={"idempotency-key": "mia"}))
        self.assertEqual(self.keys(opener), ["mia"])

    def test_other_posts_are_not_keyed_nor_repeated(self):
        client, opener, _ = self.client(urllib.error.URLError("corte"))
        with self.assertRaises(urllib.error.URLError):
            client.request("POST", "/api/v1/projects/acme/api/proposals/1/merge")
        self.assertEqual(self.keys(opener), [None])

    def test_a_creation_gives_up_after_30_s_saying_it_is_not_known(self):
        client, opener, waits = self.client(*[ConnectionResetError("corte") for _ in range(7)])
        with self.assertRaisesRegex(urllib.error.URLError, "no se sabe si la escritura"):
            client.request("POST", ISSUES, body={})
        self.assertEqual(waits, [1.0, 2.0, 4.0, 8.0, 8.0, 7.0])
        self.assertEqual(len(set(self.keys(opener))), 1)

    def test_creation_routes(self):
        self.assertTrue(is_creation("POST", "/api/v1/projects/o/p/releases/v%2F1/discussion"))
        self.assertTrue(is_creation("POST", "/api/v1/orgs/o/freezes"))
        self.assertFalse(is_creation("POST", "/api/v1/projects/o/p/issues/bulk"))
        self.assertFalse(is_creation("GET", ISSUES))


if __name__ == "__main__":
    unittest.main()
