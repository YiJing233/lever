import os
import SwiftUI
import Textual
import UIKit
import WebKit

// MARK: - Inline HTML Preview Model & Link Extractor

struct InlineHTMLPreviewLink: Equatable, Hashable, Sendable {
    let label: String
    let rawURL: String
    let target: ChatFileLinkTarget

    var title: String {
        let base = (target.path as NSString).lastPathComponent
        return base.isEmpty ? label : base
    }

    var hasFragment: Bool {
        !target.fragment.isEmpty
    }

    /// Stable key for matching taps inside a Markdown block to its inline preview.
    var identityKey: String {
        "\(target.path)\(target.fragment)"
    }

    /// Builds a valid URL that `ChatLinkHandlingModifier` can resolve into Workspace Files.
    var openableURL: URL? {
        let trimmed = rawURL.trimmingCharacters(in: .whitespacesAndNewlines)
        if let direct = URL(string: trimmed),
           case .file = ChatLinkResolver.classify(direct) {
            return direct
        }
        if let encoded = trimmed.addingPercentEncoding(withAllowedCharacters: .urlFragmentAllowed),
           let parsed = URL(string: encoded),
           case .file = ChatLinkResolver.classify(parsed) {
            return parsed
        }
        if target.path.hasPrefix("/") {
            return URL(fileURLWithPath: target.path)
        }
        return nil
    }
}

enum InlineHTMLLinkExtractor {
    private struct ParsedLink {
        let label: String
        let rawURL: String
        let nextIndex: Int
    }

    /// Extracts all local `.html` / `.htm` file links (excluding line references, images,
    /// and inline code spans) in appearance order.
    static func extractLinks(in source: String) -> [InlineHTMLPreviewLink] {
        guard source.range(of: ".htm", options: .caseInsensitive) != nil else {
            return []
        }
        let chars = Array(source)
        let n = chars.count
        var i = 0
        var seen = Set<String>()
        var results: [InlineHTMLPreviewLink] = []

        while i < n {
            // Skip escaped characters
            if chars[i] == "\\", i + 1 < n {
                i += 2
                continue
            }
            // Skip inline code spans (`...`)
            if chars[i] == "`" {
                var runEnd = i
                while runEnd < n && chars[runEnd] == "`" { runEnd += 1 }
                let tickCount = runEnd - i
                if let closeEnd = findClosingBackticks(chars, from: runEnd, count: tickCount) {
                    i = closeEnd
                    continue
                }
                i = runEnd
                continue
            }
            // Skip Markdown images (![alt](url))
            if chars[i] == "!", i + 1 < n, chars[i + 1] == "[" {
                if let parsed = parseMarkdownLink(chars, from: i + 1) {
                    i = parsed.nextIndex
                    continue
                }
                i += 2
                continue
            }
            if chars[i] == "[", let parsed = parseMarkdownLink(chars, from: i) {
                if let link = makeLocalHTMLLink(label: parsed.label, rawURL: parsed.rawURL),
                   seen.insert(link.identityKey).inserted {
                    results.append(link)
                }
                i = parsed.nextIndex
                continue
            }
            i += 1
        }
        return results
    }

    /// Returns the local HTML link if the entire trimmed text consists solely of a single
    /// local HTML link (optionally wrapped in emphasis/strong/strikethrough delimiters).
    static func standaloneLink(in rawText: String) -> InlineHTMLPreviewLink? {
        guard rawText.range(of: ".htm", options: .caseInsensitive) != nil else {
            return nil
        }
        var current = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !current.isEmpty else { return nil }

        // Repeatedly peel balanced inline formatting wrappers (**...**, __...__, ~~...~~, *...*, _..._).
        var changed = true
        while changed {
            changed = false
            for wrapper in ["**", "__", "~~", "*", "_"] {
                if current.count > wrapper.count * 2,
                   current.hasPrefix(wrapper),
                   current.hasSuffix(wrapper) {
                    let inner = String(current.dropFirst(wrapper.count).dropLast(wrapper.count))
                        .trimmingCharacters(in: .whitespacesAndNewlines)
                    if !inner.isEmpty {
                        current = inner
                        changed = true
                        break
                    }
                }
            }
        }

        let chars = Array(current)
        guard chars.first == "[",
              let parsed = parseMarkdownLink(chars, from: 0),
              parsed.nextIndex == chars.count else {
            return nil
        }
        return makeLocalHTMLLink(label: parsed.label, rawURL: parsed.rawURL)
    }

