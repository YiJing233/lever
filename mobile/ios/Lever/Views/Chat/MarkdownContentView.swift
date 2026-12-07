import os
import SwiftUI
import Textual
import UIKit

/// Bounded thread-safe LRU storage (protected externally by `OSAllocatedUnfairLock`).
/// Unlike `NSCache`, this retains warm entries across brief app backgrounding while still
/// enforcing strict entry & cost bounds and releasing everything on OS memory warnings.
private final class BoundedLRUCache<Value> {
    private final class Node {
        let key: String
        var value: Value
        var cost: Int
        weak var prev: Node?
        var next: Node?

        init(key: String, value: Value, cost: Int) {
            self.key = key
            self.value = value
            self.cost = cost
        }
    }

    private let countLimit: Int
    private let totalCostLimit: Int
    private var map: [String: Node] = [:]
    private var head: Node?
    private var tail: Node?
    private var totalCost: Int = 0

    init(countLimit: Int, totalCostLimit: Int) {
        self.countLimit = max(1, countLimit)
        self.totalCostLimit = max(1024, totalCostLimit)
    }

    func contains(_ key: String) -> Bool {
        map[key] != nil
    }

    func get(_ key: String) -> Value? {
        guard let node = map[key] else { return nil }
        moveToHead(node)
        return node.value
    }

    func set(_ key: String, value: Value, cost: Int) {
        let clampedCost = max(64, cost)
        if let existing = map[key] {
            existing.value = value
            totalCost += clampedCost - existing.cost
            existing.cost = clampedCost
            moveToHead(existing)
        } else {
            let node = Node(key: key, value: value, cost: clampedCost)
            map[key] = node
            totalCost += clampedCost
            insertAtHead(node)
        }
        evictIfNeeded()
    }

    func removeAll() {
        map.removeAll(keepingCapacity: true)
        head = nil
        tail = nil
        totalCost = 0
    }

    private func insertAtHead(_ node: Node) {
        node.prev = nil
        node.next = head
        head?.prev = node
        head = node
        if tail == nil {
            tail = node
        }
    }

    private func moveToHead(_ node: Node) {
        guard head !== node else { return }
        let prev = node.prev
        let next = node.next
        prev?.next = next
        next?.prev = prev
        if tail === node {
            tail = prev
        }
        node.prev = nil
        node.next = head
        head?.prev = node
        head = node
    }

    private func evictIfNeeded() {
        while map.count > countLimit || (totalCost > totalCostLimit && map.count > 1) {
            guard let victim = tail else { break }
            map.removeValue(forKey: victim.key)
            totalCost -= victim.cost
            let prev = victim.prev
            prev?.next = nil
            victim.prev = nil
            victim.next = nil
            tail = prev
            if tail == nil {
                head = nil
            }
        }
    }
}

/// Pre-split synchronous Markdown AST for Frame-0 layout without Textual's multi-frame
/// `@State` + `.onChange(initial: true)` empty-height waterfall (`StructuredText` -> `WithInlineStyle` -> `TextFragment`).
indirect enum DirectMarkdownNode: Sendable, Equatable {
    case paragraph(assistant: AttributedString, user: AttributedString)
    case heading(level: Int, assistant: AttributedString, user: AttributedString)
    case codeBlock(language: String, code: String)
    case blockQuote([DirectMarkdownNode])
    case unorderedList(depth: Int, items: [[DirectMarkdownNode]])
    case orderedList(items: [OrderedItem])
    case thematicBreak

    struct OrderedItem: Sendable, Equatable {
        let ordinal: Int
        let blocks: [DirectMarkdownNode]
    }
}

/// Textual calls its parser during SwiftUI updates. Give it the result of a
/// background parse; when `directBlocks` is available (no GFM tables, math, or inline images),
/// `LeverMarkdown` renders pure SwiftUI `Text` blocks synchronously on Frame 0.
struct PreparedMarkdown: MarkupParser, Sendable {
    let source: String
    let value: AttributedString
    let directBlocks: [DirectMarkdownNode]?
    let hasUserVariant: Bool

    nonisolated init(
        source: String,
        value: AttributedString,
        directBlocks: [DirectMarkdownNode]? = nil,
        hasUserVariant: Bool = true
    ) {
        self.source = source
        self.value = value
        self.directBlocks = directBlocks
        self.hasUserVariant = hasUserVariant
    }

    func attributedString(for input: String) throws -> AttributedString { value }
}

private enum MarkdownFastHash {
    static func fnv1a64(_ text: String) -> UInt64 {
        var hash: UInt64 = 14_695_981_039_346_656_037
        for b in text.utf8 {
            hash ^= UInt64(b)
            hash &*= 1_099_511_628_211
        }
        return hash
    }
}

private final class MarkdownHeightCache: @unchecked Sendable {
    static let shared = MarkdownHeightCache()
    private let cache = OSAllocatedUnfairLock(initialState: BoundedLRUCache<CGFloat>(countLimit: 512, totalCostLimit: 64 * 1024))

    private func makeKey(text: String, isUserBubble: Bool, widthBucket: Int) -> String {
        "\(isUserBubble ? 1 : 0)|\(widthBucket)|\(text.utf8.count)|\(MarkdownFastHash.fnv1a64(text))"
    }

    func height(for text: String, isUserBubble: Bool, width: CGFloat) -> CGFloat? {
        let bucket = Int((width / 4).rounded()) * 4
        guard bucket > 0 else { return nil }
        return cache.withLock { $0.get(makeKey(text: text, isUserBubble: isUserBubble, widthBucket: bucket)) }
    }

    func record(_ height: CGFloat, for text: String, isUserBubble: Bool, width: CGFloat) {
        let bucket = Int((width / 4).rounded()) * 4
        guard bucket > 0, height > 4 else { return }
        cache.withLock { $0.set(makeKey(text: text, isUserBubble: isUserBubble, widthBucket: bucket), value: height, cost: 64) }
    }

    func clear() {
        cache.withLock { $0.removeAll() }
    }
}

final class CachedMarkdownParser: @unchecked Sendable {
    static let shared = CachedMarkdownParser()

    private struct State {
        var finalCache = BoundedLRUCache<PreparedMarkdown>(countLimit: 900, totalCostLimit: 24 * 1024 * 1024)
        var streamingCache = BoundedLRUCache<PreparedMarkdown>(countLimit: 24, totalCostLimit: 4 * 1024 * 1024)
        var inFlightFinal: [String: Task<PreparedMarkdown, Error>] = [:]
        var inFlightStreaming: [String: Task<PreparedMarkdown, Error>] = [:]
        var mathFormulaCache = BoundedLRUCache<AttributedString>(countLimit: 256, totalCostLimit: 2 * 1024 * 1024)
    }

    private let state = OSAllocatedUnfairLock(initialState: State())
    private var memoryWarningObserver: NSObjectProtocol?

    private init() {
        memoryWarningObserver = NotificationCenter.default.addObserver(
            forName: UIApplication.didReceiveMemoryWarningNotification,
            object: nil,
            queue: nil
        ) { [weak self] _ in
            self?.clearCaches()
        }
    }

    func cached(_ input: String, forUserBubble: Bool = false) -> PreparedMarkdown? {
        state.withLock { st in
            if let hit = st.finalCache.get(input), (!forUserBubble || hit.hasUserVariant) {
                return hit
            }
            if let streamHit = st.streamingCache.get(input),
               streamHit.source == input,
               (!forUserBubble || streamHit.hasUserVariant) {
                if streamHit.hasUserVariant {
                    st.finalCache.set(input, value: streamHit, cost: max(256, input.utf8.count * 6))
                }
                return streamHit
            }
            return nil
        }
    }

    func cachedStreaming(for rawText: String) -> PreparedMarkdown? {
        state.withLock { st in
            st.streamingCache.get(rawText) ?? st.finalCache.get(rawText)
        }
    }

    func clearCaches() {
        state.withLock { st in
            st.finalCache.removeAll()
            st.streamingCache.removeAll()
            st.mathFormulaCache.removeAll()
        }
        MarkdownHeightCache.shared.clear()
        MarkdownSegmentSplitter.clearCache()
    }

    func clearAll() {
        let tasksToCancel: ([Task<PreparedMarkdown, Error>], [Task<PreparedMarkdown, Error>]) = state.withLock { st in
            let finalTasks = Array(st.inFlightFinal.values)
            let streamTasks = Array(st.inFlightStreaming.values)
            st.inFlightFinal.removeAll()
            st.inFlightStreaming.removeAll()
            st.finalCache.removeAll()
            st.streamingCache.removeAll()
            st.mathFormulaCache.removeAll()
            return (finalTasks, streamTasks)
        }
        for t in tasksToCancel.0 { t.cancel() }
        for t in tasksToCancel.1 { t.cancel() }
        MarkdownHeightCache.shared.clear()
        MarkdownSegmentSplitter.clearCache()
    }

    /// Parses a single streaming snapshot directly inside the caller's task so cancellation
    /// stops work immediately (used by `StreamingMarkdownCoordinator`'s single-flight loop).
    func parseStreamingDirect(_ rawText: String, includeUserVariant: Bool = false) async throws -> PreparedMarkdown {
        if let hit = cachedStreaming(for: rawText) {
            return hit
        }
        try Task.checkCancellation()
        let source = StreamingMarkdownNormalizer.normalize(rawText)
        try Task.checkCancellation()
        let prepared = try await Self.parsePreparedUncached(
            source: source,
            rawInput: source,
            includeUserVariant: includeUserVariant
        )
        try Task.checkCancellation()
        state.withLock { st in
            let estCost = max(256, source.utf8.count * (includeUserVariant ? 6 : 4))
            st.streamingCache.set(rawText, value: prepared, cost: estCost)
        }
        return prepared
    }

    func prepareFinal(_ input: String, cacheFinal: Bool, priority: TaskPriority = .userInitiated) async throws -> PreparedMarkdown {
        guard cacheFinal else {
            return try await Self.parsePreparedUncached(source: input, rawInput: input)
        }
        enum Lookup {
            case hit(PreparedMarkdown)
            case task(Task<PreparedMarkdown, Error>)
        }
        let lookup: Lookup = state.withLock { st in
            if let hit = st.finalCache.get(input) {
                return .hit(hit)
            }
            if let existing = st.inFlightFinal[input] {
                return .task(existing)
            }
            let created = Task.detached(priority: priority) { [weak self] () throws -> PreparedMarkdown in
                do {
                    let prepared = try await Self.parsePreparedUncached(source: input, rawInput: input, includeUserVariant: true)
                    self?.state.withLock { st in
                        st.finalCache.set(input, value: prepared, cost: max(256, input.utf8.count * 6))
                        st.inFlightFinal.removeValue(forKey: input)
                    }
                    return prepared
                } catch {
                    self?.state.withLock { st in
                        _ = st.inFlightFinal.removeValue(forKey: input)
                    }
                    throw error
                }
            }
            st.inFlightFinal[input] = created
            return .task(created)
        }
        switch lookup {
        case .hit(let value):
            return value
        case .task(let task):
            return try await Self.awaitWithCallerCancellation(task)
        }
    }

    func prepare(_ rawText: String, streaming: Bool, priority: TaskPriority = .userInitiated) async throws -> PreparedMarkdown {
        if !streaming {
            return try await prepareFinal(rawText, cacheFinal: true, priority: priority)
        }
        return try await parseStreamingDirect(rawText, includeUserVariant: false)
    }

    /// Parses uncached markdown chunks in bounded parallel off the main thread.
    /// When `timeout` is provided, returns once either all chunks finish or the budget elapses
    /// (allowing any remaining giant documents to finish warming in the background).
    func prewarmNow(
        final: [String],
        streaming: [String] = [],
        maxConcurrent: Int = 4,
        priority: TaskPriority = .userInitiated,
        timeout: Duration? = nil
    ) async {
        let missing = filterUncached(final: final, streaming: streaming)
        guard !missing.isEmpty else { return }

        let worker = Task.detached(priority: priority) { [weak self] in
            guard let self else { return }
            await self.runPrewarmPool(missing, maxConcurrent: maxConcurrent, priority: priority, stopOnCancel: false)
        }
        await Self.wait(for: worker, timeout: timeout)
    }

    func prewarmBackground(
        final: [String],
        streaming: [String] = [],
        maxConcurrent: Int = 2
    ) {
        let missing = filterUncached(final: final, streaming: streaming)
        guard !missing.isEmpty else { return }

        Task.detached(priority: .utility) { [weak self] in
            guard let self else { return }
            await self.runPrewarmPool(missing, maxConcurrent: maxConcurrent, priority: .utility, stopOnCancel: true)
        }
    }

    func prewarm(_ inputs: [String]) {
        let cleaned = inputs
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        prewarmBackground(final: cleaned)
    }

    private func filterUncached(final: [String], streaming: [String]) -> [(text: String, streaming: Bool)] {
        state.withLock { st in
            var result: [(text: String, streaming: Bool)] = []
            result.reserveCapacity(streaming.count + final.count)
            var seenStream = Set<String>()
            for raw in streaming where !raw.isEmpty {
                if seenStream.insert(raw).inserted, !st.streamingCache.contains(raw) {
                    result.append((raw, true))
                }
            }
            var seenFinal = Set<String>()
            for raw in final where !raw.isEmpty {
                if seenFinal.insert(raw).inserted, !st.finalCache.contains(raw) {
                    result.append((raw, false))
                }
            }
            return result
        }
    }

