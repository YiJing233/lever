import Foundation

enum StreamingMarkdownNormalizer {
    private enum Delim: Equatable {
        case star1, star2, star3
        case under1, under2, under3
        case tilde2

        var string: String {
            switch self {
            case .star1: return "*"
            case .star2: return "**"
            case .star3: return "***"
            case .under1: return "_"
            case .under2: return "__"
            case .under3: return "___"
            case .tilde2: return "~~"
            }
        }
    }

    /// Complete only the display copy. Ignore delimiters inside literal code.
    static func normalize(_ source: String) -> String {
        var fence: (marker: Character, count: Int)?
        var inlineCode = 0
        var math = false
        var emphasis: [Delim] = []
        var linkStart: String.Index?
        var linkDepth = 0
        var lineStart = true
        var i = source.startIndex
        while i < source.endIndex {
            let c = source[i], next = source.index(after: i)
            if c == "\n" || c == "\r\n" { lineStart = true; i = next; continue }
            if lineStart && (c == " " || c == "\t") { i = next; continue }
            let atStart = lineStart
            lineStart = false
            if c == "\u{60}" || c == "~" {
                var end = next
                var count = 1
                while end < source.endIndex, source[end] == c { count += 1; end = source.index(after: end) }
                if atStart && count >= 3 && inlineCode == 0 {
                    if let open = fence {
                        if open.marker == c && count >= open.count { fence = nil }
                    } else { fence = (c, count) }
                } else if fence == nil && c == "\u{60}" {
                    if inlineCode == 0 { inlineCode = count } else if inlineCode == count { inlineCode = 0 }
                } else if fence == nil && inlineCode == 0 && c == "~" && count == 2 {
                    if emphasis.last == .tilde2 { emphasis.removeLast() } else { emphasis.append(.tilde2) }
                }
                i = end
                continue
            }
            guard fence == nil && inlineCode == 0 else { i = next; continue }
            if c == "\\" { i = next < source.endIndex ? source.index(after: next) : next; continue }
            if c == "$" && next < source.endIndex && source[next] == "$" {
                math.toggle(); i = source.index(after: next); continue
            }
            guard !math else { i = next; continue }
            if linkDepth > 0 {
                if c == "(" { linkDepth += 1 }
                if c == ")" { linkDepth -= 1; if linkDepth == 0 { linkStart = nil } }
            } else if c == "]" && next < source.endIndex && source[next] == "(" {
                linkStart = next; linkDepth = 1; i = source.index(after: next); continue
            } else if c == "*" || c == "_" {
                var end = next
                var count = 1
                while end < source.endIndex && source[end] == c { count += 1; end = source.index(after: end) }
                if count <= 3 {
                    let delim: Delim = (c == "*")
                        ? (count == 1 ? .star1 : (count == 2 ? .star2 : .star3))
                        : (count == 1 ? .under1 : (count == 2 ? .under2 : .under3))
                    let previous = i == source.startIndex ? nil : source[source.index(before: i)]
                    if emphasis.last == delim, previous?.isWhitespace == false {
                        emphasis.removeLast()
                    } else if end < source.endIndex, !source[end].isWhitespace,
                              c != "_" || previous?.isLetter != true {
                        emphasis.append(delim)
                    }
                }
                i = end; continue
            }
            i = next
        }
        if linkStart == nil && fence == nil && inlineCode == 0 && !math && emphasis.isEmpty {
            return source
        }
        var result = linkStart.map { String(source[..<$0]) } ?? source
        if let fence { result += "\n" + String(repeating: fence.marker, count: fence.count) }
        if inlineCode > 0 { result += String(repeating: "\u{60}", count: inlineCode) }
        if math { result += "\n$$" }
        for d in emphasis.reversed() {
            result += d.string
        }
        return result
    }
}

/// Splits a streaming Markdown chunk into immutable completed top-level blocks (`stable`)
/// plus the single actively growing `tail` block so each streaming delta only normalizes,
/// parses, and re-renders the small tail block instead of the entire accumulated document.
///
/// Also isolates GFM tables, math blocks, and inline images to their own block so a single
/// table/image/formula never degrades the rest of the message out of `DirectMarkdownBlocksView`.
enum StreamingMarkdownBlockSplitter {
    struct SplitResult: Equatable {
        let stable: [String]
        let tail: String
    }