    /// Parses a Markdown list item prefix (`- `, `* `, `+ `, `1. `, `1) `) with leading spaces.
    static func parseListItemPrefix(_ line: String) -> (indentSpaces: Int, marker: String, content: String)? {
        let chars = Array(line)
        let n = chars.count
        var i = 0
        var spaces = 0
        while i < n && (chars[i] == " " || chars[i] == "\t") {
            spaces += chars[i] == "\t" ? 4 : 1
            i += 1
        }
        guard i < n else { return nil }

        // Unordered list marker: -, *, + followed by space/tab
        if (chars[i] == "-" || chars[i] == "*" || chars[i] == "+"),
           i + 1 < n, (chars[i + 1] == " " || chars[i + 1] == "\t") {
            var contentStart = i + 1
            while contentStart < n && (chars[contentStart] == " " || chars[contentStart] == "\t") {
                contentStart += 1
            }
            let content = String(chars[contentStart..<n])
            return (spaces, "•", content)
        }

        // Ordered list marker: digits + '.' or ')' followed by space/tab
        var digitEnd = i
        while digitEnd < n && chars[digitEnd].isASCII && chars[digitEnd].isNumber {
            digitEnd += 1
        }
        let digitCount = digitEnd - i
        if digitCount > 0, digitCount <= 9, digitEnd + 1 < n,
           (chars[digitEnd] == "." || chars[digitEnd] == ")"),
           (chars[digitEnd + 1] == " " || chars[digitEnd + 1] == "\t") {
            let marker = String(chars[i...digitEnd])
            var contentStart = digitEnd + 1
            while contentStart < n && (chars[contentStart] == " " || chars[contentStart] == "\t") {
                contentStart += 1
            }
            let content = String(chars[contentStart..<n])
            return (spaces, marker, content)
        }

        return nil
    }

    private static func makeLocalHTMLLink(label: String, rawURL: String) -> InlineHTMLPreviewLink? {
        guard case .file(let target) = ChatLinkResolver.classify(raw: rawURL),
              target.isHTML,
              target.line == nil,
              !target.isExplicitDirectory else {
            return nil
        }
        let display = cleanLabel(label)
        let fallback = (target.path as NSString).lastPathComponent
        return InlineHTMLPreviewLink(
            label: display.isEmpty ? fallback : display,
            rawURL: rawURL,
            target: target
        )
    }