    private func runPrewarmPool(
        _ work: [(text: String, streaming: Bool)],
        maxConcurrent: Int,
        priority: TaskPriority,
        stopOnCancel: Bool
    ) async {
        guard !work.isEmpty else { return }
        let limit = max(1, min(maxConcurrent, work.count))
        await withTaskGroup(of: Void.self) { group in
            var nextIndex = 0
            for _ in 0..<limit {
                let item = work[nextIndex]
                nextIndex += 1
                group.addTask(priority: priority) {
                    _ = try? await self.prepare(item.text, streaming: item.streaming, priority: priority)
                }
            }
            while await group.next() != nil {
                if stopOnCancel && Task.isCancelled { break }
                if nextIndex < work.count {
                    let item = work[nextIndex]
                    nextIndex += 1
                    group.addTask(priority: priority) {
                        _ = try? await self.prepare(item.text, streaming: item.streaming, priority: priority)
                    }
                }
            }
        }
    }

    private static func parsePreparedUncached(
        source: String,
        rawInput: String,
        includeUserVariant: Bool = true
    ) async throws -> PreparedMarkdown {
        try Task.checkCancellation()
        let base = try AttributedString(markdown: rawInput, including: \.textual)
        let (parsed, hasMath): (AttributedString, Bool)
        if mayContainMath(rawInput) {
            (parsed, hasMath) = try await expandMath(in: base)
        } else {
            parsed = base
            hasMath = false
        }
        try Task.checkCancellation()
        let directBlocks = hasMath ? nil : DirectMarkdownBuilder.extract(from: parsed, includeUserVariant: includeUserVariant)
        return PreparedMarkdown(
            source: source,
            value: parsed,
            directBlocks: directBlocks,
            hasUserVariant: includeUserVariant || directBlocks == nil
        )
    }

    private static func mayContainMath(_ input: String) -> Bool {
        guard let first = input.firstIndex(of: "$") else { return false }
        return input[input.index(after: first)...].contains("$")
    }

    // Textual's math attachments are MainActor-isolated. Parse the Markdown off the UI actor,
    // collect all formula strings first, reuse cached formula attachments, and resolve only
    // uncached formulas in a single MainActor batch.
    // Pandoc/GFM delimiter rules prevent currency pairs ("$10 and $20", "$10+$20") from
    // false-triggering math mode and knocking the block out of DirectMarkdownBlocksView.
    private static func expandMath(in base: AttributedString) async throws -> (AttributedString, Bool) {
        let math = #/(?s:\$\$.+?\$\$)|\$(?!\$|\s)(?:\\\$|[^$\n\s])\$(?!\d)|\$(?!\$|\s)(?:\\\$|[^$\n])*?(?:\\\$|[^$\n\s])\$(?!\d)/#
        var uniqueFormulas: [String] = []
        var seenFormulas = Set<String>()
        var matchedRunRanges: [Int: [Range<String.Index>]] = [:]

        for (runIndex, run) in base.runs.enumerated() {
            try Task.checkCancellation()
            let code = run.presentationIntent?.components.contains {
                if case .codeBlock = $0.kind { true } else { false }
            } ?? false
            let slice = base[run.range]
            guard !code, run.inlinePresentationIntent?.contains(.code) != true, slice.characters.contains("$") else {
                continue
            }
            let text = String(slice.characters)
            let matches = text.matches(of: math)
            guard !matches.isEmpty else { continue }
            var ranges: [Range<String.Index>] = []
            ranges.reserveCapacity(matches.count)
            for match in matches {
                ranges.append(match.range)
                let formula = String(text[match.range])
                if seenFormulas.insert(formula).inserted {
                    uniqueFormulas.append(formula)
                }
            }
            matchedRunRanges[runIndex] = ranges
        }

        guard !uniqueFormulas.isEmpty else { return (base, false) }

        let formulasSnapshot = uniqueFormulas
        let cacheLookup: (rendered: [String: AttributedString], missing: [String]) = shared.state.withLock { st in
            var found: [String: AttributedString] = Dictionary(minimumCapacity: formulasSnapshot.count)
            var missing: [String] = []
            for formula in formulasSnapshot {
                if let cached = st.mathFormulaCache.get(formula) {
                    found[formula] = cached
                } else {
                    missing.append(formula)
                }
            }
            return (found, missing)
        }
        var renderedFormulas = cacheLookup.rendered
        let missingFormulas = cacheLookup.missing

        if !missingFormulas.isEmpty {
            try Task.checkCancellation()
            let toRender = missingFormulas
            let newlyRendered: [String: AttributedString] = try await MainActor.run {
                let parser = AttributedStringMarkdownParser.markdown(syntaxExtensions: [.math])
                var rendered: [String: AttributedString] = Dictionary(minimumCapacity: toRender.count)
                for formula in toRender {
                    rendered[formula] = try parser.attributedString(for: formula)
                }
                return rendered
            }
            shared.state.withLock { st in
                for (formula, attr) in newlyRendered {
                    st.mathFormulaCache.set(formula, value: attr, cost: max(128, formula.utf8.count * 8))
                }
            }
            for (formula, attr) in newlyRendered {
                renderedFormulas[formula] = attr
            }
        }

        var output = AttributedString()
        for (runIndex, run) in base.runs.enumerated() {
            try Task.checkCancellation()
            let slice = base[run.range]
            guard let ranges = matchedRunRanges[runIndex] else {
                output.append(slice)
                continue
            }
            let text = String(slice.characters)
            var start = text.startIndex
            for range in ranges {
                if start < range.lowerBound {
                    output.append(AttributedString(String(text[start..<range.lowerBound]), attributes: run.attributes))
                }
                let formula = String(text[range])
                if var attachment = renderedFormulas[formula] {
                    attachment.mergeAttributes(run.attributes, mergePolicy: .keepNew)
                    output.append(attachment)
                } else {
                    output.append(AttributedString(formula, attributes: run.attributes))
                }
                start = range.upperBound
            }
            if start < text.endIndex {
                output.append(AttributedString(String(text[start...]), attributes: run.attributes))
            }
        }
        return (output, true)
    }

    private struct CallerGateState<T: Sendable> {
        var resumed = false
        var cont: CheckedContinuation<T, Error>?
    }

    private static func awaitWithCallerCancellation<T: Sendable>(_ task: Task<T, Error>) async throws -> T {
        try Task.checkCancellation()
        let gate = OSAllocatedUnfairLock(initialState: CallerGateState<T>())
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<T, Error>) in
                let alreadyCancelled = gate.withLock { st -> Bool in
                    if st.resumed { return true }
                    st.cont = continuation
                    return false
                }
                if alreadyCancelled {
                    continuation.resume(throwing: CancellationError())
                    return
                }
                Task.detached(priority: .userInitiated) {
                    let result = await task.result
                    let cont = gate.withLock { st -> CheckedContinuation<T, Error>? in
                        guard !st.resumed else { return nil }
                        st.resumed = true
                        let c = st.cont
                        st.cont = nil
                        return c
                    }
                    cont?.resume(with: result)
                }
            }
        } onCancel: {
            let cont = gate.withLock { st -> CheckedContinuation<T, Error>? in
                guard !st.resumed else { return nil }
                st.resumed = true
                let c = st.cont
                st.cont = nil
                return c
            }
            cont?.resume(throwing: CancellationError())
        }
    }

    private static func wait(for task: Task<Void, Never>, timeout: Duration?) async {
        guard !Task.isCancelled else { return }
        struct WaitState {
            var resumed = false
            var cont: CheckedContinuation<Void, Never>?
            var timer: Task<Void, Never>?
        }
        let gate = OSAllocatedUnfairLock(initialState: WaitState())
        let resumeOnce: @Sendable () -> Void = {
            let (cont, timer) = gate.withLock { st -> (CheckedContinuation<Void, Never>?, Task<Void, Never>?) in
                guard !st.resumed else { return (nil, nil) }
                st.resumed = true
                let c = st.cont
                let t = st.timer
                st.cont = nil
                st.timer = nil
                return (c, t)
            }
            timer?.cancel()
            cont?.resume()
        }
        await withTaskCancellationHandler {
            await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
                let alreadyDone = gate.withLock { st -> Bool in
                    if st.resumed { return true }
                    st.cont = continuation
                    if let timeout {
                        st.timer = Task.detached(priority: .userInitiated) {
                            try? await Task.sleep(for: timeout)
                            resumeOnce()
                        }
                    }
                    return false
                }
                if alreadyDone {
                    continuation.resume()
                    return
                }
                Task.detached(priority: .userInitiated) {
                    await task.value
                    resumeOnce()
                }
            }
        } onCancel: {
            resumeOnce()
        }
    }
}

private enum DirectMarkdownBuilder {
    private static let headingScales: [CGFloat] = [1.24, 1.14, 1.06, 1.0, 0.95, 0.92]

    static func extract(from attributedString: AttributedString, includeUserVariant: Bool = true) -> [DirectMarkdownNode]? {
        guard !attributedString.runs.isEmpty else { return nil }
        for run in attributedString.runs {
            if run.imageURL != nil || run.textual.attachment != nil {
                return nil
            }
            if let comps = run.presentationIntent?.components {
                for comp in comps {
                    switch comp.kind {
                    case .table, .tableHeaderRow, .tableRow, .tableCell:
                        return nil
                    default:
                        break
                    }
                }
            }
        }
        let fullSlice = attributedString[attributedString.startIndex..<attributedString.endIndex]
        return extractBlocks(in: fullSlice, parent: nil, listDepth: 0, includeUserVariant: includeUserVariant)
    }

    fileprivate static func blockIntent(
        in presentationIntent: PresentationIntent?,
        before parent: PresentationIntent.IntentType?
    ) -> PresentationIntent.IntentType? {
        guard let components = presentationIntent?.components, !components.isEmpty else {
            return nil
        }
        guard let parent else {
            return components.last
        }
        guard let idx = components.firstIndex(of: parent), idx > components.startIndex else {
            return nil
        }
        return components[components.index(before: idx)]
    }

    fileprivate static func splitBlockRuns(
        in content: AttributedSubstring,
        parent: PresentationIntent.IntentType?
    ) -> [(intent: PresentationIntent.IntentType?, range: Range<AttributedString.Index>)] {
        let runs = content.runs
        guard !runs.isEmpty else { return [] }
        var boundaries: [(index: AttributedString.Runs.Index, intent: PresentationIntent.IntentType?)] = []
        var lastIntent: PresentationIntent.IntentType?
        for index in runs.indices {
            let current = blockIntent(in: runs[index].presentationIntent, before: parent)
            if boundaries.isEmpty || current != lastIntent {
                boundaries.append((index, current))
                lastIntent = current
            }
        }
        var out: [(PresentationIntent.IntentType?, Range<AttributedString.Index>)] = []
        out.reserveCapacity(boundaries.count)
        for pos in boundaries.indices {
            let startRunIdx = boundaries[pos].index
            let nextRunIdx = (pos + 1 < boundaries.count) ? boundaries[pos + 1].index : runs.endIndex
            let endRunIdx = runs.index(before: nextRunIdx)
            out.append((boundaries[pos].intent, runs[startRunIdx].range.lowerBound..<runs[endRunIdx].range.upperBound))
        }
        return out
    }

    private static func extractBlocks(
        in content: AttributedSubstring,
        parent: PresentationIntent.IntentType?,
        listDepth: Int,
        includeUserVariant: Bool
    ) -> [DirectMarkdownNode]? {
        let groups = splitBlockRuns(in: content, parent: parent)
        var nodes: [DirectMarkdownNode] = []
        nodes.reserveCapacity(groups.count)

        for (intent, range) in groups {
            let slice = content[range]
            switch intent?.kind {
            case .paragraph, nil:
                let pair = styleInlinePair(slice, baseSize: 15, baseWeight: .regular, includeUserVariant: includeUserVariant)
                nodes.append(.paragraph(assistant: pair.assistant, user: pair.user))

            case .header(let level):
                let idx = max(0, min(level - 1, headingScales.count - 1))
                let size = 15 * headingScales[idx]
                let pair = styleInlinePair(slice, baseSize: size, baseWeight: .semibold, includeUserVariant: includeUserVariant)
                nodes.append(.heading(level: level, assistant: pair.assistant, user: pair.user))

            case .codeBlock(let languageHint):
                var code = String(slice.characters)
                if code.hasSuffix("\n") {
                    code.removeLast()
                }
                let lang = (languageHint ?? "").trimmedFast
                nodes.append(.codeBlock(language: lang.isEmpty ? "code" : lang, code: code))

            case .blockQuote:
                guard let children = extractBlocks(in: slice, parent: intent, listDepth: listDepth, includeUserVariant: includeUserVariant) else {
                    return nil
                }
                if !children.isEmpty {
                    nodes.append(.blockQuote(children))
                }

            case .unorderedList:
                let itemGroups = splitBlockRuns(in: slice, parent: intent)
                var items: [[DirectMarkdownNode]] = []
                items.reserveCapacity(itemGroups.count)
                for (itemIntent, itemRange) in itemGroups {
                    guard let itemBlocks = extractBlocks(in: slice[itemRange], parent: itemIntent, listDepth: listDepth + 1, includeUserVariant: includeUserVariant) else {
                        return nil
                    }
                    if !itemBlocks.isEmpty {
                        items.append(itemBlocks)
                    }
                }
                if !items.isEmpty {
                    nodes.append(.unorderedList(depth: listDepth, items: items))
                }

            case .orderedList:
                let itemGroups = splitBlockRuns(in: slice, parent: intent)
                var items: [DirectMarkdownNode.OrderedItem] = []
                items.reserveCapacity(itemGroups.count)
                for (itemIntent, itemRange) in itemGroups {
                    let ordinal: Int = {
                        if case .listItem(let ord) = itemIntent?.kind { return ord }
                        return items.count + 1
                    }()
                    guard let itemBlocks = extractBlocks(in: slice[itemRange], parent: itemIntent, listDepth: listDepth + 1, includeUserVariant: includeUserVariant) else {
                        return nil
                    }
                    if !itemBlocks.isEmpty {
                        items.append(.init(ordinal: ordinal, blocks: itemBlocks))
                    }
                }
                if !items.isEmpty {
                    nodes.append(.orderedList(items: items))
                }

            case .thematicBreak:
                nodes.append(.thematicBreak)

            default:
                return nil
            }
        }
        return nodes
    }

