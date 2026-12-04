package app.lever.mobile.ui.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.KeyboardArrowDown
import androidx.compose.material3.Icon
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.unit.dp
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable

/**
 * Android counterpart to iOS TimelineScrollAnchor (onScrollGeometryChange):
 * - Immediately unpins when user drags upward with finger (never steals scroll during streaming)
 * - Auto-pins back when user reaches bottom within threshold
 * - Shows restrained monochrome floating "scroll to bottom" capsule when scrolled away
 */
@Stable
class TimelineScrollAnchorState(
    val listState: LazyListState,
) {
    var isPinnedToBottom by mutableStateOf(true)
        private set

    val showJumpButton: Boolean
        get() = !isPinnedToBottom

    val nestedScrollConnection = object : NestedScrollConnection {
        override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
            if (source == NestedScrollSource.UserInput && available.y > 4f) {
                // User dragged finger downward -> scrolling upward into history
                isPinnedToBottom = false
            }
            return Offset.Zero
        }
    }

    fun updateFromScrollPosition() {
        val info = listState.layoutInfo
        val total = info.totalItemsCount
        if (total == 0) {
            isPinnedToBottom = true
            return
        }
        val lastVisible = info.visibleItemsInfo.lastOrNull() ?: return
        val distFromBottom = (lastVisible.offset + lastVisible.size) - info.viewportEndOffset
        val atBottom = lastVisible.index >= total - 1 && distFromBottom <= 96
        if (atBottom) {
            isPinnedToBottom = true
        }
    }

    fun pinToBottom() {
        isPinnedToBottom = true
    }

    suspend fun scrollToBottom(animated: Boolean = true) {
        isPinnedToBottom = true
        val count = listState.layoutInfo.totalItemsCount
        if (count <= 0) return
        val target = count - 1
        if (animated) {
            runCatching { listState.animateScrollToItem(target, scrollOffset = Int.MAX_VALUE / 4) }
        } else {
            runCatching { listState.scrollToItem(target, scrollOffset = Int.MAX_VALUE / 4) }
        }
    }
}

@Composable
fun ScrollToBottomPill(
    visible: Boolean,
    isStreaming: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = LeverTheme.colors
    AnimatedVisibility(
        visible = visible,
        enter = fadeIn() + scaleIn(initialScale = 0.85f),
        exit = fadeOut() + scaleOut(targetScale = 0.85f),
        modifier = modifier,
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(5.dp),
            modifier = Modifier
                .clip(RoundedCornerShape(20.dp))
                .background(colors.surface)
                .border(0.5.dp, colors.hairlineStrong, RoundedCornerShape(20.dp))
                .iosPressClickable { onClick() }
                .padding(horizontal = 11.dp, vertical = 7.dp),
        ) {
            if (isStreaming) {
                Box(
                    modifier = Modifier
                        .size(7.dp)
                        .clip(CircleShape)
                        .background(colors.runningEmerald),
                )
            }
            Icon(
                imageVector = Icons.Outlined.KeyboardArrowDown,
                contentDescription = "回到底部",
                tint = colors.inkPrimary,
                modifier = Modifier.size(18.dp),
            )
        }
    }
}
