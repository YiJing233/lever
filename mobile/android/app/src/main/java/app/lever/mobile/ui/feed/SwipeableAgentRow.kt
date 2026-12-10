package app.lever.mobile.ui.feed

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.CleaningServices
import androidx.compose.material.icons.outlined.DoneAll
import androidx.compose.material.icons.outlined.PushPin
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.i18n.L
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

/**
 * Smooth spring swipe-left action container mirroring iOS SwipeableAgentRow.swift
 * (Pin / Mark Read / Clear) with tactile haptic notch and zero flicker.
 */
@Composable
fun SwipeableAgentRow(
    isPinned: Boolean,
    hasUnread: Boolean,
    canClear: Boolean,
    onTogglePin: () -> Unit,
    onMarkRead: () -> Unit,
    onClear: () -> Unit,
    content: @Composable () -> Unit,
) {
    val colors = LeverTheme.colors
    val view = LocalView.current
    val scope = rememberCoroutineScope()
    val density = LocalDensity.current

    val actionCount = 1 + (if (hasUnread) 1 else 0) + (if (canClear) 1 else 0)
    val maxRevealPx = with(density) { (actionCount * 68).dp.toPx() }
    val offsetX = remember { Animatable(0f) }

    Box(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(14.dp)),
    ) {
        // Revealed trailing actions
        Row(
            modifier = Modifier
                .matchParentSize()
                .background(colors.surfaceInset),
            horizontalArrangement = Arrangement.End,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            SwipeActionTile(
                icon = Icons.Outlined.PushPin,
                label = if (isPinned) L("取消置顶", "Unpin") else L("置顶", "Pin"),
                bg = colors.surfacePill,
                fg = colors.inkPrimary,
                onClick = {
                    LeverHaptics.light(view)
                    scope.launch { offsetX.animateTo(0f, spring(dampingRatio = 0.85f, stiffness = 500f)) }
                    onTogglePin()
                },
            )
            if (hasUnread) {
                SwipeActionTile(
                    icon = Icons.Outlined.DoneAll,
                    label = L("已读", "Read"),
                    bg = colors.accentBlue,
                    fg = Color.White,
                    onClick = {
                        LeverHaptics.confirm(view)
                        scope.launch { offsetX.animateTo(0f, spring(dampingRatio = 0.85f, stiffness = 500f)) }
                        onMarkRead()
                    },
                )
            }
            if (canClear) {
                SwipeActionTile(
                    icon = Icons.Outlined.CleaningServices,
                    label = L("清理", "Clear"),
                    bg = colors.inkSecondary,
                    fg = Color.White,
                    onClick = {
                        LeverHaptics.light(view)
                        scope.launch { offsetX.animateTo(0f, spring(dampingRatio = 0.85f, stiffness = 500f)) }
                        onClear()
                    },
                )
            }
        }

        // Foreground draggable card
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .offset { IntOffset(offsetX.value.roundToInt(), 0) }
                .pointerInput(maxRevealPx) {
                    detectHorizontalDragGestures(
                        onDragEnd = {
                            scope.launch {
                                val target = if (offsetX.value < -maxRevealPx * 0.42f) -maxRevealPx else 0f
                                if (target != 0f) LeverHaptics.light(view)
                                offsetX.animateTo(target, spring(dampingRatio = 0.82f, stiffness = 520f))
                            }
                        },
                        onHorizontalDrag = { _, dragAmount ->
                            scope.launch {
                                val next = (offsetX.value + dragAmount).coerceIn(-maxRevealPx, 0f)
                                offsetX.snapTo(next)
                            }
                        },
                    )
                },
        ) {
            content()
        }
    }
}

@Composable
private fun SwipeActionTile(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    label: String,
    bg: Color,
    fg: Color,
    onClick: () -> Unit,
) {
    Column(
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
        modifier = Modifier
            .width(68.dp)
            .fillMaxHeight()
            .background(bg)
            .iosPressClickable { onClick() },
    ) {
        Icon(icon, contentDescription = label, tint = fg, modifier = Modifier.size(18.dp))
        Spacer(Modifier.height(3.dp))
        Text(label, color = fg, fontSize = 11.sp, maxLines = 1)
    }
}