    private static func styleInlinePair(
        _ slice: AttributedSubstring,
        baseSize: CGFloat,
        baseWeight: Font.Weight,
        includeUserVariant: Bool
    ) -> (assistant: AttributedString, user: AttributedString) {
        let base = AttributedString(slice)
        let assistant = applyInlineStyle(to: base, baseSize: baseSize, baseWeight: baseWeight, isUserBubble: false)
        guard includeUserVariant else {
            return (assistant, assistant)
        }
        var hasCodeOrLink = false
        for run in base.runs {
            if run.link != nil || run.inlinePresentationIntent?.contains(.code) == true {
                hasCodeOrLink = true
                break
            }
        }
        let user = hasCodeOrLink
            ? applyInlineStyle(to: base, baseSize: baseSize, baseWeight: baseWeight, isUserBubble: true)
            : assistant
        return (assistant, user)
    }

    private static func applyInlineStyle(
        to input: AttributedString,
        baseSize: CGFloat,
        baseWeight: Font.Weight,
        isUserBubble: Bool
    ) -> AttributedString {
        var output = input
        for run in input.runs {
            var attrs = run.attributes
            var size = baseSize
            var weight = baseWeight
            var isMonospaced = false
            var isItalic = false

            if let intent = run.inlinePresentationIntent {
                if intent.contains(.code) {
                    size = baseSize * 0.88
                    isMonospaced = true
                    attrs.backgroundColor = isUserBubble ? LeverTheme.userBubbleCodeBg : Color.primary.opacity(0.08)
                }
                if intent.contains(.stronglyEmphasized) {
                    weight = .semibold
                }
                if intent.contains(.emphasized) {
                    isItalic = true
                }
                if intent.contains(.strikethrough) {
                    attrs.strikethroughStyle = .single
                }
            }

            var font = Font.system(size: size, weight: weight, design: isMonospaced ? .monospaced : .default)
            if isItalic {
                font = font.italic()
            }
            attrs.font = font

            if run.link != nil {
                attrs.foregroundColor = isUserBubble ? LeverTheme.userBubbleLink : LeverTheme.syncBlue
                attrs.underlineStyle = .none
            }

            attrs.presentationIntent = nil
            attrs.inlinePresentationIntent = nil
            output[run.range].setAttributes(attrs)
        }
        return output
    }
}

private struct DirectCodeBlockCard: View, Equatable {
    let language: String
    let code: String
    let isUserBubble: Bool
    @State private var copied = false

    static func == (lhs: DirectCodeBlockCard, rhs: DirectCodeBlockCard) -> Bool {
        lhs.language == rhs.language
            && lhs.code == rhs.code
            && lhs.isUserBubble == rhs.isUserBubble
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(language)
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Spacer()
                Button {
                    UIPasteboard.general.string = code
                    Haptics.light()
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                        copied = false
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(.system(size: 10.5, weight: .medium))
                        Text(copied ? "已复制" : "复制")
                            .font(.system(size: 11, weight: .medium))
                    }
                    .foregroundStyle(copied ? LeverTheme.runningEmerald : LeverTheme.inkSecondary)
                }
                .buttonStyle(.plain)
            }
            .padding(.horizontal, 11)
            .padding(.vertical, 7)
            .background(LeverTheme.surfacePill.opacity(0.68))

            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)

            ScrollView(.horizontal, showsIndicators: false) {
                Text(verbatim: code)
                    .font(.system(size: 12.6, design: .monospaced))
                    .lineSpacing(12.6 * 0.24)
                    .foregroundStyle(isUserBubble ? LeverTheme.userBubbleInk : LeverTheme.inkPrimary)
                    .multilineTextAlignment(.leading)
                    .padding(11)
            }
            .fixedSize(horizontal: false, vertical: true)
            .clipped()
        }
        .background(isUserBubble ? LeverTheme.surfaceElevated : LeverTheme.surfaceInset)
        .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 11, style: .continuous)
                .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
        )
    }
}

private struct DirectMarkdownBlocksView: View, Equatable {
    let blocks: [DirectMarkdownNode]
    let isUserBubble: Bool
    var compactSpacing: Bool = false

    static func == (lhs: DirectMarkdownBlocksView, rhs: DirectMarkdownBlocksView) -> Bool {
        lhs.isUserBubble == rhs.isUserBubble
            && lhs.compactSpacing == rhs.compactSpacing
            && lhs.blocks == rhs.blocks
    }

    private static let bullets = ["•", "◦", "▪"]
    private static let headingScales: [CGFloat] = [1.24, 1.14, 1.06, 1.0, 0.95, 0.92]

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(blocks.indices, id: \.self) { idx in
                let isFirst = (idx == 0)
                let isLast = (idx == blocks.count - 1)
                blockView(blocks[idx], isFirst: isFirst, isLast: isLast)
            }
        }
    }

    @ViewBuilder
    private func blockView(_ node: DirectMarkdownNode, isFirst: Bool, isLast: Bool) -> some View {
        switch node {
        case let .paragraph(assistant, user):
            let bottom: CGFloat = isLast ? 0 : (isUserBubble || compactSpacing ? 6 : 10)
            Text(isUserBubble ? user : assistant)
                .lineSpacing(15 * 0.28)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.bottom, bottom)

        case let .heading(level, assistant, user):
            let scaleIdx = max(0, min(level - 1, Self.headingScales.count - 1))
            let fontSize = 15 * Self.headingScales[scaleIdx]
            let top: CGFloat = isFirst ? 0 : (level <= 2 ? 12 : 8)
            let bottom: CGFloat = isLast ? 0 : 6
            Text(isUserBubble ? user : assistant)
                .lineSpacing(fontSize * 0.18)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, top)
                .padding(.bottom, bottom)

        case let .codeBlock(language, code):
            DirectCodeBlockCard(language: language, code: code, isUserBubble: isUserBubble)
                .padding(.top, isFirst ? 0 : 4)
                .padding(.bottom, isLast ? 0 : 12)

        case let .blockQuote(children):
            HStack(alignment: .top, spacing: 10) {
                RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                    .fill(isUserBubble ? LeverTheme.userBubbleInk.opacity(0.45) : LeverTheme.hairlineStrong)
                    .frame(width: 3)
                DirectMarkdownBlocksView(blocks: children, isUserBubble: isUserBubble, compactSpacing: true)
                    .foregroundStyle(isUserBubble ? LeverTheme.userBubbleInk.opacity(0.86) : LeverTheme.inkSecondary)
            }
            .fixedSize(horizontal: false, vertical: true)
            .padding(.top, isFirst ? 0 : 2)
            .padding(.bottom, isLast ? 0 : 10)

        case let .unorderedList(depth, items):
            let bullet = Self.bullets[max(0, depth) % Self.bullets.count]
            VStack(alignment: .leading, spacing: 5) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, itemBlocks in
                    HStack(alignment: .top, spacing: 7) {
                        Text(bullet)
                            .font(.system(size: 15))
                            .lineSpacing(15 * 0.28)
                            .frame(minWidth: 12, alignment: .center)
                        DirectMarkdownBlocksView(blocks: itemBlocks, isUserBubble: isUserBubble, compactSpacing: true)
                    }
                }
            }
            .padding(.bottom, isLast ? 0 : (isUserBubble || compactSpacing ? 6 : 10))

        case let .orderedList(items):
            let maxDigits = max(1, String(items.map(\.ordinal).max() ?? 1).count)
            let markerWidth = max(18, CGFloat(maxDigits) * 8.8 + 6)
            VStack(alignment: .leading, spacing: 5) {
                ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                    HStack(alignment: .top, spacing: 7) {
                        Text("\(item.ordinal).")
                            .font(.system(size: 15).monospacedDigit())
                            .lineSpacing(15 * 0.28)
                            .frame(width: markerWidth, alignment: .trailing)
                        DirectMarkdownBlocksView(blocks: item.blocks, isUserBubble: isUserBubble, compactSpacing: true)
                    }
                }
            }
            .padding(.bottom, isLast ? 0 : (isUserBubble || compactSpacing ? 6 : 10))

        case .thematicBreak:
            Rectangle()
                .fill(isUserBubble ? LeverTheme.userBubbleTableDivider : LeverTheme.hairline)
                .frame(height: 1)
                .padding(.vertical, isLast ? 4 : 10)
        }
    }
}

/// Single-flight latest-wins coordinator for streaming Markdown blocks.
/// Ensures at most ONE background parse runs per active streaming tail at a time,
/// skips obsolete intermediate snapshots, never starves when a parse exceeds delta cadence,
/// and cancels immediately on unmount.
@MainActor
private final class StreamingMarkdownCoordinator {
    private var latestText: String = ""
    private var lastDeliveredText: String = ""
    private var worker: Task<Void, Never>?

    func submit(text: String, isUserBubble: Bool, onResult: @escaping @MainActor (PreparedMarkdown) -> Void) {
        latestText = text
        guard text != lastDeliveredText else { return }
        guard worker == nil else { return }
        worker = Task { [weak self] in
            while let self, !Task.isCancelled {
                let target = self.latestText
                if target == self.lastDeliveredText {
                    break
                }
                if let hit = CachedMarkdownParser.shared.cachedStreaming(for: target),
                   (!isUserBubble || hit.hasUserVariant) {
                    self.lastDeliveredText = target
                    onResult(hit)
                    continue
                }
                let parseTask = Task.detached(priority: .userInitiated) {
                    try? await CachedMarkdownParser.shared.parseStreamingDirect(target, includeUserVariant: isUserBubble)
                }
                let parsed: PreparedMarkdown? = await withTaskCancellationHandler {
                    await parseTask.value
                } onCancel: {
                    parseTask.cancel()
                }
                guard !Task.isCancelled else { break }
                if let parsed {
                    self.lastDeliveredText = target
                    onResult(parsed)
                } else {
                    break
                }
            }
            self?.worker = nil
        }
    }

    func cancel() {
        worker?.cancel()
        worker = nil
    }
}

/// Equatable single-block wrapper so completed prefix blocks inside a streaming message
/// never re-evaluate or re-parse while the tail block grows.
private struct SplitMarkdownBlockView: View, Equatable {
    let text: String
    let streaming: Bool
    let isUserBubble: Bool
    let forceStructuredText: Bool

    static func == (lhs: SplitMarkdownBlockView, rhs: SplitMarkdownBlockView) -> Bool {
        lhs.streaming == rhs.streaming
            && lhs.isUserBubble == rhs.isUserBubble
            && lhs.forceStructuredText == rhs.forceStructuredText
            && lhs.text == rhs.text
    }

    var body: some View {
        SingleChunkMarkdownView(
            text: text,
            streaming: streaming,
            isUserBubble: isUserBubble,
            forceStructuredText: forceStructuredText
        )
    }
}

struct LeverMarkdown: View, Equatable {
    let text: String
    let streaming: Bool
    var isUserBubble: Bool = false
    var forceStructuredText: Bool = false
    @State private var retainSplitLayout = false

    static func == (lhs: LeverMarkdown, rhs: LeverMarkdown) -> Bool {
        lhs.streaming == rhs.streaming
            && lhs.isUserBubble == rhs.isUserBubble
            && lhs.forceStructuredText == rhs.forceStructuredText
            && lhs.text == rhs.text
    }

    var body: some View {
        let shouldSplit = !forceStructuredText && !isUserBubble && (streaming || retainSplitLayout)
        if shouldSplit {
            let split = StreamingMarkdownBlockSplitter.split(text)
            if !split.stable.isEmpty {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(split.stable.indices, id: \.self) { idx in
                        SplitMarkdownBlockView(
                            text: split.stable[idx],
                            streaming: false,
                            isUserBubble: isUserBubble,
                            forceStructuredText: false
                        )
                        .equatable()
                    }
                    if !split.tail.isEmpty {
                        SplitMarkdownBlockView(
                            text: split.tail,
                            streaming: streaming,
                            isUserBubble: isUserBubble,
                            forceStructuredText: false
                        )
                        .equatable()
                        .id("tail-\(split.stable.count)")
                    }
                }
                .onAppear {
                    if streaming && !retainSplitLayout {
                        retainSplitLayout = true
                    }
                }
                .onChange(of: streaming) { oldVal, newVal in
                    if oldVal && !newVal && !retainSplitLayout {
                        retainSplitLayout = true
                    }
                }
            } else {
                SingleChunkMarkdownView(
                    text: text,
                    streaming: streaming,
                    isUserBubble: isUserBubble,
                    forceStructuredText: forceStructuredText
                )
            }
        } else {
            SingleChunkMarkdownView(
                text: text,
                streaming: streaming,
                isUserBubble: isUserBubble,
                forceStructuredText: forceStructuredText
            )
        }
    }
}

