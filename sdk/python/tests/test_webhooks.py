import io
import sys
import time
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from jighub import webhooks  # noqa: E402

# El mismo vector que las pruebas del SDK de Go (sdk/go/jighub/webhooks) y del servidor.
SECRET = "whsec_vector_fijo"
TIME = 1700000000
BODY = b'{"event":"ping","id":"evt_1"}'
HEADER = "t=1700000000,v1=8d06a3b30e564e7fc9b836cf79708e8b4860818ebe87314fa2c013380d9b4c5b"
NOW = TIME + 60


class WebhooksTest(unittest.TestCase):
    def rejects(self, reason, secret, header, body=BODY, **kwargs):
        kwargs.setdefault("now", NOW)
        with self.assertRaises(webhooks.WebhookError) as caught:
            webhooks.verify(secret, header, body, **kwargs)
        self.assertEqual(caught.exception.reason, reason, header)

    def test_signs_like_the_server_and_the_go_sdk(self):
        self.assertEqual(webhooks.sign(SECRET, TIME + 0.999, BODY), HEADER)
        self.assertEqual(webhooks.sign(SECRET, TIME, BODY.decode()), HEADER)

    def test_accepts_the_good_signature_and_rejects_other_body_or_secret(self):
        webhooks.verify(SECRET, HEADER, BODY, now=NOW)
        webhooks.verify(SECRET, " t=1700000000 , " + HEADER[HEADER.index("v1=") :], BODY, now=NOW)
        self.rejects("mismatch", SECRET, HEADER, BODY + b" ")
        self.rejects("mismatch", "otro", HEADER)
        self.rejects("mismatch", SECRET, "t=1700000000,v1=ñ")

    def test_clock_tolerance_both_ways_and_zero_disables_it(self):
        webhooks.verify(SECRET, HEADER, BODY, now=TIME + 300)
        webhooks.verify(SECRET, HEADER, BODY, now=TIME - 300)
        self.rejects("timestamp", SECRET, HEADER, now=TIME + 301)
        self.rejects("timestamp", SECRET, HEADER, now=TIME - 301)
        self.rejects("timestamp", SECRET, HEADER, tolerance=float("nan"))
        webhooks.verify(SECRET, HEADER, BODY, now=TIME + 86400, tolerance=0)

    def test_malformed_headers_and_empty_secret(self):
        for bad in ("", "basura", "t=abc,v1=00", "t=1700000000", "v1=00", "t=1_700,v1=00", "t=99999999999999999999,v1=00"):
            self.rejects("malformed", SECRET, bad)
        self.rejects("malformed", SECRET, None)
        with self.assertRaises(ValueError):
            webhooks.verify("", HEADER, BODY, now=NOW)

    def test_any_v1_is_valid_during_a_rotation(self):
        old = webhooks.sign("whsec_viejo", TIME, BODY)
        both = HEADER + "," + old[old.index("v1=") :]
        webhooks.verify(SECRET, both, BODY, now=NOW)
        webhooks.verify("whsec_viejo", both, BODY, now=NOW)
        self.rejects("mismatch", "whsec_otro", both)

    def test_verify_request_reads_the_body_up_to_one_mib(self):
        def request(body):
            headers = {"Content-Length": str(len(body)), webhooks.HEADER_SIGNATURE: webhooks.sign(SECRET, time.time(), body)}
            return headers, io.BytesIO(body)

        self.assertEqual(webhooks.verify_request(SECRET, *request(BODY)), BODY)
        with self.assertRaises(webhooks.WebhookError) as caught:
            webhooks.verify_request(SECRET, *request(b"a" * ((1 << 20) + 1)))
        self.assertEqual(caught.exception.reason, "too_large")


if __name__ == "__main__":
    unittest.main()