    private static func cleanLabel(_ raw: String) -> String {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.count >= 2, text.hasPrefix("`"), text.hasSuffix("`") {
            text = String(text.dropFirst().dropLast())
        }
        return text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func findClosingBackticks(_ chars: [Character], from start: Int, count: Int) -> Int? {
        let n = chars.count
        var i = start
        while i < n {
            if chars[i] != "`" {
                i += 1
                continue
            }
            var end = i
            while end < n && chars[end] == "`" { end += 1 }
            if end - i == count {
                return end
            }
            i = end
        }
        return nil
    }

    private static func parseMarkdownLink(_ chars: [Character], from start: Int) -> ParsedLink? {
        let n = chars.count
        guard start < n, chars[start] == "[" else { return nil }

        var i = start + 1
        var bracketDepth = 1
        while i < n && bracketDepth > 0 {
            let ch = chars[i]
            if ch == "\\", i + 1 < n {
                i += 2
                continue
            }
            if ch == "`" {
                var runEnd = i
                while runEnd < n && chars[runEnd] == "`" { runEnd += 1 }
                if let closeEnd = findClosingBackticks(chars, from: runEnd, count: runEnd - i) {
                    i = closeEnd
                    continue
                }
                i = runEnd
                continue
            }
            if ch == "[" {
                bracketDepth += 1
            } else if ch == "]" {
                bracketDepth -= 1
                if bracketDepth == 0 { break }
            }
            i += 1
        }
        guard bracketDepth == 0, i + 1 < n, chars[i + 1] == "(" else {
            return nil
        }
        let label = String(chars[(start + 1)..<i])

        // Parse destination inside (...)
        var p = i + 2
        while p < n && (chars[p] == " " || chars[p] == "\t") { p += 1 }
        guard p < n else { return nil }

        let destination: String
        if chars[p] == "<" {
            p += 1
            let destStart = p
            while p < n && chars[p] != ">" && chars[p] != "\n" {
                if chars[p] == "\\", p + 1 < n {
                    p += 2
                    continue
                }
                p += 1
            }
            guard p < n, chars[p] == ">" else { return nil }
            destination = String(chars[destStart..<p])
            p += 1
            guard let closeParen = scanPastOptionalTitleToCloseParen(chars, from: p) else {
                return nil
            }
            return ParsedLink(label: label, rawURL: destination, nextIndex: closeParen + 1)
        } else {
            let destStart = p
            var parenDepth = 0
            while p < n {
                let ch = chars[p]
                if ch == "\\", p + 1 < n {
                    p += 2
                    continue
                }
                if ch == "(" {
                    parenDepth += 1
                    p += 1
                    continue
                }
                if ch == ")" {
                    if parenDepth == 0 { break }
                    parenDepth -= 1
                    p += 1
                    continue
                }
                if ch == " " || ch == "\t" || ch == "\n" {
                    break
                }
                p += 1
            }
            destination = String(chars[destStart..<p])
            guard !destination.isEmpty else { return nil }
            if p < n && chars[p] == ")" {
                return ParsedLink(label: label, rawURL: destination, nextIndex: p + 1)
            }
            guard let closeParen = scanPastOptionalTitleToCloseParen(chars, from: p) else {
                return nil
            }
            return ParsedLink(label: label, rawURL: destination, nextIndex: closeParen + 1)
        }
    }

    private static func scanPastOptionalTitleToCloseParen(_ chars: [Character], from start: Int) -> Int? {
        let n = chars.count
        var p = start
        while p < n && (chars[p] == " " || chars[p] == "\t") { p += 1 }
        guard p < n else { return nil }
        if chars[p] == ")" { return p }
        let quote = chars[p]
        guard quote == "\"" || quote == "'" || quote == "(" else { return nil }
        let closer: Character = quote == "(" ? ")" : quote
        p += 1
        while p < n && chars[p] != closer {
            if chars[p] == "\\", p + 1 < n {
                p += 2
                continue
            }
            p += 1
        }
        guard p < n, chars[p] == closer else { return nil }
        p += 1
        while p < n && (chars[p] == " " || chars[p] == "\t") { p += 1 }
        guard p < n, chars[p] == ")" else { return nil }
        return p
    }
}

// MARK: - Bounded In-Memory HTML Preview Cache

final class InlineHTMLPreviewCache: @unchecked Sendable {
    static let shared = InlineHTMLPreviewCache()
    private static let maxPreviewBytes = 2 * 1024 * 1024

    private struct Entry {
        let html: String
        let cost: Int
        var order: Int
    }

    private struct State {
        var entries: [String: Entry] = [:]
        var totalCost = 0
        var counter = 0
    }

    private let state = OSAllocatedUnfairLock(initialState: State())
    private let countLimit = 24
    private let costLimit = 6 * 1024 * 1024
    private var memoryObserver: NSObjectProtocol?

    private init() {
        memoryObserver = NotificationCenter.default.addObserver(
            forName: UIApplication.didReceiveMemoryWarningNotification,
            object: nil,
            queue: nil
        ) { [weak self] _ in
            self?.clear()
        }
    }

    func clear() {
        state.withLock { st in
            st.entries.removeAll(keepingCapacity: false)
            st.totalCost = 0
        }
    }

    func cached(for key: String) -> String? {
        state.withLock { st in
            guard var entry = st.entries[key] else { return nil }
            st.counter += 1
            entry.order = st.counter
            st.entries[key] = entry
            return entry.html
        }
    }

    private func store(_ html: String, for key: String) {
        let cost = max(64, html.utf8.count)
        state.withLock { st in
            if let existing = st.entries[key] {
                st.totalCost -= existing.cost
            }
            st.counter += 1
            st.entries[key] = Entry(html: html, cost: cost, order: st.counter)
            st.totalCost += cost
            while st.entries.count > countLimit || (st.totalCost > costLimit && st.entries.count > 1) {
                guard let victim = st.entries.min(by: { $0.value.order < $1.value.order })?.key,
                      let removed = st.entries.removeValue(forKey: victim) else {
                    break
                }
                st.totalCost -= removed.cost
            }
        }
    }

    func cacheKey(device: String, runId: String?, path: String) -> String {
        "\(device)|\(runId ?? "")|\(path)"
    }