private struct SingleChunkMarkdownView: View {
    let text: String
    let streaming: Bool
    var isUserBubble: Bool = false
    var forceStructuredText: Bool = false
    @State private var prepared: PreparedMarkdown?
    @State private var containerWidth: CGFloat = 0
    @State private var streamCoordinator = StreamingMarkdownCoordinator()
    @Environment(\.leverMarkdownMedia) private var media
    private static let emptyEmojiLoader = MarkdownMediaLoader()
    private struct FinalInput: Hashable { let text: String; let streaming: Bool; let isUserBubble: Bool }

    init(text: String, streaming: Bool, isUserBubble: Bool = false, forceStructuredText: Bool = false) {
        self.text = text
        self.streaming = streaming
        self.isUserBubble = isUserBubble
        self.forceStructuredText = forceStructuredText
        if let hit = Self.cachedPrepared(text: text, streaming: streaming, isUserBubble: isUserBubble) {
            _prepared = State(initialValue: hit)
        }
    }

    private static func cachedPrepared(text: String, streaming: Bool, isUserBubble: Bool) -> PreparedMarkdown? {
        if streaming {
            if let hit = CachedMarkdownParser.shared.cachedStreaming(for: text),
               (!isUserBubble || hit.hasUserVariant) {
                return hit
            }
            return nil
        }
        return CachedMarkdownParser.shared.cached(text, forUserBubble: isUserBubble)
    }

    private var activePrepared: PreparedMarkdown? {
        if let prepared, prepared.source == text, (!isUserBubble || prepared.hasUserVariant) {
            return prepared
        }
        if let hit = Self.cachedPrepared(text: text, streaming: streaming, isUserBubble: isUserBubble) {
            return hit
        }
        return prepared
    }

    var body: some View {
        let current = activePrepared
        Group {
            if let current {
                if !forceStructuredText, let directBlocks = current.directBlocks, !directBlocks.isEmpty {
                    DirectMarkdownBlocksView(blocks: directBlocks, isUserBubble: isUserBubble)
                        .equatable()
                } else {
                    let reservedHeight = (!streaming && !forceStructuredText && containerWidth > 0)
                        ? MarkdownHeightCache.shared.height(for: text, isUserBubble: isUserBubble, width: containerWidth)
                        : nil
                    StructuredText(current.source, parser: current)
                        .textual.imageAttachmentLoader(media)
                        .textual.emojiAttachmentLoader(Self.emptyEmojiLoader)
                        .textual.highlighterTheme(Self.theme)
                        .frame(minHeight: reservedHeight, alignment: .topLeading)
                        .onGeometryChange(for: CGSize.self) { $0.size } action: { size in
                            guard !streaming && !forceStructuredText else { return }
                            if abs(containerWidth - size.width) > 1 {
                                containerWidth = size.width
                            }
                            if size.width > 10 && size.height > 8 {
                                MarkdownHeightCache.shared.record(size.height, for: text, isUserBubble: isUserBubble, width: size.width)
                            }
                        }
                }
            } else {
                Text(verbatim: text)
                    .lineSpacing(15 * 0.28)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .onChange(of: text, initial: true) { _, newText in
            guard streaming else { return }
            if let hit = Self.cachedPrepared(text: newText, streaming: true, isUserBubble: isUserBubble) {
                if prepared?.source != hit.source {
                    prepared = hit
                }
                return
            }
            streamCoordinator.submit(text: newText, isUserBubble: isUserBubble) { result in
                prepared = result
            }
        }
        .task(id: streaming ? nil : FinalInput(text: text, streaming: false, isUserBubble: isUserBubble)) {
            guard !streaming else { return }
            streamCoordinator.cancel()
            if let hit = Self.cachedPrepared(text: text, streaming: false, isUserBubble: isUserBubble) {
                if prepared?.source != hit.source {
                    prepared = hit
                }
                return
            }
            let result = try? await CachedMarkdownParser.shared.prepareFinal(text, cacheFinal: true)
            if !Task.isCancelled, let result { prepared = result }
        }
        .onDisappear {
            streamCoordinator.cancel()
        }
    }

    private static let theme = StructuredText.HighlighterTheme(
        foregroundColor: .init(.primary), backgroundColor: .init(Color(uiColor: .secondarySystemBackground)),
        tokenProperties: [
            .keyword: AnyTextProperty(.fontWeight(.semibold)),
            .comment: AnyTextProperty(.foregroundColor(.secondary)),
            "inserted": AnyTextProperty(.foregroundColor(Color(uiColor: .systemGreen))),
            "deleted": AnyTextProperty(.foregroundColor(Color(uiColor: .systemRed)))
        ])
}

// MARK: - Top-Level Mermaid & Inline HTML Segment Splitter

enum MarkdownSegment: Identifiable, Equatable {
    case markdown(id: Int, text: String)
    case mermaid(id: Int, code: String, isIncomplete: Bool)
    case htmlStandalone(id: Int, link: InlineHTMLPreviewLink, listPrefix: String?, indentLevel: Int)
    case htmlBlock(id: Int, markdown: String, links: [InlineHTMLPreviewLink], indentLevel: Int)

    var id: Int {
        switch self {
        case .markdown(let id, _),
             .mermaid(let id, _, _),
             .htmlStandalone(let id, _, _, _),
             .htmlBlock(let id, _, _, _):
            return id
        }
    }
}

enum MarkdownRenderExtractor {
    static func processedText(text: String, citations: [Citation]?, streaming: Bool) -> String {
        let trimmedInput = text.trimmedFast
        guard !trimmedInput.isEmpty else { return "" }
        let processed = ChatCitationProcessor.process(
            text: trimmedInput,
            citations: citations,
            streaming: streaming
        )
        return processed.trimmedFast
    }

    static func segments(fromProcessed processed: String) -> [MarkdownSegment] {
        guard !processed.isEmpty else { return [] }
        return MarkdownSegmentSplitter.split(processed)
    }

    /// Extracts exact cache-key-aligned markdown chunks (after citation processing, Mermaid & HTML splitting)
    /// for a prioritized sequence of `ArchiveRecord` runs so prewarming always hits `LeverMarkdown`.
    static func prewarmBatches(from records: [ArchiveRecord]) -> (final: [String], streaming: [String]) {
        var finalChunks: [String] = []
        var streamingChunks: [String] = []
        var seenFinal = Set<String>()
        var seenStreaming = Set<String>()

        func appendChunks(text: String, citations: [Citation]?, streaming: Bool) {
            let processed = processedText(text: text, citations: citations, streaming: streaming)
            guard !processed.isEmpty else { return }
            for segment in segments(fromProcessed: processed) {
                let chunk: String
                switch segment {
                case .markdown(_, let text):
                    chunk = text
                case .htmlBlock(_, let markdown, _, _):
                    chunk = markdown
                case .mermaid, .htmlStandalone:
                    continue
                }
                guard !chunk.isEmpty else { continue }
                if streaming {
                    if seenStreaming.insert(chunk).inserted {
                        streamingChunks.append(chunk)
                    }
                } else {
                    if seenFinal.insert(chunk).inserted {
                        finalChunks.append(chunk)
                    }
                }
            }
        }

        for run in records where run.kind == "run" && run.superseded != true {
            let isActive = isActiveRunStatus(run.status)
            let contentItems = (run.items ?? []).filter {
                ($0.kind == "text" || $0.kind == "user")
                    && (!$0.displayText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !$0.displayAttachments.isEmpty)
            }
            let lastItemId = contentItems.last?.id

            for item in contentItems.reversed() {
                let raw = item.displayText
                guard !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { continue }
                if item.kind == "user" {
                    appendChunks(text: raw, citations: nil, streaming: false)
                } else {
                    let itemStreaming = isActive && item.id == lastItemId
                    appendChunks(text: raw, citations: item.citations, streaming: itemStreaming)
                }
            }

            if (run.delegationReceipts ?? []).isEmpty,
               let prompt = run.text,
               !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                appendChunks(text: prompt, citations: nil, streaming: false)
            }
        }

        return (finalChunks, streamingChunks)
    }
}

private enum MarkdownSegmentSplitter {
    private static let splitCache = OSAllocatedUnfairLock(
        initialState: BoundedLRUCache<[MarkdownSegment]>(countLimit: 64, totalCostLimit: 2 * 1024 * 1024)
    )

    static func clearCache() {
        splitCache.withLock { $0.removeAll() }
    }

    static func split(_ source: String) -> [MarkdownSegment] {
        let hasFence = source.contains("```") || source.contains("~~~")
        let hasMermaid = hasFence && source.range(of: "mermaid", options: .caseInsensitive) != nil
        let hasHTML = source.range(of: ".htm", options: .caseInsensitive) != nil
        // Fast path: 99% of messages contain neither mermaid fences nor HTML links.
        guard hasMermaid || hasHTML else {
            return [.markdown(id: 0, text: source)]
        }

        let cacheKey = "\(source.utf8.count)|\(MarkdownFastHash.fnv1a64(source))"
        if let hit = splitCache.withLock({ $0.get(cacheKey) }) {
            return hit
        }

        let result = computeSplit(source, hasMermaid: hasMermaid)
        splitCache.withLock { $0.set(cacheKey, value: result, cost: max(128, source.utf8.count)) }
        return result
    }

    private static func computeSplit(_ source: String, hasMermaid: Bool) -> [MarkdownSegment] {

        let normalized = source.replacingOccurrences(of: "\r\n", with: "\n")
        var segments: [MarkdownSegment] = []
        var nextID = 0

        if hasMermaid {
            let lines = normalized.components(separatedBy: "\n")
            var mdBuffer: [String] = []
            var mermaidBuffer: [String] = []
            var activeFenceChar: Character? = nil
            var activeFenceLen = 0
            var inMermaid = false

            func flushMarkdown() {
                let text = mdBuffer.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
                mdBuffer.removeAll(keepingCapacity: true)
                if !text.isEmpty {
                    appendTextChunk(text, into: &segments, nextID: &nextID)
                }
            }

            for line in lines {
                if let openChar = activeFenceChar {
                    if isClosingFence(line, char: openChar, minCount: activeFenceLen) {
                        if inMermaid {
                            let code = mermaidBuffer.joined(separator: "\n")
                            mermaidBuffer.removeAll(keepingCapacity: true)
                            segments.append(.mermaid(id: nextID, code: code, isIncomplete: false))
                            nextID += 1
                        } else {
                            mdBuffer.append(line)
                        }
                        activeFenceChar = nil
                        activeFenceLen = 0
                        inMermaid = false
                    } else {
                        if inMermaid {
                            mermaidBuffer.append(line)
                        } else {
                            mdBuffer.append(line)
                        }
                    }
                } else if let opened = parseOpeningFence(line) {
                    activeFenceChar = opened.char
                    activeFenceLen = opened.count
                    if opened.language == "mermaid" {
                        flushMarkdown()
                        inMermaid = true
                    } else {
                        inMermaid = false
                        mdBuffer.append(line)
                    }
                } else {
                    mdBuffer.append(line)
                }
            }

            if inMermaid {
                let code = mermaidBuffer.joined(separator: "\n")
                segments.append(.mermaid(id: nextID, code: code, isIncomplete: true))
                nextID += 1
            }
            flushMarkdown()
        } else {
            appendTextChunk(normalized, into: &segments, nextID: &nextID)
        }

        if segments.isEmpty {
            return [.markdown(id: 0, text: source)]
        }
        return segments
    }

    private static func appendTextChunk(
        _ chunk: String,
        into segments: inout [MarkdownSegment],
        nextID: inout Int
    ) {
        guard chunk.range(of: ".htm", options: .caseInsensitive) != nil else {
            segments.append(.markdown(id: nextID, text: chunk))
            nextID += 1
            return
        }

        let lines = chunk.components(separatedBy: "\n")
        let n = lines.count
        var mdBuffer: [String] = []
        var activeFenceChar: Character? = nil
        var activeFenceLen = 0
        var i = 0

        func flushMarkdown() {
            let text = mdBuffer.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
            mdBuffer.removeAll(keepingCapacity: true)
            if !text.isEmpty {
                segments.append(.markdown(id: nextID, text: text))
                nextID += 1
            }
        }

        while i < n {
            let line = lines[i]

            if let openChar = activeFenceChar {
                mdBuffer.append(line)
                if isClosingFence(line, char: openChar, minCount: activeFenceLen) {
                    activeFenceChar = nil
                    activeFenceLen = 0
                }
                i += 1
                continue
            }

            if let opened = parseOpeningFence(line) {
                activeFenceChar = opened.char
                activeFenceLen = opened.count
                mdBuffer.append(line)
                i += 1
                continue
            }

            if line.trimmingCharacters(in: .whitespaces).isEmpty {
                mdBuffer.append(line)
                i += 1
                continue
            }

            // 1. GFM Table block (keep entire table intact; preview renders below table)
            if i + 1 < n && isTableHeader(line, separator: lines[i + 1]) {
                var end = i + 2
                while end < n {
                    let row = lines[end]
                    if row.trimmingCharacters(in: .whitespaces).isEmpty
                        || parseOpeningFence(row) != nil
                        || !row.contains("|") {
                        break
                    }
                    end += 1
                }
                let tableText = lines[i..<end].joined(separator: "\n")
                let links = InlineHTMLLinkExtractor.extractLinks(in: tableText)
                if !links.isEmpty {
                    flushMarkdown()
                    segments.append(.htmlBlock(id: nextID, markdown: tableText, links: links, indentLevel: 0))
                    nextID += 1
                } else {
                    mdBuffer.append(contentsOf: lines[i..<end])
                }
                i = end
                continue
            }

            // 2. Blockquote block
            if line.trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                var end = i + 1
                while end < n && lines[end].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                    end += 1
                }
                let quoteText = lines[i..<end].joined(separator: "\n")
                let links = InlineHTMLLinkExtractor.extractLinks(in: quoteText)
                if !links.isEmpty {
                    flushMarkdown()
                    segments.append(.htmlBlock(id: nextID, markdown: quoteText, links: links, indentLevel: 0))
                    nextID += 1
                } else {
                    mdBuffer.append(contentsOf: lines[i..<end])
                }
                i = end
                continue
            }

