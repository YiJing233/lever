import json
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import Mock

from archive import MessageArchive, extract_message_content
from bridge import Channel


class FakeDecoder:
    @staticmethod
    def message_dict(raw, at_me=False):
        return {
            "msg_type": raw.get("type", 4),
            "from_type": raw.get("fromType", 1),
            "chat_type": raw.get("kind", 2),
            "content": raw.get("body", ""),
            "content_data": raw.get("content_data"),
            "from_id": raw.get("fromId", ""),
            "at_me": bool(at_me or raw.get("isAtMe")),
            "at_all": bool(raw.get("isAtAll")),
        }

    @staticmethod
    def is_thread_chat(info):
        return info.get("chatMode") == 2

    @staticmethod
    def extract_rich_text(rich):
        return rich.get("plain", "")


class ArchiveTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.now = 1_765_000_000
        self.client = Mock()
        self.client.get_chat_info.side_effect = lambda cid: {
            "name": {"100": "研发群", "200": "私密群", "300": "发布群"}.get(str(cid), f"群{cid}"),
            "chatMode": 1,
            "openChatId": f"oc_{cid}",
        }
        self.client.get_user_info.side_effect = lambda uid: {
            "name": {"12": "我自己", "34": "张三", "56": "李四"}.get(str(uid), "")
        }
        self.client.api.return_value = {"messages": {}}
        self.archive = MessageArchive(
            self.tmp.name,
            self.client,
            owner="12",
            decoders=FakeDecoder,
            region="feishu",
            clock=lambda: self.now,
            start_worker=False,
        )
        self.addCleanup(self.archive.close)

    def _query(self, sql, params=()):
        conn = sqlite3.connect(str(Path(self.tmp.name) / "archive.db"))
        try:
            return conn.execute(sql, params).fetchall()
        finally:
            conn.close()

    def test_disabled_by_default(self):
        stored = self.archive.ingest_message({
            "id": "1", "chatId": "100", "fromId": "34", "kind": 1, "body": "hi", "createTime": self.now,
        })
        self.assertFalse(stored)
        self.assertFalse((Path(self.tmp.name) / "archive.db").exists())

    def test_filtering_rules_context_and_loop_exclusion(self):
        self.archive.configure({
            "enabled": True,
            "mentions": True,
            "includeAll": False,
            "directMessages": True,
            "myReplies": True,
            "watchedChats": ["300"],
            "excludedChats": ["200"],
            "retentionDays": 30,
            "contextBefore": 2,
            "contextAfter": 1,
        })

        # Plain unrelated group chat message is skipped.
        self.assertFalse(self.archive.ingest_message({
            "id": "10", "chatId": "100", "fromId": "34", "kind": 2, "position": 10,
            "body": "闲聊一下", "createTime": self.now,
        }))

        # @all is skipped when includeAll is False.
        self.assertFalse(self.archive.ingest_message({
            "id": "11", "chatId": "100", "fromId": "34", "kind": 2, "position": 11,
            "isAtAll": True, "body": "@所有人 下午体检", "createTime": self.now + 1,
        }))

        # Excluded chat drops even direct @mentions and my own replies.
        self.assertFalse(self.archive.ingest_message({
            "id": "12", "chatId": "200", "fromId": "34", "kind": 2, "position": 1,
            "isAtMe": True, "body": "@你 薪酬沟通", "createTime": self.now + 2,
        }))

        # @mention captures message + contextBefore pulled via API.
        def api_side_effect(method, params):
            if method == "messages.PullMessagesByPositionsRequest" and params["chatId"] == "100":
                return {"messages": {
                    "9": {"id": "9", "chatId": "100", "fromId": "56", "kind": 2, "position": 11,
                          "body": "前文：发布完接口开始抖动", "createTime": self.now + 5},
                }}
            return {"messages": {}}

        self.client.api.side_effect = api_side_effect
        self.assertTrue(self.archive.ingest_message({
            "id": "13", "chatId": "100", "fromId": "34", "kind": 2, "position": 12,
            "isAtMe": True, "body": "接口超时了 https://example.com/pr/42", "createTime": self.now + 10,
        }))

        # Next 1 plain group message is captured as trailing context (contextAfter=1), second is dropped.
        self.assertTrue(self.archive.ingest_message({
            "id": "14", "chatId": "100", "fromId": "56", "kind": 2, "position": 13,
            "body": "补充：错误码 504", "createTime": self.now + 12,
        }))
        self.assertFalse(self.archive.ingest_message({
            "id": "15", "chatId": "100", "fromId": "56", "kind": 2, "position": 14,
            "body": "再下一句无关消息", "createTime": self.now + 15,
        }))

        # Outbound reply recorded by Lever is excluded to prevent self-loop.
        self.archive.record_sent("16")
        self.assertFalse(self.archive.ingest_message({
            "id": "16", "chatId": "100", "fromId": "12", "kind": 2, "position": 15,
            "body": "Lever 自动回发内容", "createTime": self.now + 16,
        }))

        # Watched chat captures plain message without mention.
        self.assertTrue(self.archive.ingest_message({
            "id": "20", "chatId": "300", "fromId": "34", "kind": 2, "position": 1,
            "body": "v1.2 已全量发布", "createTime": self.now + 20,
        }))

        rows = self._query("SELECT msg_id, sender_name, is_context_only, links_json FROM messages WHERE chat_id='100' ORDER BY created_at")
        self.assertEqual([(r[0], r[1], r[2]) for r in rows], [("9", "李四", 1), ("13", "张三", 0), ("14", "李四", 1)])
        self.assertEqual(json.loads(rows[1][3]), ["https://example.com/pr/42"])

    def test_watched_thread_tracks_owner_reply_and_followup(self):
        self.archive.configure({"enabled": True, "myReplies": True, "mentions": True, "directMessages": True, "contextBefore": 0})
        self.assertTrue(self.archive.ingest_message({
            "id": "50", "chatId": "100", "fromId": "12", "kind": 2,
            "threadId": "40", "threadMessageType": 2, "threadPosition": 2,
            "body": "好，我下午看一下这个问题", "createTime": self.now,
        }))
        # Later colleague reply in same thread without @mention is captured via watched_threads.
        self.assertTrue(self.archive.ingest_message({
            "id": "51", "chatId": "100", "fromId": "34", "kind": 2,
            "threadId": "40", "threadMessageType": 2, "threadPosition": 3,
            "body": "辛苦，已补充复现步骤", "createTime": self.now + 60,
        }))
        row = self._query(
            "SELECT triggers, signal_count, last_sender_is_me, my_last_reply_at, other_last_msg_at, app_link FROM threads WHERE thread_key='thread:100:40'"
        )[0]
        self.assertEqual(row[0], "my_reply,watched_thread")
        self.assertEqual(row[1], 2)
        self.assertEqual(row[2], 0)
        self.assertEqual(row[3], self.now)
        self.assertEqual(row[4], self.now + 60)
        self.assertEqual(row[5], "https://applink.feishu.cn/client/chat/open?openChatId=oc_100")

    def test_prune_and_channel_rpc_clear(self):
        self.archive.configure({"enabled": True, "directMessages": True, "retentionDays": 7, "contextBefore": 0})
        self.assertTrue(self.archive.ingest_message({
            "id": "60", "chatId": "500", "fromId": "34", "kind": 1,
            "body": "旧消息", "createTime": self.now - 6 * 86400,
        }))
        self.assertTrue(self.archive.ingest_message({
            "id": "61", "chatId": "500", "fromId": "34", "kind": 1,
            "body": "新消息", "createTime": self.now,
        }))
        # Advance clock by 2 days so msg 60 exceeds 7-day retention.
        self.now += 2 * 86400
        self.archive.configure({"enabled": True, "directMessages": True, "retentionDays": 7, "contextBefore": 0})
        ids = [r[0] for r in self._query("SELECT msg_id FROM messages ORDER BY msg_id")]
        self.assertEqual(ids, ["61"])

        channel = Channel(self.client, "12", FakeDecoder, archive=self.archive)
        self.assertEqual(channel.handle({"method": "clear_archive"}), {"status": "ok"})
        self.assertEqual(self._query("SELECT COUNT(*) FROM messages")[0][0], 0)
        self.assertEqual(self._query("SELECT COUNT(*) FROM threads")[0][0], 0)

    def test_card_content_extraction(self):
        decoded = {
            "msg_type": 14,
            "content": "",
            "content_data": {
                "title": "CI Failed",
                "elements": [{"text": "build #99 failed"}, {"url": "https://ci.example.com/99"}],
            },
        }
        text, links = extract_message_content(decoded, {}, FakeDecoder)
        self.assertIn("[卡片] CI Failed", text)
        self.assertIn("build #99 failed", text)
        self.assertEqual(links, ["https://ci.example.com/99"])

    def test_backfill_fetches_missed_messages(self):
        self.archive.configure({"enabled": True, "directMessages": True, "contextBefore": 0})
        self.archive.ingest_message({
            "id": "70", "chatId": "500", "fromId": "34", "kind": 1, "position": 5,
            "body": "在线消息", "createTime": self.now - 100,
        })

        def api_backfill(method, params):
            if method == "messages.PullMessagesByPositionsRequest" and params["chatId"] == "500":
                return {"messages": {
                    "71": {"id": "71", "chatId": "500", "fromId": "34", "kind": 1, "position": 6,
                           "body": "断线期间消息", "createTime": self.now - 10},
                }}
            return {"messages": {}}

        self.client.api.side_effect = api_backfill
        added = self.archive.run_backfill()
        self.assertEqual(added, 1)
        ids = [r[0] for r in self._query("SELECT msg_id FROM messages ORDER BY msg_id")]
        self.assertEqual(ids, ["70", "71"])
        # Re-running backfill is idempotent.
        self.assertEqual(self.archive.run_backfill(), 0)


if __name__ == "__main__":
    unittest.main()
