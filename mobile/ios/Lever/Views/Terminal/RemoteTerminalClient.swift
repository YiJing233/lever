import Foundation
import Observation
import SwiftTerm

@MainActor @Observable
final class RemoteTerminalClient {
    var status = "正在连接"
    var finished = false
    @ObservationIgnored weak var view: TerminalView?
    @ObservationIgnored private let terminalId = UUID().uuidString
    @ObservationIgnored private var socket: URLSessionWebSocketTask?
    @ObservationIgnored private var output: AsyncStream<URLSessionWebSocketTask.Message>.Continuation?
    @ObservationIgnored private var ready = false
    @ObservationIgnored private var size = GridSize(cols: 80, rows: 24)
    @ObservationIgnored private var remoteSize: GridSize?
    @ObservationIgnored private var lastSentSize: GridSize?
    @ObservationIgnored private var applyingSize = false
    @ObservationIgnored private var pendingResize: Task<Void, Never>?

    struct Request: Encodable {
        let node, agent, sessionId, terminalId: String
        let cols, rows: Int
    }
    private struct GridSize: Equatable { let cols, rows: Int }
    private struct Control: Decodable { let type: String; let cols, rows, code: Int?; let message: String? }

    func connect(device: String, agent: String, session: String?) async {
        finished = false
        ready = false
        remoteSize = nil
        lastSentSize = nil
        pendingResize?.cancel()
        pendingResize = nil
        status = "正在连接"
        let request = Request(node: device, agent: agent, sessionId: session ?? "", terminalId: terminalId, cols: size.cols, rows: size.rows)
        do {
            let location: String = try await LeverBridge.shared.request("POST", path: "/native/terminal", body: request)
            guard let url = URL(string: location), url.scheme == "ws", url.host == "127.0.0.1", let port = url.port else { throw LeverCoreError.invalidResponse }
            defer {
                Task { try? await LeverBridge.shared.requestVoid("POST", path: "/native/terminal/close", body: ["host":"127.0.0.1:\(port)"]) }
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
                    remoteSize = nil
                    lastSentSize = nil
                }
            }
            try await withTaskCancellationHandler {
                while !Task.isCancelled {
                    switch try await ws.receive() {
                    case .data(let bytes):
                        guard let view else { return }
                        view.feed(byteArray: Array(bytes)[...])
                        try await ws.send(.string(#"{"type":"ack"}"#))
                    case .string(let json):
                        let control = try JSONDecoder().decode(Control.self, from: Data(json.utf8))
                        switch control.type {
                        case "replay", "size":
                            if control.type == "replay" { view?.resetToInitialState() }
                            if let cols = control.cols, let rows = control.rows,
                               (2...500).contains(cols), (1...300).contains(rows) {
                                let next = GridSize(cols: cols, rows: rows)
                                remoteSize = next
                                applyRemoteSize(next)
                            }
                        case "ready":
                            ready = true
                            status = "已连接"
                            lastSentSize = remoteSize
                            pendingResize?.cancel()
                            sendResizeIfNeeded()
                        case "exit": status = "终端已退出（\(control.code ?? 0)）"; finished = true; return
                        case "ended", "busy", "error":
                            status = control.message ?? (control.type == "busy" ? "终端已被占用" : "终端已关闭")
                            finished = true
                            return
                        default: continue
                        }
                    @unknown default: continue
                    }
                }
            } onCancel: { ws.cancel(with: .goingAway, reason: nil) }
        } catch {
            if !Task.isCancelled { status = error.localizedDescription; finished = true }
        }
    }

    func input(_ data: Data) { if ready { enqueue(.data(data)) } }

    func resize(cols: Int, rows: Int) {
        // TerminalView.resize(cols:rows:) synchronously invokes sizeChanged(_:newCols:newRows:);
        // ignore echoes from remote replay/size frames to avoid clobbering viewport size or looping.
        guard !applyingSize, (2...500).contains(cols), (1...300).contains(rows) else { return }
        let next = GridSize(cols: cols, rows: rows)
        guard next != size else { return }
        size = next
        guard ready else { return }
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
        guard ready, size != lastSentSize else { return }
        lastSentSize = size
        enqueue(.string("{\"type\":\"resize\",\"cols\":\(size.cols),\"rows\":\(size.rows)}"))
    }

    private func enqueue(_ frame: URLSessionWebSocketTask.Message) {
        if case .dropped = output?.yield(frame) {
            socket?.cancel(with: .goingAway, reason: nil)
        }
    }
}