    func fetch(
        media: MarkdownMediaLoader,
        target: ChatFileLinkTarget,
        forceReload: Bool
    ) async throws -> String {
        guard media.canAccessWorkspace, let device = media.device, !device.isEmpty else {
            throw NSError(
                domain: "LeverHTMLPreview",
                code: 1,
                userInfo: [NSLocalizedDescriptionKey: "当前设备离线或未开启工作区读取权限"]
            )
        }
        let key = cacheKey(device: device, runId: media.runId, path: target.path)
        if !forceReload, let hit = cached(for: key) {
            return hit
        }

        var lastError: Error?

        // 1. Prefer run-scoped HTML preview endpoint (resolves relative & workspace paths on Desktop).
        if let runId = media.runId, !runId.isEmpty {
            let previewPath = WorkspaceAPI.runPreviewBinaryPath(
                device: device,
                runId: runId,
                kind: "html",
                path: target.path
            )
            if !previewPath.isEmpty {
                do {
                    let (data, _) = try await LeverBridge.shared.fetchBinaryWithContentType(previewPath)
                    let html = try decodeHTML(data)
                    store(html, for: key)
                    return html
                } catch {
                    lastError = error
                }
            }
        }

        // 2. Fallback to direct workspace file fetch (handles cases without runId or stale roots).
        if let agentId = media.agentId, !agentId.isEmpty {
            var resolved = ChatLinkResolver.resolveWorkspaceTarget(
                target,
                roots: media.roots,
                primaryRootId: media.primaryRootId
            )
            if resolved == nil,
               let fetched = try? await WorkspaceAPI.fetchRoots(device: device, agent: agentId) {
                resolved = ChatLinkResolver.resolveWorkspaceTarget(
                    target,
                    roots: fetched.roots,
                    primaryRootId: fetched.primaryRootId
                )
            }
            if let resolved, !resolved.isDirectory {
                let rawPath = WorkspaceAPI.rawFileBinaryPath(
                    device: device,
                    agent: agentId,
                    rootId: resolved.root.id,
                    path: resolved.path
                )
                let (data, _) = try await LeverBridge.shared.fetchBinaryWithContentType(rawPath)
                let html = try decodeHTML(data)
                store(html, for: key)
                return html
            }
        }

        throw lastError ?? NSError(
            domain: "LeverHTMLPreview",
            code: 404,
            userInfo: [NSLocalizedDescriptionKey: "HTML 文件不存在或不在当前工作区范围内"]
        )
    }

    private func decodeHTML(_ data: Data) throws -> String {
        guard data.count <= Self.maxPreviewBytes else {
            throw NSError(
                domain: "LeverHTMLPreview",
                code: 413,
                userInfo: [NSLocalizedDescriptionKey: "HTML 文件超过 2 MB，请在文件中查看"]
            )
        }
        return String(data: data, encoding: .utf8) ?? String(decoding: data, as: UTF8.self)
    }
}

// MARK: - Sandboxed Interactive HTML WebView (Aligned with Desktop CSP)

struct SandboxedInteractiveHTMLWebView: UIViewRepresentable {
    let html: String
    let isDark: Bool
    var reloadToken: Int = 0
    var isFullScreen: Bool = false
    let onOpenWebURL: ((URL) -> Void)?

    private static let headOpenRegex = try! NSRegularExpression(
        pattern: #"<head\b[^>]*>"#,
        options: [.caseInsensitive]
    )
    private static let htmlOpenRegex = try! NSRegularExpression(
        pattern: #"<html\b[^>]*>"#,
        options: [.caseInsensitive]
    )

    // Match Desktop's local HTML preview CSP (internal/httpapi/html_preview.go):
    // self-contained inline scripts/styles/data-URIs allowed; zero network, forms, or frames.
    private static let cspMeta =
        "<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'\">"
    private static let viewportMeta =
        "<meta name=\"viewport\" content=\"width=device-width, initial-scale=1, viewport-fit=cover\">"

    func makeCoordinator() -> Coordinator {
        Coordinator(onOpenWebURL: onOpenWebURL)
    }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.defaultWebpagePreferences.allowsContentJavaScript = true
        config.websiteDataStore = .nonPersistent()
        config.allowsInlineMediaPlayback = true

        let web = WKWebView(frame: .zero, configuration: config)
        web.navigationDelegate = context.coordinator
        web.uiDelegate = context.coordinator
        web.isOpaque = false
        web.overrideUserInterfaceStyle = isDark ? .dark : .light
        web.backgroundColor = .systemBackground
        web.scrollView.backgroundColor = .systemBackground
        web.scrollView.bounces = isFullScreen
        web.scrollView.minimumZoomScale = 0.5
        web.scrollView.maximumZoomScale = 5.0

