import Foundation
import Observation
import UIKit

struct BrowserUseTab: Codable, Sendable, Equatable, Hashable, Identifiable {
    let id: String
    let url: String
    let title: String
    let owner: String?
    let epoch: UInt64?
}

struct BrowserUseStatus: Codable, Sendable, Equatable {
    let enabled: Bool
    let agentScope: String?
    let available: Bool
    let browserPath: String?
    let running: Bool
    let owner: String
    let epoch: UInt64
    let tabs: [BrowserUseTab]
}

private struct BrowserStreamOpenRequest: Encodable {
    let node: String
    let tabId: String
    let width: Int
    let height: Int
}

private struct BrowserOwnerRequest: Encodable {
    let tabId: String?
    let owner: String
}

private struct BrowserCreateTabRequest: Encodable {
    let url: String?
}

private struct BrowserStreamControlMsg: Decodable {
    let type: String
    let tabId: String?
    let url: String?
    let title: String?
    let width: Int?
    let height: Int?
    let mobile: Bool?
    let owner: String?
    let epoch: UInt64?
    let error: String?
}

@MainActor @Observable
final class RemoteBrowserClient {
    var status: BrowserUseStatus?
    var selectedTabId: String = ""
    var currentFrame: UIImage?
    var currentURL: String = ""
    var currentTitle: String = ""
    var viewportWidth: Int = 1280
    var viewportHeight: Int = 800
    var isMobileViewport: Bool = false
    var isLoadingStatus: Bool = true
    var isConnecting: Bool = false
    var isConnected: Bool = false
    var isBusy: Bool = false
    var statusError: String?
    var streamError: String?

    @ObservationIgnored private var socket: URLSessionWebSocketTask?
    @ObservationIgnored private var output: AsyncStream<URLSessionWebSocketTask.Message>.Continuation?

    var tabs: [BrowserUseTab] { status?.tabs ?? [] }

    var activeTabId: String {
        guard status?.running == true, !tabs.isEmpty else { return "" }
        if !selectedTabId.isEmpty, tabs.contains(where: { $0.id == selectedTabId }) {
            return selectedTabId
        }
        return tabs.first?.id ?? ""
    }

    var activeTab: BrowserUseTab? {
        let id = activeTabId
        return tabs.first(where: { $0.id == id })
    }

    var isHumanControlled: Bool {
        if let tabOwner = activeTab?.owner, !tabOwner.isEmpty {
            return tabOwner == "human"
        }
        return status?.owner == "human"
    }

    func refreshStatus(device: String, silent: Bool = false) async {
        if !silent {
            isLoadingStatus = true
        }
        statusError = nil
        do {
            let fetched: BrowserUseStatus = try await LeverBridge.shared.request(
                "GET",
                path: "/api/nodes/\(device)/browser-use"
            )
            applyStatus(fetched)
        } catch {
            statusError = error.localizedDescription
        }
        isLoadingStatus = false
    }

    func startBrowser(device: String) async {
        isBusy = true
        statusError = nil
        streamError = nil
        do {
            let next: BrowserUseStatus = try await LeverBridge.shared.request(
                "POST",
                path: "/api/nodes/\(device)/browser-use/start",
                body: [String: String]()
            )
            applyStatus(next)
            if selectedTabId.isEmpty, let first = next.tabs.first?.id {
                selectedTabId = first
            }
        } catch {
            statusError = error.localizedDescription
        }
        isBusy = false
    }

    func stopBrowser(device: String) async {
        isBusy = true
        statusError = nil
        do {
            let next: BrowserUseStatus = try await LeverBridge.shared.request(
                "POST",
                path: "/api/nodes/\(device)/browser-use/stop",
                body: [String: String]()
            )
            applyStatus(next)
            currentFrame = nil
            currentURL = ""
            currentTitle = ""
            selectedTabId = ""
            isConnected = false
            streamError = nil
        } catch {
            statusError = error.localizedDescription
        }
        isBusy = false
    }

