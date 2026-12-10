import Foundation
import Observation
import SwiftTerm

struct RemoteTerminalSummary: Decodable, Identifiable, Equatable {
    let id: String
    let agentId: String
    let sessionId: String?
    let cwd: String
    let cols: Int
    let rows: Int
    let status: String
    let exitCode: Int?
    let viewerCount: Int
    let createdAt: String
    let updatedAt: String
}

enum RemoteTerminalMode: String, Equatable {
    case control
    case observe
}

@MainActor @Observable
final class RemoteTerminalClient {
    var status = L("正在连接", "Connecting")
    var connected = false
    var finished = false
    var canRestartFresh = false
    var mode: RemoteTerminalMode = .control
    var terminalId = UUID().uuidString
    var terminals: [RemoteTerminalSummary] = []
    var activeViewerCount = 1

    @ObservationIgnored weak var view: TerminalView?
    @ObservationIgnored private let clientId = UUID().uuidString
    @ObservationIgnored private var socket: URLSessionWebSocketTask?
    @ObservationIgnored private var output: AsyncStream<URLSessionWebSocketTask.Message>.Continuation?
    @ObservationIgnored private var ready = false
    @ObservationIgnored private var startedCurrent = false
    @ObservationIgnored private var lastSeq: Int64 = 0
    @ObservationIgnored private var generation: String?
    @ObservationIgnored private var size = GridSize(cols: 80, rows: 24)
    @ObservationIgnored private var remoteSize: GridSize?
    @ObservationIgnored private var lastSentSize: GridSize?
    @ObservationIgnored private var applyingSize = false
    @ObservationIgnored private var pendingResize: Task<Void, Never>?

    struct Request: Encodable {
        let node, agent, sessionId, terminalId: String
        let cols, rows: Int
        let start: Bool
        let mode: String
        let clientId: String
        let clientType: String
        let afterSeq: Int64?
        let generation: String?
    }
    private struct GridSize: Equatable { let cols, rows: Int }
    private struct Control: Decodable {
        let type: String
        let cols, rows, code, viewerCount: Int?
        let seq: Int64?
        let incremental, resync: Bool?
        let generation, mode, message: String?
    }