        context.coordinator.lastHTML = html
        context.coordinator.lastReloadToken = reloadToken
        web.loadHTMLString(Self.prepareHTML(html), baseURL: nil)
        return web
    }

    func updateUIView(_ uiView: WKWebView, context: Context) {
        context.coordinator.onOpenWebURL = onOpenWebURL
        uiView.overrideUserInterfaceStyle = isDark ? .dark : .light
        uiView.scrollView.bounces = isFullScreen
        if context.coordinator.lastHTML != html || context.coordinator.lastReloadToken != reloadToken {
            context.coordinator.lastHTML = html
            context.coordinator.lastReloadToken = reloadToken
            uiView.loadHTMLString(Self.prepareHTML(html), baseURL: nil)
        }
    }

    static func dismantleUIView(_ uiView: WKWebView, coordinator: Coordinator) {
        uiView.stopLoading()
        uiView.navigationDelegate = nil
        uiView.uiDelegate = nil
    }

    static func prepareHTML(_ raw: String) -> String {
        let lower = raw.lowercased()
        let needsViewport = !lower.contains("name=\"viewport\"") && !lower.contains("name='viewport'")
        let injected = needsViewport ? "\(cspMeta)\(viewportMeta)" : cspMeta
        let nsRaw = raw as NSString
        let fullRange = NSRange(location: 0, length: nsRaw.length)

        if let headMatch = headOpenRegex.firstMatch(in: raw, range: fullRange) {
            let insertLoc = headMatch.range.location + headMatch.range.length
            let prefix = nsRaw.substring(to: insertLoc)
            let suffix = nsRaw.substring(from: insertLoc)
            return "\(prefix)\(injected)\(suffix)"
        }
        if let htmlMatch = htmlOpenRegex.firstMatch(in: raw, range: fullRange) {
            let insertLoc = htmlMatch.range.location + htmlMatch.range.length
            let prefix = nsRaw.substring(to: insertLoc)
            let suffix = nsRaw.substring(from: insertLoc)
            return "\(prefix)<head><meta charset=\"utf-8\">\(injected)</head>\(suffix)"
        }
        return "<!doctype html><html><head><meta charset=\"utf-8\">\(injected)</head><body>\(raw)</body></html>"
    }

    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate {
        var onOpenWebURL: ((URL) -> Void)?
        var lastHTML: String = ""
        var lastReloadToken: Int = 0

        init(onOpenWebURL: ((URL) -> Void)?) {
            self.onOpenWebURL = onOpenWebURL
        }

        func webView(
            _ webView: WKWebView,
            decidePolicyFor navigationAction: WKNavigationAction,
            decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void
        ) {
            guard let url = navigationAction.request.url else {
                decisionHandler(.cancel)
                return
            }
            let scheme = url.scheme?.lowercased() ?? ""
            if scheme == "about" {
                decisionHandler(.allow)
                return
            }
            if navigationAction.navigationType == .linkActivated {
                if scheme == "https" || scheme == "http" {
                    onOpenWebURL?(url)
                    decisionHandler(.cancel)
                    return
                }
                if scheme == "mailto" || scheme == "tel" {
                    UIApplication.shared.open(url)
                    decisionHandler(.cancel)
                    return
                }
            }
            decisionHandler(.cancel)
        }

        func webView(
            _ webView: WKWebView,
            createWebViewWith configuration: WKWebViewConfiguration,
            for navigationAction: WKNavigationAction,
            windowFeatures: WKWindowFeatures
        ) -> WKWebView? {
            if let url = navigationAction.request.url,
               let scheme = url.scheme?.lowercased(),
               scheme == "https" || scheme == "http" {
                onOpenWebURL?(url)
            }
            return nil
        }
    }
}

// MARK: - Inline HTML Standalone Segment View

struct InlineHTMLStandaloneView: View {
    let link: InlineHTMLPreviewLink
    let listPrefix: String?
    let indentLevel: Int
    let isUserBubble: Bool
    let isStreaming: Bool

    @Environment(\.leverMarkdownMedia) private var media
    @Environment(\.openURL) private var openURL
    @State private var userSelection: Bool?
    @State private var showFullScreen = false

    private var defaultExpanded: Bool {
        !isStreaming && !link.hasFragment && media.canAccessWorkspace
    }