            // 3. ATX Heading
            if isATXHeading(line) {
                let links = InlineHTMLLinkExtractor.extractLinks(in: line)
                if !links.isEmpty {
                    flushMarkdown()
                    segments.append(.htmlBlock(id: nextID, markdown: line, links: links, indentLevel: 0))
                    nextID += 1
                } else {
                    mdBuffer.append(line)
                }
                i += 1
                continue
            }

            // 4. Thematic break (check before list items so `- - -` isn't treated as a bullet)
            if isThematicBreak(line) {
                mdBuffer.append(line)
                i += 1
                continue
            }

            // 5. List item (tight/nested list items own their own inline preview)
            if let item = InlineHTMLLinkExtractor.parseListItemPrefix(line) {
                var end = i + 1
                while end < n {
                    let next = lines[end]
                    if next.trimmingCharacters(in: .whitespaces).isEmpty
                        || parseOpeningFence(next) != nil
                        || isATXHeading(next)
                        || isThematicBreak(next)
                        || next.trimmingCharacters(in: .whitespaces).hasPrefix(">")
                        || InlineHTMLLinkExtractor.parseListItemPrefix(next) != nil
                        || (end + 1 < n && isTableHeader(next, separator: lines[end + 1])) {
                        break
                    }
                    if leadingSpaceCount(next) <= item.indentSpaces {
                        break
                    }
                    end += 1
                }
                let itemLines = Array(lines[i..<end])
                let itemText = itemLines.joined(separator: "\n")
                let links = InlineHTMLLinkExtractor.extractLinks(in: itemText)
                if !links.isEmpty {
                    flushMarkdown()
                    let indentLevel = min(4, item.indentSpaces / 2)
                    if itemLines.count == 1,
                       let standalone = InlineHTMLLinkExtractor.standaloneLink(in: item.content) {
                        segments.append(
                            .htmlStandalone(
                                id: nextID,
                                link: standalone,
                                listPrefix: item.marker,
                                indentLevel: indentLevel
                            )
                        )
                    } else {
                        let normalizedItem = itemLines
                            .map { stripLeadingSpaces($0, maxCount: item.indentSpaces) }
                            .joined(separator: "\n")
                        segments.append(
                            .htmlBlock(
                                id: nextID,
                                markdown: normalizedItem,
                                links: links,
                                indentLevel: indentLevel
                            )
                        )
                    }
                    nextID += 1
                } else {
                    mdBuffer.append(contentsOf: itemLines)
                }
                i = end
                continue
            }

            // 6. Plain paragraph
            var end = i + 1
            while end < n {
                let next = lines[end]
                if next.trimmingCharacters(in: .whitespaces).isEmpty
                    || parseOpeningFence(next) != nil
                    || isATXHeading(next)
                    || isThematicBreak(next)
                    || next.trimmingCharacters(in: .whitespaces).hasPrefix(">")
                    || InlineHTMLLinkExtractor.parseListItemPrefix(next) != nil
                    || (end + 1 < n && isTableHeader(next, separator: lines[end + 1])) {
                    break
                }
                end += 1
            }
            let paraLines = Array(lines[i..<end])
            let paraText = paraLines.joined(separator: "\n")
            let links = InlineHTMLLinkExtractor.extractLinks(in: paraText)
            if !links.isEmpty {
                flushMarkdown()
                if let standalone = InlineHTMLLinkExtractor.standaloneLink(in: paraText) {
                    segments.append(
                        .htmlStandalone(
                            id: nextID,
                            link: standalone,
                            listPrefix: nil,
                            indentLevel: 0
                        )
                    )
                } else {
                    segments.append(
                        .htmlBlock(
                            id: nextID,
                            markdown: paraText,
                            links: links,
                            indentLevel: 0
                        )
                    )
                }
                nextID += 1
            } else {
                mdBuffer.append(contentsOf: paraLines)
            }
            i = end
        }

        flushMarkdown()
    }

    private static func leadingSpaceCount(_ line: String) -> Int {
        var count = 0
        for ch in line {
            if ch == " " { count += 1 }
            else if ch == "\t" { count += 4 }
            else { break }
        }
        return count
    }

    private static func stripLeadingSpaces(_ line: String, maxCount: Int) -> String {
        guard maxCount > 0 else { return line }
        var removed = 0
        var idx = line.startIndex
        while idx < line.endIndex && removed < maxCount {
            if line[idx] == " " {
                removed += 1
                idx = line.index(after: idx)
            } else if line[idx] == "\t" {
                removed += 4
                idx = line.index(after: idx)
            } else {
                break
            }
        }
        return String(line[idx...])
    }

    private static func isATXHeading(_ line: String) -> Bool {
        var idx = line.startIndex
        var spaces = 0
        while idx < line.endIndex && spaces < 3 && line[idx] == " " {
            idx = line.index(after: idx)
            spaces += 1
        }
        var hashes = 0
        while idx < line.endIndex && line[idx] == "#" {
            idx = line.index(after: idx)
            hashes += 1
        }
        guard (1...6).contains(hashes) else { return false }
        return idx == line.endIndex || line[idx] == " " || line[idx] == "\t"
    }

    private static func isThematicBreak(_ line: String) -> Bool {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard let first = trimmed.first, first == "-" || first == "*" || first == "_" else {
            return false
        }
        var count = 0
        for ch in trimmed {
            if ch == first { count += 1 }
            else if ch != " " && ch != "\t" { return false }
        }
        return count >= 3
    }

    private static func isTableHeader(_ header: String, separator: String) -> Bool {
        guard header.contains("|") else { return false }
        let trimmed = separator.trimmingCharacters(in: .whitespaces)
        guard trimmed.contains("-") && trimmed.contains("|") else { return false }
        return trimmed.allSatisfy { $0 == "|" || $0 == "-" || $0 == ":" || $0 == " " || $0 == "\t" }
    }

    private static func parseOpeningFence(_ line: String) -> (char: Character, count: Int, language: String)? {
        var idx = line.startIndex
        var spaces = 0
        while idx < line.endIndex && spaces < 3 && line[idx] == " " {
            idx = line.index(after: idx)
            spaces += 1
        }
        guard idx < line.endIndex else { return nil }
        let ch = line[idx]
        guard ch == "`" || ch == "~" else { return nil }
        var end = idx
        var count = 0
        while end < line.endIndex && line[end] == ch {
            end = line.index(after: end)
            count += 1
        }
        guard count >= 3 else { return nil }
        let info = String(line[end...]).trimmingCharacters(in: .whitespaces)
        if ch == "`" && info.contains("`") { return nil }
        let lang = info.split(whereSeparator: { $0.isWhitespace }).first.map { String($0).lowercased() } ?? ""
        return (ch, count, lang)
    }

    private static func isClosingFence(_ line: String, char: Character, minCount: Int) -> Bool {
        var idx = line.startIndex
        var spaces = 0
        while idx < line.endIndex && spaces < 3 && line[idx] == " " {
            idx = line.index(after: idx)
            spaces += 1
        }
        var count = 0
        while idx < line.endIndex && line[idx] == char {
            idx = line.index(after: idx)
            count += 1
        }
        guard count >= minCount else { return false }
        return line[idx...].allSatisfy { $0 == " " || $0 == "\t" }
    }
}

struct MarkdownContentView: View, Equatable {
    let text: String
    let foreground: Color
    var isUserBubble: Bool = false
    var isStreaming = false
    var citations: [Citation]? = nil
    var fullTurnText: String? = nil
    var fullTurnTextProvider: (() -> String?)? = nil
    var enableTextMenu: Bool = true

    static func == (lhs: MarkdownContentView, rhs: MarkdownContentView) -> Bool {
        lhs.text == rhs.text
            && lhs.isUserBubble == rhs.isUserBubble
            && lhs.isStreaming == rhs.isStreaming
            && lhs.foreground == rhs.foreground
            && lhs.citations == rhs.citations
            && lhs.fullTurnText == rhs.fullTurnText
            && lhs.enableTextMenu == rhs.enableTextMenu
    }

    var body: some View {
        let trimmed = MarkdownRenderExtractor.processedText(
            text: text,
            citations: citations,
            streaming: isStreaming
        )
        if !trimmed.isEmpty {
            let segments = MarkdownRenderExtractor.segments(fromProcessed: trimmed)
            let lastIdx = segments.count - 1
            Group {
                if segments.count == 1, case .markdown(_, let singleText) = segments[0] {
                    LeverMarkdown(text: singleText, streaming: isStreaming, isUserBubble: isUserBubble)
                        .equatable()
                        .font(.system(size: 15))
                        .foregroundStyle(foreground)
                        .textual.structuredTextStyle(LeverStructuredTextStyle(isUserBubble: isUserBubble))
                } else {
                    VStack(alignment: .leading, spacing: 10) {
                        ForEach(segments.indices, id: \.self) { idx in
                            let segment = segments[idx]
                            let segStreaming = isStreaming && (idx == lastIdx)
                            switch segment {
                            case .markdown(_, let chunk):
                                LeverMarkdown(text: chunk, streaming: segStreaming, isUserBubble: isUserBubble)
                                    .equatable()
                                    .font(.system(size: 15))
                                    .foregroundStyle(foreground)
                                    .textual.structuredTextStyle(LeverStructuredTextStyle(isUserBubble: isUserBubble))
                            case .mermaid(_, let code, let isIncomplete):
                                MermaidDiagramCard(
                                    code: code,
                                    isUserBubble: isUserBubble,
                                    isIncomplete: segStreaming && isIncomplete
                                )
                            case .htmlStandalone(_, let link, let listPrefix, let indentLevel):
                                InlineHTMLStandaloneView(
                                    link: link,
                                    listPrefix: listPrefix,
                                    indentLevel: indentLevel,
                                    isUserBubble: isUserBubble,
                                    isStreaming: segStreaming
                                )
                            case .htmlBlock(_, let markdown, let links, let indentLevel):
                                InlineHTMLBlockView(
                                    markdown: markdown,
                                    links: links,
                                    indentLevel: indentLevel,
                                    foreground: foreground,
                                    isUserBubble: isUserBubble,
                                    isStreaming: segStreaming
                                )
                            }
                        }
                    }
                }
            }
            .leverTextEditMenu(
                text: trimmed,
                fullTurnText: fullTurnText,
                fullTurnTextProvider: fullTurnTextProvider,
                isUserBubble: isUserBubble,
                isStreaming: isStreaming,
                enabled: enableTextMenu
            )
        }
    }
}

// MARK: - Non-Floating Native Long-Press Edit Menu & Free Text Selection

extension View {
    /// Presents a stationary native iOS `UIEditMenuInteraction` bar right at the long-press point
    /// without lifting or floating transparent text blocks over surrounding messages.
    func leverTextEditMenu(
        text: String,
        fullTurnText: String? = nil,
        fullTurnTextProvider: (() -> String?)? = nil,
        isUserBubble: Bool = false,
        isStreaming: Bool = false,
        enabled: Bool = true
    ) -> some View {
        modifier(
            LeverTextEditMenuModifier(
                text: text,
                fullTurnText: fullTurnText,
                fullTurnTextProvider: fullTurnTextProvider,
                isUserBubble: isUserBubble,
                isStreaming: isStreaming,
                enabled: enabled
            )
        )
    }
}

private struct TextSelectionRequest: Identifiable {
    let id = UUID()
    let selectAll: Bool
    let scrollFraction: CGFloat
}

private struct LeverTextEditMenuModifier: ViewModifier {
    let text: String
    let fullTurnText: String?
    let fullTurnTextProvider: (() -> String?)?
    let isUserBubble: Bool
    let isStreaming: Bool
    let enabled: Bool

    @State private var isMenuVisible = false
    @State private var selectionRequest: TextSelectionRequest?

    func body(content: Content) -> some View {
        if enabled && !text.isEmpty {
            content
                .opacity(isUserBubble && isMenuVisible ? 0.86 : 1.0)
                .background {
                    if !isUserBubble {
                        RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .fill(isMenuVisible ? LeverTheme.surfaceInset.opacity(0.65) : .clear)
                            .padding(.horizontal, -6)
                            .padding(.vertical, -3)
                            .allowsHitTesting(false)
                    }
                }
                .animation(.easeOut(duration: 0.14), value: isMenuVisible)
                .background(
                    EditMenuAnchorView(
                        text: text,
                        fullTurnText: fullTurnText,
                        fullTurnTextProvider: fullTurnTextProvider,
                        onMenuVisibilityChange: { visible in
                            if isMenuVisible != visible {
                                isMenuVisible = visible
                            }
                        },
                        onOpenSelection: { selectAll, scrollFraction in
                            selectionRequest = TextSelectionRequest(
                                selectAll: selectAll,
                                scrollFraction: scrollFraction
                            )
                        }
                    )
                )
                .sheet(item: $selectionRequest) { request in
                    SelectableMarkdownSheet(
                        markdown: text,
                        streaming: isStreaming,
                        initialSelectAll: request.selectAll,
                        initialScrollFraction: request.scrollFraction
                    )
                }
        } else {
            content
        }
    }
}

private struct EditMenuAnchorView: UIViewRepresentable {
    let text: String
    let fullTurnText: String?
    let fullTurnTextProvider: (() -> String?)?
    let onMenuVisibilityChange: (Bool) -> Void
    let onOpenSelection: (Bool, CGFloat) -> Void