    func setOwner(device: String, human: Bool) async {
        isBusy = true
        streamError = nil
        do {
            let tabId = activeTabId.isEmpty ? nil : activeTabId
            let next: BrowserUseStatus = try await LeverBridge.shared.request(
                "POST",
                path: "/api/nodes/\(device)/browser-use/control",
                body: BrowserOwnerRequest(tabId: tabId, owner: human ? "human" : "agent")
            )
            applyStatus(next)
        } catch {
            streamError = error.localizedDescription
        }
        isBusy = false
    }

    func createTab(device: String, url: String? = nil) async {
        isBusy = true
        streamError = nil
        do {
            let tab: BrowserUseTab = try await LeverBridge.shared.request(
                "POST",
                path: "/api/nodes/\(device)/browser-use/tabs",
                body: BrowserCreateTabRequest(url: url)
            )
            selectedTabId = tab.id
            currentURL = tab.url
            currentTitle = tab.title
            await refreshStatus(device: device, silent: true)
        } catch {
            streamError = error.localizedDescription
        }
        isBusy = false
    }

    func closeTab(device: String, id: String) async {
        isBusy = true
        streamError = nil
        do {
            try await LeverBridge.shared.requestVoid(
                "DELETE",
                path: "/api/nodes/\(device)/browser-use/tabs/\(id)"
            )
            if selectedTabId == id {
                selectedTabId = ""
            }
            await refreshStatus(device: device, silent: true)
        } catch {
            streamError = error.localizedDescription
        }
        isBusy = false
    }

    func connectStream(device: String, tabId: String) async {
        guard !tabId.isEmpty else {
            isConnected = false
            isConnecting = false
            return
        }
        isConnecting = true
        isConnected = false
        streamError = nil

        let req = BrowserStreamOpenRequest(
            node: device,
            tabId: tabId,
            width: viewportWidth,
            height: viewportHeight
        )
        do {
            let location: String = try await LeverBridge.shared.request(
                "POST",
                path: "/native/browser-use",
                body: req
            )
            guard let url = URL(string: location),
                  url.scheme == "ws",
                  url.host == "127.0.0.1",
                  let port = url.port else {
                throw LeverCoreError.invalidResponse
            }
            defer {
                Task {
                    try? await LeverBridge.shared.requestVoid(
                        "POST",
                        path: "/native/browser-use/close",
                        body: ["host": "127.0.0.1:\(port)"]
                    )
                }
            }
            try Task.checkCancellation()

            let ws = URLSession.shared.webSocketTask(with: url)
            let (stream, continuation) = AsyncStream<URLSessionWebSocketTask.Message>.makeStream(
                bufferingPolicy: .bufferingOldest(64)
            )
            socket = ws
            output = continuation
            ws.resume()

            let writer = Task {
                do {
                    for await frame in stream {
                        try await ws.send(frame)
                    }
                } catch {
                    ws.cancel(with: .goingAway, reason: nil)
                }
            }
            defer {
                continuation.finish()
                writer.cancel()
                ws.cancel(with: .goingAway, reason: nil)
                if socket === ws {
                    socket = nil
                    output = nil
                    isConnected = false
                    isConnecting = false
                }
            }

            isConnected = true
            isConnecting = false

            try await withTaskCancellationHandler {
                while !Task.isCancelled {
                    switch try await ws.receive() {
                    case .data(let bytes):
                        if bytes.count > 1, bytes[bytes.startIndex] == 0x01 {
                            let jpeg = bytes.subdata(in: (bytes.startIndex + 1)..<bytes.endIndex)
                            if let img = UIImage(data: jpeg) {
                                currentFrame = img
                            }
                        }
                    case .string(let text):
                        if let data = text.data(using: .utf8),
                           let msg = try? JSONDecoder().decode(BrowserStreamControlMsg.self, from: data) {
                            handleControl(msg)
                        }
                    @unknown default:
                        continue
                    }
                }
            } onCancel: {
                ws.cancel(with: .goingAway, reason: nil)
            }
        } catch {
            if !Task.isCancelled {
                isConnected = false
                isConnecting = false
                streamError = error.localizedDescription
            }
        }
    }

