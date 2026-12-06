package app.lever.mobile

import app.lever.mobile.core.db.AppDatabase
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStoreProjections
import app.lever.mobile.ui.chat.MarkdownBlock
import app.lever.mobile.ui.chat.MarkdownBlockParser
import app.lever.mobile.ui.terminal.VtTerminalBuffer
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class LeverCoreLogicTest {
    @Test
    fun compactsModelNamesMatchingIOS() {
        assertEquals("6.2 Sol", compactModelDisplayName("openai/gpt-6.2-sol"))
        assertEquals("4 Neon", compactModelDisplayName("Gemini 4 Neon"))
        assertEquals("Opus 5.5", compactModelDisplayName("Claude Opus 5.5"))
        assertEquals("o3", compactModelDisplayName("openai/o3"))
    }

    @Test
    fun parsesMarkdownBlocksCleanly() {
        val md = """
            # Heading

            Paragraph text

            ```kotlin
            val a = 1
            ```

            | Col A | Col B |
            | --- | --- |
            | 1 | 2 |

            ![ext](https://example.com/pixel.png)
        """.trimIndent()
        val blocks = MarkdownBlockParser.parse(md)
        assertTrue(blocks.any { it is MarkdownBlock.Heading && it.level == 1 && it.text == "Heading" })
        assertTrue(blocks.any { it is MarkdownBlock.CodeBlock && it.language == "kotlin" })
        assertTrue(blocks.any { it is MarkdownBlock.Table && it.headers == listOf("Col A", "Col B") && it.rows.size == 1 })
        assertTrue(blocks.any { it is MarkdownBlock.Image && it.url == "https://example.com/pixel.png" })
    }

    @Test
    fun parsesUnifiedDiffWithLineNumbers() {
        val patch = """
            diff --git a/a.kt b/a.kt
            --- a/a.kt
            +++ b/a.kt
            @@ -10,3 +10,3 @@
             keep
            -old
            +new
        """.trimIndent()
        val lines = UnifiedDiffParser.parse(patch)
        val del = lines.first { it.kind == DiffLineKind.DELETE }
        val add = lines.first { it.kind == DiffLineKind.ADD }
        assertEquals(11, del.oldLine)
        assertEquals("old", del.text)
        assertEquals(11, add.newLine)
        assertEquals("new", add.text)
    }

    @Test
    fun terminalBufferHandlesAnsiAndAltScreen() {
        val term = VtTerminalBuffer(40, 10)
        term.feed("hello\r\nworld".toByteArray())
        assertEquals(listOf("hello", "world"), term.snapshotLines().take(2))

        // Enter alt screen, write vim line, exit alt screen -> original content restored
        term.feed("\u001B[?1049hVIM".toByteArray())
        assertEquals("VIM", term.snapshotLines().first())
        term.feed("\u001B[?1049l".toByteArray())
        assertEquals("hello", term.snapshotLines().first())
    }

    @Test
    fun cjkFtsQuerySeparatesIdeographs() {
        val terms = AppDatabase.searchTerms("重构安卓app")
        assertTrue(terms.contains(" 重 ") && terms.contains(" 安 ") && terms.contains("app"))
        val q = AppDatabase.buildFtsQuery("安卓 体验")
        assertEquals("\"安 卓\"* \"体 验\"*", q)
    }

    @Test
    fun sortsFeedRowsWithPinsAndPendingApprovalsFirst() {
        val dev = DeviceInfo(id = "d1", name = "Mac", role = "workstation", online = true)
        val a = AgentFeedRow(id = "d1:a", device = dev, agentId = "a", name = "Alpha", sortTimestamp = 100.0)
        val b = AgentFeedRow(id = "d1:b", device = dev, agentId = "b", name = "Beta", pendingApprovalCount = 1, sortTimestamp = 50.0)
        val c = AgentFeedRow(id = "d1:c", device = dev, agentId = "c", name = "Gamma", sortTimestamp = 10.0)

        val sorted = AgentFeedSorting.sortFeedRows(
            rows = listOf(a, b, c),
            preference = AgentSortPreference.RECENT,
            prioritizePendingApprovals = true,
            pinnedIds = setOf("d1:c"),
            manualOrder = emptyList(),
        )
        assertEquals(listOf("d1:c", "d1:b", "d1:a"), sorted.map { it.id })
    }

    @Test
    fun serializesCommandIntentWirePayloadsAccurately() {
        val send = CommandIntent(
            privateFlag = true,
            id = "cmd-1",
            kind = "send",
            deviceId = "d1",
            agentId = "a1",
            workingCopyId = "wc-1",
            chatId = "c1",
            sessionId = "s1",
            runId = "run-extra",
            requestId = "req-extra",
            operation = "reply",
            delivery = "queue",
            steerRunId = "run-steer",
            afterRunIds = listOf("run-prev"),
            editRunId = "run-edit",
            referenceSource = true,
            allowApprovals = true,
            permission = "auto",
            text = "hello",
            selection = ModelSelection(provider = "codex", model = "gpt-5.4", effort = "high", fast = false, speed = "fast", permission = "auto"),
            attachmentIds = listOf("att-1"),
            references = listOf(MessageReference(kind = "topic", name = "T1", refId = "s2", deviceId = "d2", deviceName = "Mac")),
            answer = RequestAnswer(allow = true, optionId = "opt"),
        )
        val sendJson = send.toPeerCommandJson()
        val expectedKeys = setOf(
            "commandId", "agentId", "workingCopyId", "chatId", "sessionId",
            "operation", "delivery", "steerRunId", "afterRunIds", "editRunId",
            "referenceSource", "text", "selection", "attachmentIds", "references",
        )
        assertEquals(expectedKeys, sendJson.keys)
        assertEquals("cmd-1", sendJson["commandId"]?.jsonPrimitive?.content)
        assertEquals("hello", sendJson["text"]?.jsonPrimitive?.content)
        assertEquals(null, sendJson["kind"])
        assertEquals(null, sendJson["id"])
        assertEquals(null, sendJson["deviceId"])
        assertEquals(null, sendJson["private"])

        val answer = CommandIntent(
            id = "cmd-2",
            kind = "answer",
            deviceId = "d1",
            requestId = "req-1",
            answer = RequestAnswer(allow = true, optionId = "approve"),
        )
        val answerJson = answer.toPeerCommandJson()
        assertEquals(setOf("commandId", "allow", "optionId"), answerJson.keys)
        assertEquals("cmd-2", answerJson["commandId"]?.jsonPrimitive?.content)
        assertEquals("true", answerJson["allow"]?.jsonPrimitive?.content)
        assertEquals("approve", answerJson["optionId"]?.jsonPrimitive?.content)
    }

    @Test
    fun classifiesWorkspaceFileKinds() {
        assertEquals(WorkspaceFileKind.MARKDOWN, WorkspaceFileKind.classify("README.md"))
        assertEquals(WorkspaceFileKind.IMAGE, WorkspaceFileKind.classify("assets/logo.PNG"))
        assertEquals(WorkspaceFileKind.HTML, WorkspaceFileKind.classify("report/index.html"))
        assertEquals(WorkspaceFileKind.EXTERNAL, WorkspaceFileKind.classify("doc/spec.pdf"))
        assertEquals(WorkspaceFileKind.TEXT, WorkspaceFileKind.classify("src/Main.kt"))
    }

    @Test
    fun buildsFeedRowsWithUnreadAndActiveTopics() {
        val dev = DeviceInfo(id = "mac-1", name = "Studio", role = "workstation", online = true)
        val records = listOf(
            ArchiveRecord(kind = "agent", id = "ag-1", title = "Coder", updatedAt = "2026-12-04T00:00:00Z"),
            ArchiveRecord(kind = "chat", id = "chat-1", agentId = "ag-1", updatedAt = "2026-12-04T00:01:00Z"),
            ArchiveRecord(
                kind = "session",
                id = "sess-main",
                agentId = "ag-1",
                chatId = "chat-1",
                type = "main",
                unreadSequence = 5L,
                readSequence = 5L,
                updatedAt = "2026-12-04T00:01:00Z",
            ),
            ArchiveRecord(
                kind = "session",
                id = "sess-topic-1",
                agentId = "ag-1",
                chatId = "chat-1",
                type = "topic",
                title = "Android Refactor",
                unreadSequence = 3L,
                readSequence = 1L,
                updatedAt = "2026-12-04T00:02:00Z",
            ),
        )
        val rows = LeverStoreProjections.buildFeedRows(
            devices = listOf(dev),
            indexByDevice = mapOf("mac-1" to records),
            hubReadCursors = emptyMap(),
            localReadCursors = emptyMap(),
            hubClearedCursors = emptyMap(),
            localClearedCursors = emptyMap(),
            localRestoreBase = emptyMap(),
            localPinOverrides = emptyMap(),
            composerDrafts = emptyMap(),
            sortPreference = AgentSortPreference.RECENT,
            topicSortPreference = TopicSortPreference.RECENT,
            prioritizePendingApprovals = true,
            pinnedAgentKeys = emptySet(),
            manualOrder = emptyList(),
        )
        assertEquals(1, rows.size)
        assertEquals("Coder", rows[0].name)
        assertEquals(1, rows[0].unreadSessionCount)
        assertEquals(1, rows[0].activeTopics.size)
        assertEquals("Android Refactor", rows[0].activeTopics[0].title)
    }

    @Test
    fun decodesAndPreservesOpeningBriefAndClearableZeroUnreadTopic() {
        val rawHistory = """
            {
              "session": {
                "id": "topic-open-1",
                "chatId": "chat-1",
                "agentId": "ag-1",
                "kind": "topic",
                "title": "Split Proposal",
                "opening": {
                  "brief": "Explore **Option A** first.",
                  "originRunId": "run-origin",
                  "originSessionId": "sess-main",
                  "originTopic": false
                }
              },
              "runs": [
                {
                  "id": "run-origin",
                  "sessionId": "sess-main",
                  "chatId": "chat-1",
                  "input": "split ideas",
                  "status": "completed",
                  "createdTopics": [
                    {
                      "sessionId": "topic-open-1",
                      "chatId": "chat-1",
                      "title": "Split Proposal",
                      "requestKey": "idea-1"
                    }
                  ]
                }
              ]
            }
        """.trimIndent()

        val history = LeverJson.decodeFromString(PeerHistory.serializer(), rawHistory)
        val detailSession = history.session!!.toRecord()
        assertEquals("Explore **Option A** first.", detailSession.opening?.trimmedBrief)
        assertEquals(1, history.runs!!.first().toRecord().createdTopics?.size)
        assertEquals("topic-open-1", history.runs!!.first().toRecord().createdTopics?.first()?.sessionId)

        val indexSession = ArchiveRecord(
            kind = "session",
            id = "topic-open-1",
            agentId = "ag-1",
            chatId = "chat-1",
            type = "topic",
            title = "Split Proposal",
            preview = "Explore Option A first.",
            messageAt = "2026-12-06T09:00:00Z",
            unreadSequence = 0L,
        )
        // Sparse detail response adds opening without wiping overview preview/messageAt.
        val mergedWithDetail = app.lever.mobile.store.LeverStore.mergeSessionRecord(indexSession, detailSession)
        assertEquals("Explore **Option A** first.", mergedWithDetail.opening?.trimmedBrief)
        assertEquals("Explore Option A first.", mergedWithDetail.preview)
        assertEquals("2026-12-06T09:00:00Z", mergedWithDetail.messageAt)

        // Subsequent realtime conversation update omitting opening keeps existing opening.
        val realtimeUpdate = indexSession.copy(unreadSequence = 42L, messageAt = "2026-12-06T09:05:00Z", preview = "Looks good")
        val mergedAfterRealtime = app.lever.mobile.store.LeverStore.mergeSessionRecord(mergedWithDetail, realtimeUpdate)
        assertEquals("Explore **Option A** first.", mergedAfterRealtime.opening?.trimmedBrief)
        assertEquals(42L, mergedAfterRealtime.unreadSequence)
        assertEquals("Looks good", mergedAfterRealtime.preview)

        // UnreadSequence=0 standalone topic stays visible without unread dot and clears with floor 1.
        val dev = DeviceInfo(id = "mac-1", name = "Studio", role = "workstation", online = true)
        val feed = LeverStoreProjections.buildFeedRows(
            devices = listOf(dev),
            indexByDevice = mapOf(
                "mac-1" to listOf(
                    ArchiveRecord(kind = "agent", id = "ag-1", title = "Coder"),
                    ArchiveRecord(kind = "chat", id = "chat-1", agentId = "ag-1"),
                    indexSession,
                ),
            ),
            hubReadCursors = emptyMap(),
            localReadCursors = emptyMap(),
            hubClearedCursors = emptyMap(),
            localClearedCursors = emptyMap(),
            localRestoreBase = emptyMap(),
            localPinOverrides = emptyMap(),
            composerDrafts = emptyMap(),
            sortPreference = AgentSortPreference.RECENT,
            topicSortPreference = TopicSortPreference.RECENT,
            prioritizePendingApprovals = true,
            pinnedAgentKeys = emptySet(),
            manualOrder = emptyList(),
        )
        assertEquals(0, feed[0].unreadSessionCount)
        assertEquals(1, feed[0].activeTopics.size)
        assertEquals(false, feed[0].activeTopics[0].isUnread)
        assertEquals(listOf(ClearMark("topic-open-1", 1L)), feed[0].clearableMarks)

        val snap = LeverStoreProjections.buildTimelineSnapshot(
            deviceId = "mac-1",
            chatId = "chat-1",
            agentId = "ag-1",
            records = listOf(mergedWithDetail),
            queuedRuns = emptyList(),
            comparisons = emptyList(),
            pendingSends = emptyList(),
            hubReadCursors = emptyMap(),
            localReadCursors = emptyMap(),
            hubClearedCursors = emptyMap(),
            localClearedCursors = emptyMap(),
            localRestoreBase = emptyMap(),
            localPinOverrides = emptyMap(),
            composerDrafts = emptyMap(),
        )
        assertEquals("Explore **Option A** first.", snap.topics.first().opening?.trimmedBrief)
    }
}