    static func split(_ source: String) -> SplitResult {
        guard source.contains("\n\n") || source.contains("\r\n\r\n") else {
            return SplitResult(stable: [], tail: source)
        }

        // Preserve full-document parsing if reference link definitions (`[id]: url`) appear,
        // since blocks may reference labels declared elsewhere in the message.
        let bytes = source.utf8
        if bytes.contains(0x5D) && bytes.contains(0x3A) && source.contains("]:") {
            if hasReferenceLinkDefinition(in: source) {
                return SplitResult(stable: [], tail: source)
            }
        }

        var blocks: [String] = []
        var blockStart = source.startIndex
        var fenceChar: UInt8 = 0
        var fenceLen = 0
        var inDisplayMath = false
        var sawNonBlankInBlock = false
        var sawBlankAfterContent = false
        var lastContentEnd = source.startIndex

        let utf8 = source.utf8
        var lineStart = utf8.startIndex
        while lineStart < utf8.endIndex {
            var lineEnd = lineStart
            while lineEnd < utf8.endIndex && utf8[lineEnd] != 0x0A {
                lineEnd = utf8.index(after: lineEnd)
            }
            var contentEnd = lineEnd
            if contentEnd > lineStart {
                let before = utf8.index(before: contentEnd)
                if utf8[before] == 0x0D {
                    contentEnd = before
                }
            }
            let nextLineStart = lineEnd < utf8.endIndex ? utf8.index(after: lineEnd) : utf8.endIndex
            let line = source[lineStart..<contentEnd]

            let trimmedLead = dropLeadingSpaces(line)
            let isBlank = trimmedLead.isEmpty

            if isBlank {
                if fenceChar == 0 && !inDisplayMath && sawNonBlankInBlock && !sawBlankAfterContent {
                    sawBlankAfterContent = true
                }
                lineStart = nextLineStart
                continue
            }

            // A non-blank line arrived after a blank separator outside fences/math.
            // Check whether it continues an indented nested list/blockquote paragraph.
            if sawBlankAfterContent && fenceChar == 0 && !inDisplayMath {
                let indentCols = leadingIndentColumns(line)
                if indentCols < 2 {
                    let slice = source[blockStart..<lastContentEnd]
                    if !slice.isEmpty {
                        blocks.append(String(slice))
                    }
                    blockStart = lineStart
                    sawNonBlankInBlock = false
                }
                sawBlankAfterContent = false
            }

            if !sawNonBlankInBlock {
                blockStart = lineStart
                sawNonBlankInBlock = true
            }
            lastContentEnd = contentEnd

            // Update fence / display-math state from this line.
            let lineIndent = leadingIndentColumns(line)
            if fenceChar != 0 {
                if lineIndent <= 3, isClosingFence(trimmedLead, marker: fenceChar, minLen: fenceLen) {
                    fenceChar = 0
                    fenceLen = 0
                }
            } else if lineIndent <= 3, let opened = openingFence(trimmedLead) {
                fenceChar = opened.marker
                fenceLen = opened.length
            } else if trimmedLead.hasPrefix("$$") {
                let afterOpen = trimmedLead.dropFirst(2)
                if inDisplayMath {
                    inDisplayMath = false
                } else if !afterOpen.contains("$$") {
                    inDisplayMath = true
                }
            }

            lineStart = nextLineStart
        }

        guard !blocks.isEmpty else {
            return SplitResult(stable: [], tail: source)
        }
        let tailSlice = sawNonBlankInBlock ? source[blockStart..<lastContentEnd] : ""[...]
        if tailSlice.isEmpty, let last = blocks.popLast() {
            return SplitResult(stable: blocks, tail: last)
        }
        return SplitResult(stable: blocks, tail: String(tailSlice))
    }

    private static func dropLeadingSpaces(_ line: Substring) -> Substring {
        var idx = line.startIndex
        while idx < line.endIndex {
            let ch = line[idx]
            if ch == " " || ch == "\t" {
                idx = line.index(after: idx)
            } else {
                break
            }
        }
        return line[idx...]
    }

    private static func leadingIndentColumns(_ line: Substring) -> Int {
        var cols = 0
        for b in line.utf8 {
            if b == 0x20 { cols += 1 }
            else if b == 0x09 { cols += 4 }
            else { break }
        }
        return cols
    }

    private static func openingFence(_ trimmed: Substring) -> (marker: UInt8, length: Int)? {
        let utf8 = trimmed.utf8
        guard let first = utf8.first, first == 0x60 || first == 0x7E else { return nil }
        var count = 0
        var idx = utf8.startIndex
        while idx < utf8.endIndex && utf8[idx] == first {
            count += 1
            idx = utf8.index(after: idx)
        }
        guard count >= 3 else { return nil }
        if first == 0x60 {
            // Backtick info strings cannot contain backticks (otherwise it's inline code).
            var scan = idx
            while scan < utf8.endIndex {
                if utf8[scan] == 0x60 { return nil }
                scan = utf8.index(after: scan)
            }
        }
        return (first, count)
    }

    private static func isClosingFence(_ trimmed: Substring, marker: UInt8, minLen: Int) -> Bool {
        let utf8 = trimmed.utf8
        var count = 0
        var idx = utf8.startIndex
        while idx < utf8.endIndex && utf8[idx] == marker {
            count += 1
            idx = utf8.index(after: idx)
        }
        guard count >= minLen else { return false }
        while idx < utf8.endIndex {
            let b = utf8[idx]
            if b != 0x20 && b != 0x09 { return false }
            idx = utf8.index(after: idx)
        }
        return true
    }

    private static func hasReferenceLinkDefinition(in source: String) -> Bool {
        var found = false
        var fenceChar: UInt8 = 0
        var fenceLen = 0
        source.enumerateLines { line, stop in
            let sub = line[...]
            let trimmed = dropLeadingSpaces(sub)
            let indent = leadingIndentColumns(sub)
            if fenceChar != 0 {
                if indent <= 3, isClosingFence(trimmed, marker: fenceChar, minLen: fenceLen) {
                    fenceChar = 0
                    fenceLen = 0
                }
                return
            }
            if indent <= 3, let opened = openingFence(trimmed) {
                fenceChar = opened.marker
                fenceLen = opened.length
                return
            }
            if indent <= 3, trimmed.hasPrefix("["), let close = trimmed.range(of: "]:") {
                let after = trimmed[close.upperBound...]
                if after.isEmpty || after.first == " " || after.first == "\t" {
                    found = true
                    stop = true
                }
            }
        }
        return found
    }
}
