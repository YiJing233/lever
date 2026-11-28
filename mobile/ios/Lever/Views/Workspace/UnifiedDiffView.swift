import SwiftUI
import UIKit

/// Crisp native monochrome + semantic-accent Unified Diff renderer with old/new line numbers,
/// hunk headers, horizontal scroll, and copy support. Shared by Workspace Changes & Run Changes.
struct UnifiedDiffView: View {
    let patch: String
    let emptyMessage: String

    @State private var copied = false

    init(patch: String, emptyMessage: String = "没有可显示的差异内容") {
        self.patch = patch
        self.emptyMessage = emptyMessage
    }

    private struct DiffLine: Identifiable {
        enum Kind {
            case meta
            case hunk
            case addition
            case deletion
            case context
        }

        let id: Int
        let kind: Kind
        let oldNumber: Int?
        let newNumber: Int?
        let text: String
    }

    private var parsedLines: [DiffLine] {
        let rawLines = patch
            .replacingOccurrences(of: "\r\n", with: "\n")
            .components(separatedBy: "\n")
        var result: [DiffLine] = []
        result.reserveCapacity(rawLines.count)
        var oldLine = 0
        var newLine = 0
        var inHunk = false

        for (idx, line) in rawLines.enumerated() {
            if idx == rawLines.count - 1 && line.isEmpty { continue }

            if line.hasPrefix("@@") {
                inHunk = true
                if let parsed = Self.parseHunkHeader(line) {
                    oldLine = parsed.oldStart
                    newLine = parsed.newStart
                }
                result.append(DiffLine(id: idx, kind: .hunk, oldNumber: nil, newNumber: nil, text: line))
            } else if !inHunk || line.hasPrefix("diff --git ") || line.hasPrefix("index ") || line.hasPrefix("--- ") || line.hasPrefix("+++ ") || line.hasPrefix("\\ No newline") {
                result.append(DiffLine(id: idx, kind: .meta, oldNumber: nil, newNumber: nil, text: line))
            } else if line.hasPrefix("+") {
                result.append(DiffLine(id: idx, kind: .addition, oldNumber: nil, newNumber: newLine, text: line))
                newLine += 1
            } else if line.hasPrefix("-") {
                result.append(DiffLine(id: idx, kind: .deletion, oldNumber: oldLine, newNumber: nil, text: line))
                oldLine += 1
            } else {
                result.append(DiffLine(id: idx, kind: .context, oldNumber: oldLine, newNumber: newLine, text: line))
                oldLine += 1
                newLine += 1
            }
        }
        return result
    }

    var body: some View {
        let lines = parsedLines
        if lines.isEmpty {
            VStack(spacing: 8) {
                Image(systemName: "checkmark.circle")
                    .font(.system(size: 28, weight: .light))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Text(emptyMessage)
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkSecondary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .padding(32)
            .background(LeverTheme.canvas)
        } else {
            ScrollView([.vertical, .horizontal]) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(lines) { line in
                        diffRow(line)
                    }
                }
                .padding(.vertical, 8)
                .frame(minWidth: UIScreen.main.bounds.width, alignment: .leading)
            }
            .background(LeverTheme.surface)
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        UIPasteboard.general.string = patch
                        Haptics.light()
                        copied = true
                        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                            copied = false
                        }
                    } label: {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(.system(size: 14, weight: .medium))
                            .foregroundStyle(copied ? LeverTheme.runningEmerald : LeverTheme.inkPrimary)
                    }
                    .accessibilityLabel("复制补丁")
                }
            }
        }
    }

    private func diffRow(_ line: DiffLine) -> some View {
        HStack(alignment: .top, spacing: 0) {
            if line.kind == .hunk {
                Text(line.text)
                    .font(.system(size: 11.5, weight: .medium, design: .monospaced))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 5)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(LeverTheme.surfaceInset)
            } else if line.kind == .meta {
                Text(line.text)
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(LeverTheme.inkTertiary)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 2)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                HStack(spacing: 4) {
                    Text(line.oldNumber.map(String.init) ?? "")
                        .frame(width: 34, alignment: .trailing)
                    Text(line.newNumber.map(String.init) ?? "")
                        .frame(width: 34, alignment: .trailing)
                }
                .font(.system(size: 10.5, design: .monospaced).monospacedDigit())
                .foregroundStyle(LeverTheme.inkTertiary)
                .padding(.leading, 6)
                .padding(.trailing, 8)
                .padding(.vertical, 2)

                Text(verbatim: line.text.isEmpty ? " " : line.text)
                    .font(.system(size: 12.5, design: .monospaced))
                    .foregroundStyle(lineForeground(line.kind))
                    .fixedSize(horizontal: true, vertical: false)
                    .padding(.trailing, 14)
                    .padding(.vertical, 2)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(lineBackground(line.kind))
    }

    private func lineBackground(_ kind: DiffLine.Kind) -> Color {
        switch kind {
        case .addition: return LeverTheme.runningEmeraldSoft
        case .deletion: return LeverTheme.unreadRed.opacity(0.11)
        case .hunk: return LeverTheme.surfaceInset
        case .meta, .context: return .clear
        }
    }

    private func lineForeground(_ kind: DiffLine.Kind) -> Color {
        switch kind {
        case .addition: return LeverTheme.inkPrimary
        case .deletion: return LeverTheme.inkPrimary
        case .hunk: return LeverTheme.inkSecondary
        case .meta: return LeverTheme.inkTertiary
        case .context: return LeverTheme.inkSecondary
        }
    }

    private static func parseHunkHeader(_ line: String) -> (oldStart: Int, newStart: Int)? {
        // Format: @@ -oldStart[,oldCount] +newStart[,newCount] @@
        guard let minus = line.range(of: "-"),
              let plus = line.range(of: "+", range: minus.upperBound..<line.endIndex) else {
            return nil
        }
        let oldPart = line[minus.upperBound..<plus.lowerBound].trimmingCharacters(in: .whitespaces)
        let newPart = line[plus.upperBound...].prefix { $0.isNumber || $0 == "," }
        let oldStart = Int(oldPart.split(separator: ",").first ?? "") ?? 1
        let newStart = Int(newPart.split(separator: ",").first ?? "") ?? 1
        return (oldStart, newStart)
    }
}