    private var isExpanded: Bool {
        userSelection ?? defaultExpanded
    }

    var body: some View {
        Group {
            if isExpanded {
                HStack(alignment: .top, spacing: 6) {
                    if let listPrefix {
                        Text(listPrefix)
                            .font(.system(size: 15))
                            .foregroundStyle(isUserBubble ? LeverTheme.userBubbleInk : LeverTheme.inkSecondary)
                            .padding(.top, 8)
                    }
                    InlineHTMLPreviewCard(
                        link: link,
                        isUserBubble: isUserBubble,
                        onCollapse: {
                            Haptics.light()
                            withAnimation(.easeOut(duration: 0.18)) {
                                userSelection = false
                            }
                        },
                        onOpenInFiles: openInFiles
                    )
                }
            } else {
                collapsedLinkRow
            }
        }
        .padding(.leading, CGFloat(indentLevel) * 16)
        .fullScreenCover(isPresented: $showFullScreen) {
            FullScreenHTMLPreviewSheet(
                link: link,
                initialHTML: nil,
                onOpenInFiles: openInFiles
            )
        }
    }

    private var collapsedLinkRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            if let listPrefix {
                Text(listPrefix)
                    .font(.system(size: 15))
                    .foregroundStyle(isUserBubble ? LeverTheme.userBubbleInk : LeverTheme.inkSecondary)
            }
            Button {
                Haptics.light()
                if media.canAccessWorkspace {
                    withAnimation(.easeOut(duration: 0.18)) {
                        userSelection = true
                    }
                } else {
                    openInFiles()
                }
            } label: {
                Text(link.label)
                    .font(.system(size: 15))
                    .underline()
                    .foregroundStyle(isUserBubble ? LeverTheme.userBubbleLink : LeverTheme.syncBlue)
                    .multilineTextAlignment(.leading)
            }
            .buttonStyle(.plain)
            .contextMenu {
                if media.canAccessWorkspace {
                    Button {
                        withAnimation(.easeOut(duration: 0.18)) {
                            userSelection = true
                        }
                    } label: {
                        Label("在聊天中预览", systemImage: "eye")
                    }
                    Button {
                        showFullScreen = true
                    } label: {
                        Label("快速预览", systemImage: "arrow.up.left.and.arrow.down.right")
                    }
                }
                Button {
                    openInFiles()
                } label: {
                    Label("在文件中打开", systemImage: "doc.text")
                }
                Button {
                    UIPasteboard.general.string = link.target.rawDisplayPath
                    Haptics.light()
                } label: {
                    Label("复制路径", systemImage: "doc.on.doc")
                }
            }
        }
    }

    private func openInFiles() {
        if let url = link.openableURL {
            openURL(url)
        }
    }
}

// MARK: - Inline HTML Block Segment View (Prose / List / Heading / Quote / Table + Preview)

struct InlineHTMLBlockView: View {
    let markdown: String
    let links: [InlineHTMLPreviewLink]
    let indentLevel: Int
    let foreground: Color
    let isUserBubble: Bool
    let isStreaming: Bool

    @Environment(\.leverMarkdownMedia) private var media
    @Environment(\.openURL) private var parentOpenURL
    @State private var selectedLink: InlineHTMLPreviewLink?
    @State private var hasUserToggled = false

    private var defaultLink: InlineHTMLPreviewLink? {
        guard !isStreaming && media.canAccessWorkspace else { return nil }
        return links.first(where: { !$0.hasFragment })
    }

