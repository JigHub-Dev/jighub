import json
import unittest

from agent_example import propose_next_issue
from test_client import FakeOpener, reply

from jighub import Client

TAKEN = {"taken": True, "number": 7, "title": "Falla el saludo", "brief": "Arregla el saludo."}
API = "https://hub.example.com/api/v1/projects/acme/web"


class AgentExampleTest(unittest.TestCase):
    def run_example(self, solve, *replies):
        opener = FakeOpener(*replies)
        client = Client("https://hub.example.com", "jh_agt_prueba", opener=opener)
        result = propose_next_issue(client, "acme", "web", solve)
        calls = [
            (r.get_method(), r.full_url[len(API) :], None if r.data is None else json.loads(r.data)) for r in opener.requests
        ]
        return result, calls

    def test_takes_an_issue_and_proposes_the_change(self):
        def solve(brief, read):
            self.assertEqual(brief, "Arregla el saludo.")
            return {"hola.txt": read("hola.txt") + "!"}

        result, calls = self.run_example(
            solve,
            reply(TAKEN),
            reply({"tip": 42}),
            reply({"content": "hola"}),
            reply({"number": 3, "url": "https://hub.example.com/acme/web/p/3"}),
            reply({}),
        )
        self.assertEqual(result["number"], 3)
        self.assertEqual(
            [(method, path) for method, path, _ in calls],
            [
                ("POST", "/queue/next"),
                ("GET", "/trunk"),
                ("GET", "/file?ref=42&path=hola.txt"),
                ("POST", "/proposals"),
                ("POST", "/issues/7/comments"),
            ],
        )
        self.assertEqual(calls[3][2]["base_tx"], 42)
        self.assertEqual(calls[3][2]["body"], "fixes #7")
        self.assertEqual(calls[3][2]["files"], [{"path": "hola.txt", "content": "hola!"}])

    def test_releases_the_issue_when_there_is_no_change(self):
        result, calls = self.run_example(lambda brief, read: {}, reply(TAKEN), reply({"tip": 42}), reply(status=204))
        self.assertIsNone(result)
        self.assertEqual(calls[-1][:2], ("POST", "/issues/7/queue/release"))
        self.assertEqual(sorted(calls[-1][2]), ["reason", "tried"])

    def test_releases_the_issue_when_solving_fails(self):
        def solve(brief, read):
            raise RuntimeError("secreto que no debe salir")

        opener = FakeOpener(reply(TAKEN), reply({"tip": 42}), reply(status=204))
        client = Client("https://hub.example.com", opener=opener)
        with self.assertRaises(RuntimeError):
            propose_next_issue(client, "acme", "web", solve)
        self.assertNotIn(b"secreto", opener.requests[-1].data)

    def test_nothing_to_take(self):
        result, calls = self.run_example(lambda brief, read: {}, reply({"taken": False}))
        self.assertIsNone(result)
        self.assertEqual(len(calls), 1)


if __name__ == "__main__":
    unittest.main()
