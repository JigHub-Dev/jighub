import unittest

from test_client import FakeOpener, reply

from jighub import Client


def client(*replies):
    opener = FakeOpener(*replies)
    return Client("https://hub.example.com", opener=opener), opener


class PagesTest(unittest.TestCase):
    def test_searches_follow_next_and_give_each_answer(self):
        c, opener = client(reply({"matches": 1, "next": "acme/web"}), reply({"matches": 2}))
        self.assertEqual([page["matches"] for page in c.code.search_code_pages("hola")], [1, 2])
        self.assertIn("after=acme%2Fweb", opener.requests[1].full_url)

    def test_uses_and_changes_too_and_a_repeated_next_does_not_loop(self):
        c, _ = client(reply({"next": "a"}), reply({"next": "a"}))
        self.assertEqual(len(list(c.code.search_uses_pages("acme/web", "Saluda"))), 2)
        c, opener = client(reply({"next": "b"}), reply({}))
        self.assertEqual(len(list(c.changes.search_changes_pages("arreglo"))), 2)
        self.assertIn("after=b", opener.requests[1].full_url)

    def test_thread_all_walks_the_whole_thread(self):
        c, opener = client(
            reply({"thread": [{"body": "uno"}], "thread_next_cursor": "c2"}), reply({"thread": [{"body": "dos"}]})
        )
        self.assertEqual([x["body"] for x in c.issues.thread_all("acme", "web", "7")], ["uno", "dos"])
        self.assertIn("cursor=c2", opener.requests[1].full_url)


if __name__ == "__main__":
    unittest.main()