    private var activeLink: InlineHTMLPreviewLink? {
        hasUserToggled ? selectedLink : defaultLink
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            LeverMarkdown(text: markdown, streaming: isStreaming, isUserBubble: isUserBubble)
                .font(.system(size: 15))
                .foregroundStyle(foreground)
                .textual.structuredTextStyle(LeverStructuredTextStyle(isUserBubble: isUserBubble))
                .environment(\.openURL, OpenURLAction { url in
                    handleBlockURL(url)
                })

            if let active = activeLink {
                InlineHTMLPreviewCard(
                    link: active,
                    isUserBubble: isUserBubble,
                    onCollapse: {
                        Haptics.light()
                        withAnimation(.easeOut(duration: 0.18)) {
                            hasUserToggled = true
                            selectedLink = nil
                        }
                    },
                    onOpenInFiles: {
                        if let url = active.openableURL {
                            parentOpenURL(url)
                        }
                    }
                )
            }
        }
        .padding(.leading, CGFloat(indentLevel) * 16)
    }

    private func handleBlockURL(_ url: URL) -> OpenURLAction.Result {
        if media.canAccessWorkspace,
           case .file(let target) = ChatLinkResolver.classify(url),
           target.isHTML,
           target.line == nil,
           !target.isExplicitDirectory {
            let key = "\(target.path)\(target.fragment)"
            let matched = links.first(where: { $0.identityKey == key })
                ?? links.first(where: { $0.target.path == target.path })
                ?? InlineHTMLPreviewLink(
                    label: (target.path as NSString).lastPathComponent,
                    rawURL: url.absoluteString,
                    target: target
                )
            Haptics.light()
            withAnimation(.easeOut(duration: 0.18)) {
                let closing = activeLink?.identityKey == matched.identityKey
                hasUserToggled = true
                selectedLink = closing ? nil : matched
            }
            return .handled
        }
        parentOpenURL(url)
        return .handled
    }
}

// MARK: - Inline HTML Preview Card

struct InlineHTMLPreviewCard: View {
    let link: InlineHTMLPreviewLink
    let isUserBubble: Bool
    let onCollapse: () -> Void
    let onOpenInFiles: () -> Void

    @Environment(\.leverMarkdownMedia) private var media
    @Environment(\.colorScheme) private var colorScheme
    @State private var html: String?
    @State private var errorMessage: String?
    @State private var reloadToken = 0
    @State private var forceReloadNext = false
    @State private var showFullScreen = false
    @State private var copiedPath = false
    @State private var presentedWebURL: PresentedWebURL?

    private var loadTaskID: String {
        "\(media.device ?? "")|\(media.runId ?? "")|\(link.target.path)|\(reloadToken)"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            headerBar

            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)

            previewBody
                .frame(maxWidth: .infinity)
                .frame(height: 340)
        }
        .background(isUserBubble ? LeverTheme.surfaceElevated : LeverTheme.surface)
        .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 11, style: .continuous)
                .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
        )
        .task(id: loadTaskID) {
            await loadHTML()
        }
        .fullScreenCover(isPresented: $showFullScreen) {
            FullScreenHTMLPreviewSheet(
                link: link,
                initialHTML: html,
                onOpenInFiles: onOpenInFiles
            )
        }
        .inAppWebSheet(url: $presentedWebURL)
    }

    private var headerBar: some View {
        HStack(spacing: 2) {
            Text(link.title)
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(LeverTheme.inkPrimary)
                .lineLimit(1)
                .truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)

            toolbarIconButton(systemName: "arrow.clockwise", label: "刷新") {
                Haptics.light()
                forceReloadNext = true
                reloadToken += 1
            }

            toolbarIconButton(systemName: "arrow.up.left.and.arrow.down.right", label: "快速预览") {
                Haptics.light()
                showFullScreen = true
            }

            Menu {
                Button {
                    Haptics.light()
                    onOpenInFiles()
                } label: {
                    Label("在文件中打开", systemImage: "doc.text")
                }
                Button {
                    UIPasteboard.general.string = link.target.rawDisplayPath
                    Haptics.light()
                    copiedPath = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                        copiedPath = false
                    }
                } label: {
                    Label(copiedPath ? "已复制路径" : "复制路径", systemImage: copiedPath ? "checkmark" : "doc.on.doc")
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .frame(width: 28, height: 28)
                    .contentShape(Rectangle())
            }
            .accessibilityLabel("HTML 预览选项")

            toolbarIconButton(systemName: "chevron.up", label: "收起预览", action: onCollapse)
        }
        .padding(.leading, 12)
        .padding(.trailing, 6)
        .padding(.vertical, 5)
        .background(isUserBubble ? LeverTheme.surface : LeverTheme.surfaceElevated.opacity(0.65))
    }

    @ViewBuilder
    private var previewBody: some View {
        if let html {
            SandboxedInteractiveHTMLWebView(
                html: html,
                isDark: colorScheme == .dark,
                reloadToken: reloadToken,
                isFullScreen: false,
                onOpenWebURL: { url in
                    if let web = PresentedWebURL(url: url) {
                        Haptics.light()
                        presentedWebURL = web
                    }
                }
            )
        } else if let errorMessage {
            VStack(spacing: 10) {
                Image(systemName: "doc.text.magnifyingglass")
                    .font(.system(size: 22))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Text(errorMessage)
                    .font(.system(size: 12.5))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 16)
                Button {
                    Haptics.light()
                    forceReloadNext = true
                    reloadToken += 1
                } label: {
                    Text("重试")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 6)
                        .background(LeverTheme.surfacePill, in: Capsule())
                }
                .buttonStyle(.plain)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(LeverTheme.surfaceInset)
        } else {
            VStack(spacing: 8) {
                ProgressView()
                    .scaleEffect(0.85)
                    .tint(LeverTheme.inkSecondary)
                Text("正在加载预览…")
                    .font(.system(size: 12))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(LeverTheme.surfaceInset)
        }
    }

    private func toolbarIconButton(
        systemName: String,
        label: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Image(systemName: systemName)
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(LeverTheme.inkSecondary)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }

    private func loadHTML() async {
        let shouldForce = forceReloadNext
        forceReloadNext = false
        if !shouldForce,
           let device = media.device,
           let cached = InlineHTMLPreviewCache.shared.cached(
               for: InlineHTMLPreviewCache.shared.cacheKey(device: device, runId: media.runId, path: link.target.path)
           ) {
            html = cached
            errorMessage = nil
            return
        }
        errorMessage = nil
        do {
            let fetched = try await InlineHTMLPreviewCache.shared.fetch(
                media: media,
                target: link.target,
                forceReload: shouldForce
            )
            guard !Task.isCancelled else { return }
            html = fetched
            errorMessage = nil
        } catch {
            guard !Task.isCancelled else { return }
            if html == nil {
                errorMessage = error.localizedDescription
            }
        }
    }
}

