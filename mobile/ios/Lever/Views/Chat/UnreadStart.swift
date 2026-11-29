import Foundation

/// Maximum number of older history pages to auto-fetch while locating the first unread turn.
let maxUnreadStartPages = 5

struct UnreadRunMatch: Equatable {
    let run: ArchiveRecord?
    let matched: Bool
}

/// Captures a session's pre-open read cursor before the view marks it read,
/// so both already-known unread sessions and sessions whose index was slightly behind
/// the live fetch can land at the first unread turn.
struct OpenUnreadBaseline: Equatable {
    let sessionId: String?
    let readCursor: Int64
}

struct PendingUnreadStart: Equatable {
    let sessionId: String
    let readCursor: Int64
    var unreadSequence: Int64
    var pagesFetched: Int = 0
    var alignedRunId: String? = nil
}

enum UnreadStartAction: Equatable {
    case wait
    case preAlign(runId: String)
    case fetchEarlierPage(preAlignRunId: String?)
    case alignAndFinish(runId: String)
    case cancel
}

/// Selects the earliest run whose `unreadSequence` exceeds `readCursor`.
/// For legacy history predating per-run `unreadSequence`, falls back to the newest
/// turn that could have surfaced the unread state (matching Desktop `unreadStart.ts`).
func pickFirstUnreadRun(
    runs: [ArchiveRecord],
    readCursor: Int64
) -> UnreadRunMatch {
    if let firstUnread = runs.first(where: { ($0.unreadSequence ?? 0) > readCursor }) {
        return UnreadRunMatch(run: firstUnread, matched: true)
    }
    for run in runs.reversed() {
        let status = run.status
        if (!isActiveRunStatus(status) && status != "queued")
            || status == "waiting_user"
            || status == "unknown" {
            return UnreadRunMatch(run: run, matched: false)
        }
    }
    return UnreadRunMatch(run: runs.last, matched: false)
}

func evaluateUnreadStart(
    pending: PendingUnreadStart,
    runs: [ArchiveRecord],
    oldestPagedRunId: String? = nil,
    awaitingFreshFetch: Bool,
    hasMoreRemote: Bool,
    loadError: String?
) -> UnreadStartAction {
    let match = pickFirstUnreadRun(runs: runs, readCursor: pending.readCursor)

    if awaitingFreshFetch && loadError == nil {
        if match.matched, let target = match.run {
            return .preAlign(runId: target.id)
        }
        return .wait
    }

    let boundaryId = oldestPagedRunId ?? runs.first?.id
    let needsEarlierPage =
        pending.readCursor > 0
        && hasMoreRemote
        && pending.pagesFetched < maxUnreadStartPages
        && loadError == nil
        && ((match.matched && match.run?.id == boundaryId) || runs.isEmpty)

    if needsEarlierPage {
        return .fetchEarlierPage(preAlignRunId: match.matched ? match.run?.id : nil)
    }

    if match.matched, let target = match.run {
        return .alignAndFinish(runId: target.id)
    }

    if loadError != nil {
        return .cancel
    }

    if let target = match.run {
        return .alignAndFinish(runId: target.id)
    }

    return .cancel
}