    func sendNavigate(_ rawURL: String) {
        let trimmed = rawURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let normalized: String
        if trimmed.hasPrefix("http://") || trimmed.hasPrefix("https://") {
            normalized = trimmed
        } else if trimmed.hasPrefix("localhost") || trimmed.hasPrefix("127.0.0.1") {
            normalized = "http://\(trimmed)"
        } else {
            normalized = "https://\(trimmed)"
        }
        currentURL = normalized
        sendJSON(["type": "navigate", "url": normalized])
    }

    func sendBack() { sendJSON(["type": "back"]) }
    func sendForward() { sendJSON(["type": "forward"]) }
    func sendReload() { sendJSON(["type": isHumanControlled ? "reload" : "refresh"]) }

    func sendResize(mobile: Bool) {
        let w = mobile ? 390 : 1280
        let h = mobile ? 844 : 800
        viewportWidth = w
        viewportHeight = h
        isMobileViewport = mobile
        sendJSON(["type": "resize", "width": w, "height": h, "mobile": mobile])
    }

    func sendTap(x: Int, y: Int, clickCount: Int = 1) {
        sendJSON(["type": "mouse", "action": "move", "x": x, "y": y])
        sendJSON(["type": "mouse", "action": "down", "x": x, "y": y, "button": "left", "clickCount": clickCount])
        sendJSON(["type": "mouse", "action": "up", "x": x, "y": y, "button": "left", "clickCount": clickCount])
    }

    func sendWheel(x: Int, y: Int, deltaX: Int, deltaY: Int) {
        sendJSON(["type": "wheel", "x": x, "y": y, "deltaX": deltaX, "deltaY": deltaY])
    }

    func sendText(_ text: String) {
        guard !text.isEmpty else { return }
        sendJSON(["type": "key", "action": "char", "text": text])
    }

    func sendKey(_ key: String, code: String, keyCode: Int, text: String = "") {
        var down: [String: Any] = [
            "type": "key",
            "action": "down",
            "key": key,
            "code": code,
            "keyCode": keyCode,
        ]
        if !text.isEmpty {
            down["text"] = text
        }
        sendJSON(down)
        sendJSON([
            "type": "key",
            "action": "up",
            "key": key,
            "code": code,
            "keyCode": keyCode,
        ])
    }

    private func applyStatus(_ next: BrowserUseStatus) {
        status = next
        if !selectedTabId.isEmpty, !next.tabs.contains(where: { $0.id == selectedTabId }) {
            selectedTabId = next.tabs.first?.id ?? ""
        } else if selectedTabId.isEmpty, let first = next.tabs.first {
            selectedTabId = first.id
        }
        if let tab = activeTab {
            if !tab.url.isEmpty { currentURL = tab.url }
            if !tab.title.isEmpty { currentTitle = tab.title }
        }
    }

    private func handleControl(_ msg: BrowserStreamControlMsg) {
        switch msg.type {
        case "ready", "location":
            if let w = msg.width, let h = msg.height, w > 0, h > 0 {
                viewportWidth = w
                viewportHeight = h
                isMobileViewport = msg.mobile ?? (w <= 600)
            }
            if let u = msg.url, !u.isEmpty {
                currentURL = u
            }
            if let t = msg.title, !t.isEmpty {
                currentTitle = t
            }
        case "error":
            if let err = msg.error, !err.isEmpty {
                streamError = err
            }
        default:
            break
        }
    }

    private func sendJSON(_ payload: [String: Any]) {
        guard isConnected,
              let data = try? JSONSerialization.data(withJSONObject: payload),
              let text = String(data: data, encoding: .utf8) else {
            return
        }
        if case .dropped = output?.yield(.string(text)) {
            socket?.cancel(with: .goingAway, reason: nil)
        }
    }
}