    func makeUIView(context: Context) -> EditMenuAnchorUIView {
        let view = EditMenuAnchorUIView()
        view.update(
            text: text,
            fullTurnText: fullTurnText,
            fullTurnTextProvider: fullTurnTextProvider,
            onMenuVisibilityChange: onMenuVisibilityChange,
            onOpenSelection: onOpenSelection
        )
        return view
    }

    func updateUIView(_ uiView: EditMenuAnchorUIView, context: Context) {
        uiView.update(
            text: text,
            fullTurnText: fullTurnText,
            fullTurnTextProvider: fullTurnTextProvider,
            onMenuVisibilityChange: onMenuVisibilityChange,
            onOpenSelection: onOpenSelection
        )
        uiView.attachGestureIfNeeded()
    }

    static func dismantleUIView(_ uiView: EditMenuAnchorUIView, coordinator: ()) {
        uiView.dismissAndDetach()
    }
}

private final class EditMenuAnchorUIView: UIView, UIGestureRecognizerDelegate, UIEditMenuInteractionDelegate {
    private static weak var activePresenter: EditMenuAnchorUIView?

    private var text: String = ""
    private var fullTurnText: String?
    private var fullTurnTextProvider: (() -> String?)?
    private var onMenuVisibilityChange: ((Bool) -> Void)?
    private var onOpenSelection: ((Bool, CGFloat) -> Void)?

    private var editMenuInteraction: UIEditMenuInteraction?
    private lazy var longPressGesture: UILongPressGestureRecognizer = {
        let gesture = UILongPressGestureRecognizer(target: self, action: #selector(handleLongPress(_:)))
        gesture.minimumPressDuration = 0.38
        gesture.allowableMovement = 10
        gesture.cancelsTouchesInView = true
        gesture.delaysTouchesBegan = false
        gesture.delegate = self
        return gesture
    }()

    private weak var attachedContainer: UIView?
    private var lastSourcePoint: CGPoint = .zero
    private var lastScrollFraction: CGFloat = 0
    private var menuPresented = false

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        isOpaque = false
        isUserInteractionEnabled = true
        let interaction = UIEditMenuInteraction(delegate: self)
        addInteraction(interaction)
        editMenuInteraction = interaction
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    /// Pass all touches through so taps, Markdown links, copy buttons, and scroll gestures
    /// run with zero interception until a stationary long-press fires.
    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        nil
    }

    override func willMove(toWindow newWindow: UIWindow?) {
        super.willMove(toWindow: newWindow)
        if newWindow == nil {
            dismissAndDetach()
        }
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil {
            attachGestureIfNeeded()
        }
    }

    func update(
        text: String,
        fullTurnText: String?,
        fullTurnTextProvider: (() -> String?)?,
        onMenuVisibilityChange: @escaping (Bool) -> Void,
        onOpenSelection: @escaping (Bool, CGFloat) -> Void
    ) {
        self.text = text
        self.fullTurnText = fullTurnText
        self.fullTurnTextProvider = fullTurnTextProvider
        self.onMenuVisibilityChange = onMenuVisibilityChange
        self.onOpenSelection = onOpenSelection
    }

    func attachGestureIfNeeded() {
        guard window != nil else { return }
        if let existing = attachedContainer, existing.window != nil, isDescendant(of: existing) {
            return
        }
        guard let target = resolveGestureContainer() else { return }
        if attachedContainer === target { return }
        detachGesture()
        target.addGestureRecognizer(longPressGesture)
        attachedContainer = target
    }

    func dismissAndDetach() {
        if menuPresented {
            menuPresented = false
            editMenuInteraction?.dismissMenu()
            if Self.activePresenter === self {
                Self.activePresenter = nil
            }
            let notify = onMenuVisibilityChange
            DispatchQueue.main.async { notify?(false) }
        }
        detachGesture()
    }

    private func detachGesture() {
        if let container = attachedContainer {
            container.removeGestureRecognizer(longPressGesture)
            attachedContainer = nil
        }
    }

    private func resolveGestureContainer() -> UIView? {
        var current = superview
        var lastInteractive: UIView?
        while let view = current, !(view is UIWindow) {
            if view is UICollectionViewCell || view is UITableViewCell || view is UIScrollView {
                return view
            }
            if view.isUserInteractionEnabled {
                lastInteractive = view
            }
            current = view.superview
        }
        return lastInteractive ?? superview
    }

    private func isExcludedInteractiveView(_ view: UIView) -> Bool {
        var current: UIView? = view
        while let candidate = current {
            if candidate === attachedContainer { break }
            if candidate is UIControl || candidate is UITextView || candidate is UITextField {
                return true
            }
            if NSStringFromClass(type(of: candidate)).hasPrefix("WK") {
                return true
            }
            current = candidate.superview
        }
        return false
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        guard window != nil, !isHidden, alpha > 0.01, bounds.width > 1, bounds.height > 1 else {
            return false
        }
        guard let touchView = touch.view, !isExcludedInteractiveView(touchView) else {
            return false
        }
        let point = touch.location(in: self)
        return bounds.contains(point)
    }

    @objc private func handleLongPress(_ gesture: UILongPressGestureRecognizer) {
        guard gesture.state == .began, window != nil, let interaction = editMenuInteraction else { return }
        if let previous = Self.activePresenter, previous !== self {
            previous.editMenuInteraction?.dismissMenu()
        }
        let point = gesture.location(in: self)
        let clampedX = min(max(point.x, 12), max(12, bounds.width - 12))
        let clampedY = min(max(point.y, 12), max(12, bounds.height - 12))
        lastSourcePoint = CGPoint(x: clampedX, y: clampedY)
        lastScrollFraction = bounds.height > 1 ? min(max(point.y / bounds.height, 0), 1) : 0
        Haptics.light()
        Self.activePresenter = self
        menuPresented = true
        onMenuVisibilityChange?(true)

        let config = UIEditMenuConfiguration(identifier: nil, sourcePoint: lastSourcePoint)
        config.preferredArrowDirection = .automatic
        interaction.presentEditMenu(with: config)
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        menuFor configuration: UIEditMenuConfiguration,
        suggestedActions: [UIMenuElement]
    ) -> UIMenu? {
        var actions: [UIAction] = []
        let resolvedFull = fullTurnText ?? fullTurnTextProvider?()
        if let full = resolvedFull, !full.isEmpty, full != text {
            actions.append(
                UIAction(title: "复制本段", image: UIImage(systemName: "doc.on.doc")) { [weak self] _ in
                    guard let self else { return }
                    UIPasteboard.general.string = self.text
                    Haptics.light()
                }
            )
            actions.append(
                UIAction(title: "复制整轮", image: UIImage(systemName: "doc.on.doc.fill")) { _ in
                    UIPasteboard.general.string = full
                    Haptics.light()
                }
            )
        } else {
            actions.append(
                UIAction(title: "复制", image: UIImage(systemName: "doc.on.doc")) { [weak self] _ in
                    guard let self else { return }
                    UIPasteboard.general.string = self.text
                    Haptics.light()
                }
            )
        }

        let fraction = lastScrollFraction
        actions.append(
            UIAction(title: "自由选择", image: UIImage(systemName: "text.cursor")) { [weak self] _ in
                guard let self else { return }
                Haptics.light()
                let open = self.onOpenSelection
                interaction.dismissMenu()
                DispatchQueue.main.async {
                    open?(false, fraction)
                }
            }
        )
        actions.append(
            UIAction(title: "全选", image: UIImage(systemName: "selection.pin.in.out")) { [weak self] _ in
                guard let self else { return }
                Haptics.light()
                let open = self.onOpenSelection
                interaction.dismissMenu()
                DispatchQueue.main.async {
                    open?(true, 0)
                }
            }
        )
        return UIMenu(children: actions)
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        targetRectFor configuration: UIEditMenuConfiguration
    ) -> CGRect {
        let height: CGFloat = 18
        let y = min(max(0, lastSourcePoint.y - height * 0.5), max(0, bounds.height - height))
        return CGRect(x: lastSourcePoint.x - 1, y: y, width: 2, height: height)
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        willDismissMenuFor configuration: UIEditMenuConfiguration,
        animator: any UIEditMenuInteractionAnimating
    ) {
        animator.addCompletion { [weak self] in
            guard let self else { return }
            self.menuPresented = false
            if Self.activePresenter === self {
                Self.activePresenter = nil
            }
            self.onMenuVisibilityChange?(false)
        }
    }
}

/// Converts parsed Markdown into a dynamic Light/Dark `NSAttributedString` suitable for native
/// `UITextView` selection (draggable handles, magnifier loupe, native Copy / Select All / Share).
private enum SelectableMarkdownAttributedBuilder {
    private static let headingScales: [CGFloat] = [1.24, 1.14, 1.06, 1.0, 0.95, 0.92]
    private static let bullets = ["•", "◦", "▪"]

