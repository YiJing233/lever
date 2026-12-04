package app.lever.mobile

import app.lever.mobile.ui.chat.StreamingMarkdownNormalizer
import org.junit.Assert.assertEquals
import org.junit.Test

class StreamingMarkdownNormalizerTest {
    @Test
    fun closesUnclosedCodeFence() {
        val src = "Hello\n```kotlin\nval x = 1"
        assertEquals("Hello\n```kotlin\nval x = 1\n```", StreamingMarkdownNormalizer.normalize(src))
    }

    @Test
    fun closesUnclosedInlineCodeAndEmphasis() {
        assertEquals("use `foo`", StreamingMarkdownNormalizer.normalize("use `foo"))
        assertEquals("some **bold text**", StreamingMarkdownNormalizer.normalize("some **bold text"))
        assertEquals("strike ~~gone~~", StreamingMarkdownNormalizer.normalize("strike ~~gone"))
    }

    @Test
    fun closesUnclosedMathBlock() {
        val src = "Formula:\n$$\na^2 + b^2"
        assertEquals("Formula:\n$$\na^2 + b^2\n$$", StreamingMarkdownNormalizer.normalize(src))
    }

    @Test
    fun trimsDanglingIncompleteLinkTail() {
        val src = "Check [Lever](https://example.com/partial"
        assertEquals("Check [Lever]", StreamingMarkdownNormalizer.normalize(src))
    }

    @Test
    fun leavesCompleteMarkdownUntouched() {
        val src = "# Title\n\n**bold** and `code` and [ok](https://lever.app)\n```go\nfmt.Println(1)\n```"
        assertEquals(src, StreamingMarkdownNormalizer.normalize(src))
    }
}
