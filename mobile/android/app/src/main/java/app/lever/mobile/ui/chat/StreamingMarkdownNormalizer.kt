package app.lever.mobile.ui.chat

/**
 * Exact Kotlin port of iOS StreamingMarkdownNormalizer.swift:
 * linear O(N) stateless closer for unclosed code fences, inline code,
 * emphasis markers, block math `$$`, and dangling link tails during active streaming.
 */
object StreamingMarkdownNormalizer {
    fun normalize(source: String): String {
        if (source.isEmpty()) return source
        var fenceMarker: Char? = null
        var fenceCount = 0
        var inlineCode = 0
        var math = false
        val emphasis = mutableListOf<String>()
        var linkStart: Int? = null
        var linkDepth = 0
        var lineStart = true

        var i = 0
        val n = source.length
        while (i < n) {
            val c = source[i]
            val next = i + 1
            if (c == '\n') {
                lineStart = true
                i = next
                continue
            }
            if (lineStart && (c == ' ' || c == '\t')) {
                i = next
                continue
            }
            val atStart = lineStart
            lineStart = false

            if (c == '`' || c == '~') {
                var end = next
                var count = 1
                while (end < n && source[end] == c) {
                    count++
                    end++
                }
                if (atStart && count >= 3 && inlineCode == 0) {
                    if (fenceMarker != null) {
                        if (fenceMarker == c && count >= fenceCount) {
                            fenceMarker = null
                            fenceCount = 0
                        }
                    } else {
                        fenceMarker = c
                        fenceCount = count
                    }
                } else if (fenceMarker == null && c == '`') {
                    if (inlineCode == 0) inlineCode = count else if (inlineCode == count) inlineCode = 0
                } else if (fenceMarker == null && inlineCode == 0 && c == '~' && count == 2) {
                    if (emphasis.lastOrNull() == "~~") emphasis.removeAt(emphasis.lastIndex) else emphasis.add("~~")
                }
                i = end
                continue
            }

            if (fenceMarker != null || inlineCode > 0) {
                i = next
                continue
            }
            if (c == '\\') {
                i = if (next < n) next + 1 else next
                continue
            }
            if (c == '$' && next < n && source[next] == '$') {
                math = !math
                i = next + 1
                continue
            }
            if (math) {
                i = next
                continue
            }

            if (linkDepth > 0) {
                if (c == '(') linkDepth++
                else if (c == ')') {
                    linkDepth--
                    if (linkDepth == 0) linkStart = null
                }
            } else if (c == ']' && next < n && source[next] == '(') {
                linkStart = next
                linkDepth = 1
                i = next + 1
                continue
            } else if (c == '*' || c == '_') {
                var end = next
                while (end < n && source[end] == c) end++
                val delimiter = source.substring(i, end)
                val prev = if (i > 0) source[i - 1] else null
                if (emphasis.lastOrNull() == delimiter && prev != null && !prev.isWhitespace()) {
                    emphasis.removeAt(emphasis.lastIndex)
                } else if (delimiter.length <= 3 && end < n && !source[end].isWhitespace() &&
                    (c != '_' || prev?.isLetter() != true)
                ) {
                    emphasis.add(delimiter)
                }
                i = end
                continue
            }
            i = next
        }

        val sb = StringBuilder(if (linkStart != null) source.substring(0, linkStart) else source)
        if (fenceMarker != null) {
            sb.append('\n')
            repeat(fenceCount) { sb.append(fenceMarker) }
        }
        if (inlineCode > 0) {
            repeat(inlineCode) { sb.append('`') }
        }
        if (math) {
            sb.append("\n$$")
        }
        for (idx in emphasis.lastIndex downTo 0) {
            sb.append(emphasis[idx])
        }
        return sb.toString()
    }
}