    private static let primaryColor = UIColor(LeverTheme.inkPrimary)
    private static let secondaryColor = UIColor(LeverTheme.inkSecondary)
    private static let tertiaryColor = UIColor(LeverTheme.inkTertiary)
    private static let linkColor = UIColor(LeverTheme.syncBlue)
    private static let codeBlockBg = UIColor(LeverTheme.surfaceInset)
    private static let inlineCodeBg = UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor.white.withAlphaComponent(0.11)
            : UIColor.black.withAlphaComponent(0.07)
    }

    static func build(markdown: String, prepared: PreparedMarkdown?) -> NSAttributedString {
        guard let source = prepared?.value, !source.runs.isEmpty else {
            return plainAttributed(markdown)
        }
        // Preserve selectable raw LaTeX/image text instead of emitting opaque U+FFFC attachments.
        for run in source.runs where run.textual.attachment != nil {
            return plainAttributed(markdown)
        }
        let result = NSMutableAttributedString()
        let fullSlice = source[source.startIndex..<source.endIndex]
        appendBlocks(
            from: fullSlice,
            parent: nil,
            into: result,
            baseIndent: 0,
            listDepth: 0,
            textColor: primaryColor,
            compactSpacing: false
        )
        if result.length == 0 {
            return plainAttributed(markdown)
        }
        return result
    }

    private static func plainAttributed(_ text: String) -> NSAttributedString {
        let style = NSMutableParagraphStyle()
        style.lineSpacing = 15 * 0.28
        style.paragraphSpacing = 8
        return NSAttributedString(
            string: text,
            attributes: [
                .font: UIFont.systemFont(ofSize: 15, weight: .regular),
                .foregroundColor: primaryColor,
                .paragraphStyle: style,
            ]
        )
    }

    private static func makeFont(
        size: CGFloat,
        weight: UIFont.Weight,
        monospaced: Bool,
        italic: Bool
    ) -> UIFont {
        let base: UIFont = monospaced
            ? .monospacedSystemFont(ofSize: size, weight: weight)
            : .systemFont(ofSize: size, weight: weight)
        guard italic else { return base }
        var traits = base.fontDescriptor.symbolicTraits
        traits.insert(.traitItalic)
        if let descriptor = base.fontDescriptor.withSymbolicTraits(traits) {
            return UIFont(descriptor: descriptor, size: size)
        }
        return base
    }

    private static func appendNewlineIfNeeded(to output: NSMutableAttributedString) {
        let len = output.length
        if len > 0 && output.mutableString.character(at: len - 1) != 0x0A {
            output.append(NSAttributedString(string: "\n"))
        }
    }

    private static func appendInline(
        _ slice: AttributedSubstring,
        into output: NSMutableAttributedString,
        baseSize: CGFloat,
        baseWeight: UIFont.Weight,
        defaultColor: UIColor,
        paragraphStyle: NSParagraphStyle
    ) {
        for run in slice.runs {
            let chunk = String(slice[run.range].characters)
            guard !chunk.isEmpty else { continue }
            var size = baseSize
            var weight = baseWeight
            var isMonospaced = false
            var isItalic = false
            var attrs: [NSAttributedString.Key: Any] = [
                .foregroundColor: defaultColor,
                .paragraphStyle: paragraphStyle,
            ]

            if let intent = run.inlinePresentationIntent {
                if intent.contains(.code) {
                    size = baseSize * 0.88
                    isMonospaced = true
                    attrs[.backgroundColor] = inlineCodeBg
                }
                if intent.contains(.stronglyEmphasized) {
                    weight = .semibold
                }
                if intent.contains(.emphasized) {
                    isItalic = true
                }
                if intent.contains(.strikethrough) {
                    attrs[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
                }
            }

            attrs[.font] = makeFont(size: size, weight: weight, monospaced: isMonospaced, italic: isItalic)

            if let url = run.link {
                attrs[.link] = url
                attrs[.foregroundColor] = linkColor
            }

            output.append(NSAttributedString(string: chunk, attributes: attrs))
        }
    }

    private static func appendBlocks(
        from content: AttributedSubstring,
        parent: PresentationIntent.IntentType?,
        into output: NSMutableAttributedString,
        baseIndent: CGFloat,
        listDepth: Int,
        textColor: UIColor,
        compactSpacing: Bool,
        leadingMarker: (text: String, font: UIFont, markerIndent: CGFloat)? = nil
    ) {
        let groups = DirectMarkdownBuilder.splitBlockRuns(in: content, parent: parent)
        var pendingMarker = leadingMarker

        for (intent, range) in groups {
            let slice = content[range]
            switch intent?.kind {
            case .paragraph, nil:
                appendNewlineIfNeeded(to: output)
                let style = NSMutableParagraphStyle()
                style.lineSpacing = 15 * 0.28
                style.paragraphSpacing = compactSpacing ? 6 : 10
                style.headIndent = baseIndent
                if let marker = pendingMarker {
                    pendingMarker = nil
                    style.firstLineHeadIndent = marker.markerIndent
                    style.tabStops = [NSTextTab(textAlignment: .left, location: baseIndent)]
                    output.append(
                        NSAttributedString(
                            string: "\(marker.text)\t",
                            attributes: [
                                .font: marker.font,
                                .foregroundColor: textColor,
                                .paragraphStyle: style,
                            ]
                        )
                    )
                } else {
                    style.firstLineHeadIndent = baseIndent
                }
                appendInline(slice, into: output, baseSize: 15, baseWeight: .regular, defaultColor: textColor, paragraphStyle: style)

            case .header(let level):
                appendNewlineIfNeeded(to: output)
                let idx = max(0, min(level - 1, headingScales.count - 1))
                let size = 15 * headingScales[idx]
                let style = NSMutableParagraphStyle()
                style.lineSpacing = size * 0.18
                style.paragraphSpacingBefore = output.length == 0 ? 0 : (level <= 2 ? 10 : 6)
                style.paragraphSpacing = 6
                style.firstLineHeadIndent = baseIndent
                style.headIndent = baseIndent
                pendingMarker = nil
                appendInline(slice, into: output, baseSize: size, baseWeight: .semibold, defaultColor: textColor, paragraphStyle: style)

            case .codeBlock:
                appendNewlineIfNeeded(to: output)
                var code = String(slice.characters)
                if code.hasSuffix("\n") { code.removeLast() }
                let style = NSMutableParagraphStyle()
                style.lineSpacing = 13 * 0.24
                style.paragraphSpacing = 10
                style.firstLineHeadIndent = baseIndent + 10
                style.headIndent = baseIndent + 10
                style.tailIndent = -10
                pendingMarker = nil
                output.append(
                    NSAttributedString(
                        string: code,
                        attributes: [
                            .font: UIFont.monospacedSystemFont(ofSize: 13, weight: .regular),
                            .foregroundColor: primaryColor,
                            .backgroundColor: codeBlockBg,
                            .paragraphStyle: style,
                        ]
                    )
                )

            case .blockQuote:
                appendBlocks(
                    from: slice,
                    parent: intent,
                    into: output,
                    baseIndent: baseIndent + 14,
                    listDepth: listDepth,
                    textColor: secondaryColor,
                    compactSpacing: true
                )

            case .unorderedList:
                let bullet = bullets[max(0, listDepth) % bullets.count]
                let itemGroups = DirectMarkdownBuilder.splitBlockRuns(in: slice, parent: intent)
                let contentIndent = baseIndent + 18
                for (itemIntent, itemRange) in itemGroups {
                    appendBlocks(
                        from: slice[itemRange],
                        parent: itemIntent,
                        into: output,
                        baseIndent: contentIndent,
                        listDepth: listDepth + 1,
                        textColor: textColor,
                        compactSpacing: true,
                        leadingMarker: (bullet, UIFont.systemFont(ofSize: 15, weight: .regular), baseIndent)
                    )
                }

            case .orderedList:
                let itemGroups = DirectMarkdownBuilder.splitBlockRuns(in: slice, parent: intent)
                let maxOrd = itemGroups.enumerated().map { idx, pair -> Int in
                    if case .listItem(let ord) = pair.intent?.kind { return ord }
                    return idx + 1
                }.max() ?? 1
                let digits = max(1, String(maxOrd).count)
                let contentIndent = baseIndent + max(24, CGFloat(digits) * 9 + 14)
                let markerFont = UIFont.monospacedDigitSystemFont(ofSize: 15, weight: .regular)
                for (idx, (itemIntent, itemRange)) in itemGroups.enumerated() {
                    let ord: Int = {
                        if case .listItem(let value) = itemIntent?.kind { return value }
                        return idx + 1
                    }()
                    appendBlocks(
                        from: slice[itemRange],
                        parent: itemIntent,
                        into: output,
                        baseIndent: contentIndent,
                        listDepth: listDepth + 1,
                        textColor: textColor,
                        compactSpacing: true,
                        leadingMarker: ("\(ord).", markerFont, baseIndent)
                    )
                }

            case .table:
                let rows = DirectMarkdownBuilder.splitBlockRuns(in: slice, parent: intent)
                for (rowIntent, rowRange) in rows {
                    appendNewlineIfNeeded(to: output)
                    let isHeader: Bool = {
                        if case .tableHeaderRow = rowIntent?.kind { return true }
                        return false
                    }()
                    let style = NSMutableParagraphStyle()
                    style.lineSpacing = 13.5 * 0.24
                    style.paragraphSpacing = isHeader ? 6 : 4
                    style.firstLineHeadIndent = baseIndent
                    style.headIndent = baseIndent
                    let rowSlice = slice[rowRange]
                    let cells = DirectMarkdownBuilder.splitBlockRuns(in: rowSlice, parent: rowIntent)
                    for (cellIdx, (_, cellRange)) in cells.enumerated() {
                        if cellIdx > 0 {
                            output.append(
                                NSAttributedString(
                                    string: "  |  ",
                                    attributes: [
                                        .font: UIFont.systemFont(ofSize: 13.5, weight: .regular),
                                        .foregroundColor: tertiaryColor,
                                        .paragraphStyle: style,
                                    ]
                                )
                            )
                        }
                        appendInline(
                            rowSlice[cellRange],
                            into: output,
                            baseSize: 13.5,
                            baseWeight: isHeader ? .semibold : .regular,
                            defaultColor: textColor,
                            paragraphStyle: style
                        )
                    }
                }

            case .thematicBreak:
                appendNewlineIfNeeded(to: output)
                let style = NSMutableParagraphStyle()
                style.paragraphSpacingBefore = 4
                style.paragraphSpacing = 8
                style.firstLineHeadIndent = baseIndent
                output.append(
                    NSAttributedString(
                        string: "──────────",
                        attributes: [
                            .font: UIFont.systemFont(ofSize: 13),
                            .foregroundColor: tertiaryColor,
                            .paragraphStyle: style,
                        ]
                    )
                )

            default:
                appendNewlineIfNeeded(to: output)
                let style = NSMutableParagraphStyle()
                style.lineSpacing = 15 * 0.28
                style.paragraphSpacing = compactSpacing ? 6 : 10
                style.firstLineHeadIndent = baseIndent
                style.headIndent = baseIndent
                appendInline(slice, into: output, baseSize: 15, baseWeight: .regular, defaultColor: textColor, paragraphStyle: style)
            }
        }
    }
}

private final class SelectableUITextView: UITextView {
    var onMoveToWindow: (() -> Void)?

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil {
            onMoveToWindow?()
        }
    }
}

private struct SelectableMarkdownTextView: UIViewRepresentable {
    let attributedText: NSAttributedString
    let initialSelectAll: Bool
    let initialScrollFraction: CGFloat
    let selectAllCommandID: Int
    let clearSelectionCommandID: Int
    let onSelectionChange: (String, Bool) -> Void
    let onOpenURL: (URL) -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(onSelectionChange: onSelectionChange, onOpenURL: onOpenURL)
    }

    func makeUIView(context: Context) -> SelectableUITextView {
        let textView = SelectableUITextView()
        textView.isEditable = false
        textView.isSelectable = true
        textView.isScrollEnabled = true
        textView.alwaysBounceVertical = true
        textView.backgroundColor = .clear
        textView.textContainerInset = UIEdgeInsets(top: 22, left: 16, bottom: 28, right: 16)
        textView.textContainer.lineFragmentPadding = 0
        textView.adjustsFontForContentSizeCategory = false
        textView.dataDetectorTypes = []
        textView.linkTextAttributes = [.foregroundColor: UIColor(LeverTheme.syncBlue)]
        textView.delegate = context.coordinator
        textView.attributedText = attributedText
        let coordinator = context.coordinator
        coordinator.lastRenderedText = attributedText
        coordinator.lastSelectAllCommandID = selectAllCommandID
        coordinator.lastClearSelectionCommandID = clearSelectionCommandID
        coordinator.initialSelectAll = initialSelectAll
        coordinator.initialScrollFraction = initialScrollFraction
        textView.onMoveToWindow = { [weak textView, weak coordinator] in
            guard let textView, let coordinator else { return }
            coordinator.applyInitialStateIfNeeded(on: textView)
        }
        return textView
    }

    func updateUIView(_ textView: SelectableUITextView, context: Context) {
        context.coordinator.onSelectionChange = onSelectionChange
        context.coordinator.onOpenURL = onOpenURL
        context.coordinator.initialSelectAll = initialSelectAll
        context.coordinator.initialScrollFraction = initialScrollFraction

        if !context.coordinator.lastRenderedText.isEqual(to: attributedText) {
            let previousSelection = textView.selectedRange
            let wasAllSelected = context.coordinator.lastRenderedText.length > 0
                && previousSelection.location == 0
                && previousSelection.length == context.coordinator.lastRenderedText.length
            textView.attributedText = attributedText
            context.coordinator.lastRenderedText = attributedText
            if wasAllSelected {
                textView.selectedRange = NSRange(location: 0, length: attributedText.length)
                context.coordinator.emitSelection(from: textView)
            }
        }

        context.coordinator.applyInitialStateIfNeeded(on: textView)

        if context.coordinator.lastSelectAllCommandID != selectAllCommandID {
            context.coordinator.lastSelectAllCommandID = selectAllCommandID
            if textView.attributedText.length > 0 {
                textView.becomeFirstResponder()
                textView.selectAll(nil)
                context.coordinator.emitSelection(from: textView)
            }
        }

        if context.coordinator.lastClearSelectionCommandID != clearSelectionCommandID {
            context.coordinator.lastClearSelectionCommandID = clearSelectionCommandID
            textView.selectedRange = NSRange(location: 0, length: 0)
            textView.resignFirstResponder()
            context.coordinator.emitSelection(from: textView)
        }
    }

    final class Coordinator: NSObject, UITextViewDelegate {
        var onSelectionChange: (String, Bool) -> Void
        var onOpenURL: (URL) -> Void
        var lastRenderedText = NSAttributedString()
        var didApplyInitialState = false
        var initialSelectAll = false
        var initialScrollFraction: CGFloat = 0
        var lastSelectAllCommandID = 0
        var lastClearSelectionCommandID = 0
        private var lastReportedText = ""
        private var lastReportedAll = false

        init(
            onSelectionChange: @escaping (String, Bool) -> Void,
            onOpenURL: @escaping (URL) -> Void
        ) {
            self.onSelectionChange = onSelectionChange
            self.onOpenURL = onOpenURL
        }

        func applyInitialStateIfNeeded(on textView: UITextView) {
            guard !didApplyInitialState, textView.window != nil else { return }
            didApplyInitialState = true
            let length = textView.attributedText?.length ?? 0
            if initialSelectAll && length > 0 {
                textView.selectedRange = NSRange(location: 0, length: length)
                emitSelection(from: textView)
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.28) { [weak textView, weak self] in
                    guard let textView, textView.window != nil, textView.attributedText.length > 0 else { return }
                    textView.becomeFirstResponder()
                    textView.selectAll(nil)
                    self?.emitSelection(from: textView)
                }
            } else if initialScrollFraction > 0.05 {
                let fraction = initialScrollFraction
                DispatchQueue.main.async { [weak textView] in
                    guard let textView, textView.window != nil else { return }
                    textView.layoutIfNeeded()
                    let maxOffset = max(0, textView.contentSize.height - textView.bounds.height + textView.adjustedContentInset.bottom)
                    guard maxOffset > 20 else { return }
                    let targetY = min(max(0, fraction * textView.contentSize.height - textView.bounds.height * 0.35), maxOffset)
                    textView.setContentOffset(CGPoint(x: 0, y: targetY), animated: false)
                }
            }
        }

        func emitSelection(from textView: UITextView) {
            let fullNSString = (textView.attributedText?.string ?? "") as NSString
            let range = textView.selectedRange
            let validLength = range.location != NSNotFound
                && range.length > 0
                && range.location + range.length <= fullNSString.length
            let selected = validLength ? fullNSString.substring(with: range) : ""
            let isAll = fullNSString.length > 0 && validLength && range.location == 0 && range.length == fullNSString.length
            guard selected != lastReportedText || isAll != lastReportedAll else { return }
            lastReportedText = selected
            lastReportedAll = isAll
            let callback = onSelectionChange
            DispatchQueue.main.async {
                callback(selected, isAll)
            }
        }

        func textViewDidChangeSelection(_ textView: UITextView) {
            emitSelection(from: textView)
        }

        func textView(
            _ textView: UITextView,
            primaryActionFor textItem: UITextItem,
            defaultAction: UIAction
        ) -> UIAction? {
            if case .link(let url) = textItem.content {
                return UIAction { [weak self] _ in
                    self?.onOpenURL(url)
                }
            }
            return defaultAction
        }
    }
}

/// Dedicated sheet backed by native `UITextView` for smooth cross-block text selection,
/// draggable handles, magnifier loupe, and full native + toolbar `全选` support without
/// attaching `UITextInteraction` overlays to every cell inside the main scrolling timeline.
private struct SelectableMarkdownSheet: View {
    let markdown: String
    let streaming: Bool
    var initialSelectAll: Bool = false
    var initialScrollFraction: CGFloat = 0

    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var parentOpenURL
    @State private var prepared: PreparedMarkdown?
    @State private var cachedAttributed: NSAttributedString
    @State private var selectedText = ""
    @State private var isAllSelected = false
    @State private var selectAllCommandID = 0
    @State private var clearSelectionCommandID = 0
    @State private var copied = false
    @State private var copyResetTask: Task<Void, Never>?
    @State private var webURL: PresentedWebURL?
    @State private var selectedDetent: PresentationDetent