    func refreshTerminals(device: String, agent: String, session: String?) async -> [RemoteTerminalSummary] {
        var path = "/api/nodes/\(device)/agents/\(agent)/terminals"
        if let session, !session.isEmpty,
           let encoded = session.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) {
            path += "?sessionId=\(encoded)"
        }
        let list: [RemoteTerminalSummary] = (try? await LeverBridge.shared.request("GET", path: path)) ?? []
        terminals = list
        return list
    }

    func bootstrap(device: String, agent: String, session: String?) async {
        let list = await refreshTerminals(device: device, agent: agent, session: session)
        if let existing = list.last(where: { $0.status == "running" }) {
            // If another client (e.g. Desktop) is already attached, attach in observe
            // mode by default so opening on mobile does not shrink the desktop grid.
            selectTerminal(existing.id, observe: existing.viewerCount > 0)
        } else {
            startNewTerminal()
        }
    }

    func selectTerminal(_ id: String, observe: Bool) {
        terminalId = id
        mode = observe ? .observe : .control
        startedCurrent = true
        lastSeq = 0
        generation = nil
        finished = false
        canRestartFresh = false
        connected = false
    }

    func startNewTerminal() {
        terminalId = UUID().uuidString
        mode = .control
        startedCurrent = false
        lastSeq = 0
        generation = nil
        finished = false
        canRestartFresh = false
        connected = false
    }

    func terminateTerminal(device: String, agent: String, session: String?, id: String) async {
        var path = "/api/nodes/\(device)/agents/\(agent)/terminal"
        if let session, !session.isEmpty,
           let encoded = session.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) {
            path += "?sessionId=\(encoded)"
        }
        try? await LeverBridge.shared.requestVoid("DELETE", path: path, body: ["ids": [id]])
        _ = await refreshTerminals(device: device, agent: agent, session: session)
    }

    func setMode(_ next: RemoteTerminalMode) {
        guard mode != next else { return }
        mode = next
        guard ready else { return }
        enqueue(.string("{\"type\":\"\(next.rawValue)\"}"))
        status = next == .observe ? L("只看中", "View-only") : L("已连接", "Connected")
        if next == .control {
            lastSentSize = nil
            sendResizeIfNeeded()
        }
    }

    func connect(device: String, agent: String, session: String?) async {
        finished = false
        canRestartFresh = false
        connected = false
        var retryDelayNs: UInt64 = 500_000_000
        var reconnectStartedAt: Date?

        while !Task.isCancelled {
            ready = false
            remoteSize = nil
            lastSentSize = nil
            pendingResize?.cancel()
            pendingResize = nil
            status = reconnectStartedAt == nil ? (startedCurrent ? L("正在重连…", "Reconnecting…") : L("正在连接", "Connecting")) : L("正在重连…", "Reconnecting…")

            let request = Request(
                node: device,
                agent: agent,
                sessionId: session ?? "",
                terminalId: terminalId,
                cols: size.cols,
                rows: size.rows,
                start: !startedCurrent,
                mode: mode.rawValue,
                clientId: clientId,
                clientType: "mobile",
                afterSeq: lastSeq > 0 ? lastSeq : nil,
                generation: lastSeq > 0 ? generation : nil
            )

            var terminalStop = false
            var transientFailureMessage: String?

            do {
                let location: String = try await LeverBridge.shared.request("POST", path: "/native/terminal", body: request)
                guard let url = URL(string: location), url.scheme == "ws", url.host == "127.0.0.1", let port = url.port else {
                    throw LeverCoreError.invalidResponse
                }
                defer {
                    Task { try? await LeverBridge.shared.requestVoid("POST", path: "/native/terminal/close", body: ["host": "127.0.0.1:\(port)"]) }
                }
                try Task.checkCancellation()
                let ws = URLSession.shared.webSocketTask(with: url)
                let (stream, continuation) = AsyncStream<URLSessionWebSocketTask.Message>.makeStream(bufferingPolicy: .bufferingOldest(64))
                socket = ws
                output = continuation
                ws.resume()
                let writer = Task {
                    do { for await frame in stream { try await ws.send(frame) } }
                    catch { ws.cancel(with: .goingAway, reason: nil) }
                }
                defer {
                    continuation.finish()
                    writer.cancel()
                    ws.cancel(with: .goingAway, reason: nil)
                    if socket === ws {
                        pendingResize?.cancel()
                        pendingResize = nil
                        socket = nil
                        output = nil
                        ready = false
                        connected = false
                        remoteSize = nil
                        lastSentSize = nil
                    }
                }
                try await withTaskCancellationHandler {
                    while !Task.isCancelled {
                        switch try await ws.receive() {
                        case .data(let bytes):
                            guard let view else { terminalStop = true; return }
                            lastSeq += 1
                            view.feed(byteArray: Array(bytes)[...])
                            try await ws.send(.string(#"{"type":"ack"}"#))
                        case .string(let json):
                            let control = try JSONDecoder().decode(Control.self, from: Data(json.utf8))
                            switch control.type {
                            case "replay":
                                startedCurrent = true
                                if let seq = control.seq { lastSeq = seq }
                                if let gen = control.generation { generation = gen }
                                if let vc = control.viewerCount { activeViewerCount = vc }
                                if control.incremental != true || control.resync == true {
                                    view?.resetToInitialState()
                                }
                                if let cols = control.cols, let rows = control.rows,
                                   (2...500).contains(cols), (1...300).contains(rows) {
                                    let next = GridSize(cols: cols, rows: rows)
                                    remoteSize = next
                                    applyRemoteSize(next)
                                }
                            case "size":
                                if let seq = control.seq { lastSeq = seq }
                                if let cols = control.cols, let rows = control.rows,
                                   (2...500).contains(cols), (1...300).contains(rows) {
                                    let next = GridSize(cols: cols, rows: rows)
                                    remoteSize = next
                                    applyRemoteSize(next)
                                }
                            case "ready":
                                ready = true
                                connected = true
                                retryDelayNs = 500_000_000
                                reconnectStartedAt = nil
                                if let seq = control.seq { lastSeq = seq }
                                if let gen = control.generation { generation = gen }
                                if let vc = control.viewerCount { activeViewerCount = vc }
                                if let serverMode = control.mode, let parsed = RemoteTerminalMode(rawValue: serverMode) {
                                    mode = parsed
                                }
                                status = mode == .observe ? L("只看中", "View-only") : L("已连接", "Connected")
                                lastSentSize = remoteSize
                                pendingResize?.cancel()
                                if mode == .control {
                                    sendResizeIfNeeded()
                                }
                            case "exit":
                                status = L("终端已退出（\(control.code ?? 0)）", "Exited (\(control.code ?? 0))")
                                finished = true
                                canRestartFresh = true
                                terminalStop = true
                                return
                            case "ended", "error":
                                status = control.message ?? L("终端已关闭", "Terminal ended")
                                finished = true
                                canRestartFresh = true
                                terminalStop = true
                                return
                            case "busy":
                                // Transient handoff; retry in outer loop.
                                return
                            default:
                                continue
                            }
                        @unknown default:
                            continue
                        }
                    }
                } onCancel: { ws.cancel(with: .goingAway, reason: nil) }
            } catch {
                if Task.isCancelled { return }
                transientFailureMessage = error.localizedDescription
            }

            if Task.isCancelled || terminalStop {
                return
            }

            let started = reconnectStartedAt ?? Date()
            reconnectStartedAt = started
            if Date().timeIntervalSince(started) >= 30 {
                status = transientFailureMessage ?? L("连接已断开", "Connection closed")
                finished = true
                canRestartFresh = false
                return
            }

            status = L("正在重连…", "Reconnecting…")
            try? await Task.sleep(nanoseconds: retryDelayNs)
            retryDelayNs = min(retryDelayNs * 2, 5_000_000_000)
        }
    }

    func input(_ data: Data) {
        if ready && mode == .control {
            enqueue(.data(data))
        }
    }

    func resize(cols: Int, rows: Int) {
        // TerminalView.resize(cols:rows:) synchronously invokes sizeChanged(_:newCols:newRows:);
        // ignore echoes from remote replay/size frames to avoid clobbering viewport size or looping.
        guard !applyingSize, (2...500).contains(cols), (1...300).contains(rows) else { return }
        let next = GridSize(cols: cols, rows: rows)
        guard next != size else { return }
        size = next
        guard ready && mode == .control else { return }
        scheduleResize()
    }

    private func applyRemoteSize(_ next: GridSize) {
        guard let view else { return }
        let current = view.terminalDimensions
        guard current.cols != next.cols || current.rows != next.rows else { return }
        applyingSize = true
        defer { applyingSize = false }
        view.resize(cols: next.cols, rows: next.rows)
    }

    private func scheduleResize() {
        pendingResize?.cancel()
        pendingResize = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(100))
            guard !Task.isCancelled else { return }
            self?.sendResizeIfNeeded()
        }
    }

    private func sendResizeIfNeeded() {
        pendingResize = nil
        guard ready, mode == .control, size != lastSentSize else { return }
        lastSentSize = size
        enqueue(.string("{\"type\":\"resize\",\"cols\":\(size.cols),\"rows\":\(size.rows)}"))
    }

    private func enqueue(_ frame: URLSessionWebSocketTask.Message) {
        if case .dropped = output?.yield(frame) {
            socket?.cancel(with: .goingAway, reason: nil)
        }
    }
}