// MARK: - Full-Screen Interactive HTML Preview Sheet

private struct FullScreenHTMLPreviewSheet: View {
    let link: InlineHTMLPreviewLink
    let initialHTML: String?
    let onOpenInFiles: () -> Void

    @Environment(\.dismiss) private var dismiss
    @Environment(\.leverMarkdownMedia) private var media
    @Environment(\.colorScheme) private var colorScheme
    @State private var html: String?
    @State private var errorMessage: String?
    @State private var reloadToken = 0
    @State private var forceReloadNext = false
    @State private var presentedWebURL: PresentedWebURL?

    var body: some View {
        NavigationStack {
            Group {
                if let html {
                    SandboxedInteractiveHTMLWebView(
                        html: html,
                        isDark: colorScheme == .dark,
                        reloadToken: reloadToken,
                        isFullScreen: true,
                        onOpenWebURL: { url in
                            if let web = PresentedWebURL(url: url) {
                                Haptics.light()
                                presentedWebURL = web
                            }
                        }
                    )
                    .ignoresSafeArea(.container, edges: .bottom)
                } else if let errorMessage {
                    VStack(spacing: 12) {
                        Text(errorMessage)
                            .font(.system(size: 13.5))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal, 24)
                        Button("重试") {
                            forceReloadNext = true
                            reloadToken += 1
                        }
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(LeverTheme.canvas)
                } else {
                    ProgressView("正在加载预览…")
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(LeverTheme.canvas)
                }
            }
            .navigationTitle(link.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
                ToolbarItemGroup(placement: .primaryAction) {
                    Button {
                        Haptics.light()
                        forceReloadNext = true
                        reloadToken += 1
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .accessibilityLabel("刷新")

                    Menu {
                        Button {
                            dismiss()
                            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                                onOpenInFiles()
                            }
                        } label: {
                            Label("在文件中打开", systemImage: "doc.text")
                        }
                        Button {
                            UIPasteboard.general.string = link.target.rawDisplayPath
                            Haptics.light()
                        } label: {
                            Label("复制路径", systemImage: "doc.on.doc")
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .accessibilityLabel("更多操作")
                }
            }
        }
        .inAppWebSheet(url: $presentedWebURL)
        .onAppear {
            if html == nil, let initialHTML {
                html = initialHTML
            }
        }
        .task(id: reloadToken) {
            if html != nil && !forceReloadNext { return }
            let shouldForce = forceReloadNext
            forceReloadNext = false
            errorMessage = nil
            do {
                let fetched = try await InlineHTMLPreviewCache.shared.fetch(
                    media: media,
                    target: link.target,
                    forceReload: shouldForce
                )
                guard !Task.isCancelled else { return }
                html = fetched
            } catch {
                guard !Task.isCancelled else { return }
                if html == nil {
                    errorMessage = error.localizedDescription
                }
            }
        }
    }
}