    init(
        markdown: String,
        streaming: Bool,
        initialSelectAll: Bool = false,
        initialScrollFraction: CGFloat = 0
    ) {
        self.markdown = markdown
        self.streaming = streaming
        self.initialSelectAll = initialSelectAll
        self.initialScrollFraction = initialScrollFraction
        let cached = streaming
            ? CachedMarkdownParser.shared.cachedStreaming(for: markdown)
            : CachedMarkdownParser.shared.cached(markdown)
        _prepared = State(initialValue: cached)
        _cachedAttributed = State(initialValue: SelectableMarkdownAttributedBuilder.build(markdown: markdown, prepared: cached))
        let isLong = markdown.utf8.count >= 400 || markdown.utf8.reduce(0) { $0 + ($1 == 0x0A ? 1 : 0) } >= 8
        _selectedDetent = State(initialValue: isLong ? .large : .medium)
    }

    private var hasPartialOrFullSelection: Bool {
        !selectedText.isEmpty
    }

    private var copyButtonTitle: String {
        if copied { return "已复制" }
        return "复制"
    }

    private var copyAccessibilityLabel: String {
        if copied { return "已复制" }
        return hasPartialOrFullSelection ? "复制所选文本" : "复制全文"
    }

    private var sheetTitle: String {
        if hasPartialOrFullSelection {
            return "已选 \(selectedText.count) 字"
        }
        return "选择文本"
    }

    var body: some View {
        NavigationStack {
            SelectableMarkdownTextView(
                attributedText: cachedAttributed,
                initialSelectAll: initialSelectAll,
                initialScrollFraction: initialScrollFraction,
                selectAllCommandID: selectAllCommandID,
                clearSelectionCommandID: clearSelectionCommandID,
                onSelectionChange: { selected, all in
                    selectedText = selected
                    isAllSelected = all
                },
                onOpenURL: { url in
                    if case .web(let validURL) = ChatLinkResolver.classify(url),
                       let presented = PresentedWebURL(url: validURL) {
                        webURL = presented
                        return
                    }
                    dismiss()
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.32) {
                        parentOpenURL(url)
                    }
                }
            )
            .background(LeverTheme.canvas)
            .navigationTitle(sheetTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button(isAllSelected ? "取消" : "全选") {
                        Haptics.light()
                        if isAllSelected {
                            clearSelectionCommandID += 1
                        } else {
                            selectAllCommandID += 1
                        }
                    }
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .accessibilityLabel(isAllSelected ? "取消全选" : "全选文本")
                }
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button(copyButtonTitle) {
                        UIPasteboard.general.string = hasPartialOrFullSelection ? selectedText : markdown
                        Haptics.light()
                        copied = true
                        copyResetTask?.cancel()
                        copyResetTask = Task { @MainActor in
                            try? await Task.sleep(for: .seconds(1.5))
                            guard !Task.isCancelled else { return }
                            copied = false
                        }
                    }
                    .foregroundStyle(copied ? LeverTheme.runningEmerald : LeverTheme.inkPrimary)
                    .accessibilityLabel(copyAccessibilityLabel)

                    Button("完成") { dismiss() }
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
        }
        .presentationDetents([.medium, .large], selection: $selectedDetent)
        .presentationDragIndicator(.visible)
        .task(id: markdown) {
            if let current = prepared, current.source == markdown {
                return
            }
            if let result = try? await CachedMarkdownParser.shared.prepare(markdown, streaming: streaming),
               !Task.isCancelled {
                prepared = result
                cachedAttributed = SelectableMarkdownAttributedBuilder.build(markdown: markdown, prepared: result)
            }
        }
        .onDisappear {
            copyResetTask?.cancel()
        }
        .inAppWebSheet(url: $webURL)
    }
}

// MARK: - Unified Lever Monochrome Textual Style

struct LeverStructuredTextStyle: StructuredText.Style {
    let isUserBubble: Bool

    var inlineStyle: InlineStyle {
        InlineStyle()
            .code(
                .monospaced,
                .fontScale(0.88),
                .backgroundColor(isUserBubble ? LeverTheme.userBubbleCodeBg : Color.primary.opacity(0.08))
            )
            .strong(.fontWeight(.semibold))
            .link(.foregroundColor(isUserBubble ? LeverTheme.userBubbleLink : LeverTheme.syncBlue))
    }

    var headingStyle: LeverHeadingStyle { LeverHeadingStyle() }
    var paragraphStyle: LeverParagraphStyle { LeverParagraphStyle(compact: isUserBubble) }
    var blockQuoteStyle: LeverBlockQuoteStyle { LeverBlockQuoteStyle(isUserBubble: isUserBubble) }
    var codeBlockStyle: LeverCodeBlockStyle { LeverCodeBlockStyle(isUserBubble: isUserBubble) }
    var listItemStyle: StructuredText.DefaultListItemStyle { .default }
    var unorderedListMarker: StructuredText.HierarchicalSymbolListMarker { .hierarchical(.disc, .circle, .square) }
    var orderedListMarker: StructuredText.DecimalListMarker { .decimal }
    var tableStyle: LeverTableStyle { LeverTableStyle(isUserBubble: isUserBubble) }
    var tableCellStyle: LeverTableCellStyle { LeverTableCellStyle(isUserBubble: isUserBubble) }
    var thematicBreakStyle: LeverThematicBreakStyle { LeverThematicBreakStyle(isUserBubble: isUserBubble) }
}

struct LeverThematicBreakStyle: StructuredText.ThematicBreakStyle {
    let isUserBubble: Bool

    func makeBody(configuration: Configuration) -> some View {
        if isUserBubble {
            Rectangle()
                .fill(LeverTheme.userBubbleTableDivider)
                .frame(height: 1)
                .textual.blockSpacing(.fontScaled(top: 1.2, bottom: 1.2))
        } else {
            StructuredText.DividerThematicBreakStyle.divider.makeBody(configuration: configuration)
        }
    }
}

struct LeverParagraphStyle: StructuredText.ParagraphStyle {
    let compact: Bool

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .textual.lineSpacing(.fontScaled(0.28))
            .textual.blockSpacing(.init(top: 0, bottom: compact ? 6 : 10))
    }
}

struct LeverHeadingStyle: StructuredText.HeadingStyle {
    private static let scales: [CGFloat] = [1.24, 1.14, 1.06, 1.0, 0.95, 0.92]

    func makeBody(configuration: Configuration) -> some View {
        let idx = max(0, min(configuration.headingLevel - 1, Self.scales.count - 1))
        configuration.label
            .textual.fontScale(Self.scales[idx])
            .fontWeight(.semibold)
            .textual.lineSpacing(.fontScaled(0.18))
            .textual.blockSpacing(.init(top: configuration.headingLevel <= 2 ? 12 : 8, bottom: 6))
    }
}

struct LeverBlockQuoteStyle: StructuredText.BlockQuoteStyle {
    let isUserBubble: Bool

    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .top, spacing: 10) {
            RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                .fill(isUserBubble ? LeverTheme.userBubbleInk.opacity(0.45) : LeverTheme.hairlineStrong)
                .frame(width: 3)
            configuration.label
                .foregroundStyle(isUserBubble ? LeverTheme.userBubbleInk.opacity(0.86) : LeverTheme.inkSecondary)
        }
        .textual.blockSpacing(.init(top: 2, bottom: 10))
    }
}

struct LeverCodeBlockStyle: StructuredText.CodeBlockStyle {
    let isUserBubble: Bool

    func makeBody(configuration: Configuration) -> some View {
        LeverCodeBlockBody(configuration: configuration, isUserBubble: isUserBubble)
            .textual.blockSpacing(.init(top: 4, bottom: 12))
    }
}

private struct LeverCodeBlockBody: View {
    let configuration: StructuredText.CodeBlockStyleConfiguration
    let isUserBubble: Bool
    @State private var copied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(languageLabel)
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Spacer()
                Button {
                    configuration.codeBlock.copyToPasteboard()
                    Haptics.light()
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                        copied = false
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(.system(size: 10.5, weight: .medium))
                        Text(copied ? "已复制" : "复制")
                            .font(.system(size: 11, weight: .medium))
                    }
                    .foregroundStyle(copied ? LeverTheme.runningEmerald : LeverTheme.inkSecondary)
                }
                .buttonStyle(.plain)
            }
            .padding(.horizontal, 11)
            .padding(.vertical, 7)
            .background(LeverTheme.surfacePill.opacity(0.68))

            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)

            Overflow { state in
                configuration.label
                    .textual.lineSpacing(.fontScaled(0.24))
                    .textual.fontScale(0.84)
                    .monospaced()
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: true, vertical: true)
                    .frame(minWidth: state.containerWidth, alignment: .leading)
                    .padding(11)
            }
        }
        .background(isUserBubble ? LeverTheme.surfaceElevated : LeverTheme.surfaceInset)
        .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 11, style: .continuous)
                .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
        )
    }

    private var languageLabel: String {
        let trimmed = (configuration.languageHint ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "code" : trimmed
    }
}

private struct LeverTableCellMaxWidthKey: EnvironmentKey {
    static let defaultValue: CGFloat = 234
}

private extension EnvironmentValues {
    var leverTableCellMaxWidth: CGFloat {
        get { self[LeverTableCellMaxWidthKey.self] }
        set { self[LeverTableCellMaxWidthKey.self] = newValue }
    }
}

/// Bounds each table cell's width inside a horizontal scroll container so short columns stay
/// compact while long prose cells wrap cleanly instead of stretching into a single wide ribbon.
private struct BoundedTableCellLayout: Layout {
    let minWidth: CGFloat
    let maxWidth: CGFloat

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        guard let subview = subviews.first else { return .zero }
        let ideal = subview.sizeThatFits(.unspecified)
        let boundedIdeal = min(max(ideal.width, minWidth), maxWidth)

        let targetWidth: CGFloat
        if let proposedWidth = proposal.width, proposedWidth.isFinite {
            if proposedWidth <= 0 {
                targetWidth = min(ideal.width, minWidth)
            } else {
                targetWidth = min(proposedWidth, maxWidth)
            }
        } else {
            targetWidth = boundedIdeal
        }

        let fitted = subview.sizeThatFits(
            ProposedViewSize(width: targetWidth, height: proposal.height)
        )
        let width: CGFloat
        if let proposedWidth = proposal.width, proposedWidth.isFinite {
            width = min(max(fitted.width, min(minWidth, proposedWidth)), maxWidth)
        } else {
            width = max(fitted.width, minWidth)
        }
        return CGSize(width: width, height: fitted.height)
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        guard let subview = subviews.first else { return }
        subview.place(
            at: bounds.origin,
            anchor: .topLeading,
            proposal: ProposedViewSize(width: bounds.width, height: bounds.height)
        )
    }
}

struct LeverTableCellStyle: StructuredText.TableCellStyle {
    let isUserBubble: Bool
    @Environment(\.leverTableCellMaxWidth) private var maxCellWidth

    func makeBody(configuration: Configuration) -> some View {
        BoundedTableCellLayout(minWidth: 44, maxWidth: maxCellWidth) {
            configuration.label
                .font(.system(size: 12.5, weight: configuration.row == 0 ? .semibold : .regular))
                .monospacedDigit()
                .foregroundStyle(
                    isUserBubble
                        ? LeverTheme.userBubbleInk.opacity(configuration.row == 0 ? 1.0 : 0.90)
                        : (configuration.row == 0 ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                )
                .textual.lineSpacing(.fontScaled(0.24))
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
        }
    }
}

struct LeverTableStyle: StructuredText.TableStyle {
    let isUserBubble: Bool
    private static let borderWidth: CGFloat = 0.5

    func makeBody(configuration: Configuration) -> some View {
        Overflow { state in
            // Bound individual cells rather than capping total table width so multi-column
            // tables stay readable and scroll horizontally instead of crushing columns.
            let cellMaxWidth = min(max((state.containerWidth ?? 360) * 0.65, 210), 280)
            configuration.label
                .environment(\.leverTableCellMaxWidth, cellMaxWidth)
                .fixedSize(horizontal: false, vertical: true)
                .frame(minWidth: state.containerWidth, alignment: .leading)
                .textual.tableBackground { layout in
                    Canvas { context, _ in
                        if layout.numberOfRows > 0 {
                            let headerFill = isUserBubble ? LeverTheme.userBubbleTableHeader : LeverTheme.surfaceInset
                            context.fill(
                                Path(layout.rowBounds(0).integral),
                                with: .style(headerFill)
                            )
                        }
                    }
                }
                .textual.tableOverlay { layout in
                    Canvas { context, _ in
                        let lineColor = isUserBubble ? LeverTheme.userBubbleTableDivider : LeverTheme.hairline
                        for divider in layout.dividers() {
                            context.fill(
                                Path(divider),
                                with: .style(lineColor)
                            )
                        }
                    }
                }
                .padding(Self.borderWidth)
                .background(isUserBubble ? LeverTheme.userBubbleTableBg : LeverTheme.surface)
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .strokeBorder(isUserBubble ? LeverTheme.userBubbleTableBorder : LeverTheme.hairlineStrong, lineWidth: Self.borderWidth)
                )
        }
        .textual.tableCellSpacing(horizontal: Self.borderWidth, vertical: Self.borderWidth)
        .textual.blockSpacing(.init(top: 4, bottom: 12))
    }
}
