package app.lever.mobile.theme

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.Code
import androidx.compose.material.icons.outlined.Hub
import androidx.compose.material.icons.outlined.Psychology
import androidx.compose.material.icons.outlined.SmartToy
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.core.media.LeverMedia
import app.lever.mobile.model.AvatarSpec
import coil3.ImageLoader
import coil3.compose.AsyncImage
import kotlin.math.abs

private val AVATAR_PALETTE = listOf(
    Color(0xFF2563EB),
    Color(0xFF0D9488),
    Color(0xFF7C3AED),
    Color(0xFFD97706),
    Color(0xFFDB2777),
    Color(0xFF059669),
    Color(0xFF4F46E5),
    Color(0xFFEA580C),
)

private fun parseColorOrFallback(hex: String?, seed: String): Color {
    if (!hex.isNullOrBlank()) {
        val cleaned = hex.trim().removePrefix("#")
        runCatching {
            val rgb = cleaned.toLong(16)
            return when (cleaned.length) {
                6 -> Color((0xFF000000L or rgb).toInt())
                8 -> Color(rgb.toInt())
                else -> AVATAR_PALETTE[abs(seed.hashCode()) % AVATAR_PALETTE.size]
            }
        }
    }
    return AVATAR_PALETTE[abs(seed.hashCode()) % AVATAR_PALETTE.size]
}

/**
 * 5-kind Desktop/iOS-matched Agent avatar view:
 * "image" (authenticated via Coil LeverMedia), "emoji", "lucide", "preset", "monogram".
 */
@Composable
fun AgentAvatarView(
    name: String,
    avatar: String? = null,
    avatarSpec: AvatarSpec? = null,
    spaceId: String? = null,
    deviceId: String? = null,
    imageLoader: ImageLoader? = null,
    size: Dp = 44.dp,
    modifier: Modifier = Modifier,
) {
    val colors = LeverTheme.colors
    val corner = (size.value * 0.28f).dp
    val shape = RoundedCornerShape(corner)
    val bgColor = remember(avatarSpec?.color, name) {
        parseColorOrFallback(avatarSpec?.color, name)
    }

    val imageId = remember(avatarSpec, avatar) {
        when {
            avatarSpec?.kind == "image" && !avatarSpec.value.isNullOrBlank() -> avatarSpec.value
            !avatar.isNullOrBlank() && avatar.startsWith("image:") -> avatar.removePrefix("image:")
            else -> null
        }
    }

    if (imageId != null && !deviceId.isNullOrBlank() && imageLoader != null) {
        val media = remember(spaceId, deviceId, imageId) {
            LeverMedia.avatar(spaceId, deviceId, imageId)
        }
        if (media != null) {
            AsyncImage(
                model = media,
                imageLoader = imageLoader,
                contentDescription = name,
                contentScale = ContentScale.Crop,
                modifier = modifier
                    .size(size)
                    .clip(shape)
                    .background(colors.surfaceInset)
                    .border(0.5.dp, colors.hairline, shape),
            )
            return
        }
    }

    Box(
        contentAlignment = Alignment.Center,
        modifier = modifier
            .size(size)
            .clip(shape)
            .background(
                if (avatarSpec?.kind == "emoji") colors.surfaceInset else bgColor,
            )
            .border(0.5.dp, colors.hairline, shape),
    ) {
        when (avatarSpec?.kind) {
            "emoji" -> {
                Text(
                    text = avatarSpec.value?.takeIf { it.isNotBlank() } ?: "🤖",
                    fontSize = (size.value * 0.50f).sp,
                )
            }
            "lucide", "preset" -> {
                val v = avatarSpec.value.orEmpty().lowercase()
                val icon = when {
                    "terminal" in v || "shell" in v -> Icons.Outlined.Terminal
                    "code" in v || "git" in v -> Icons.Outlined.Code
                    "brain" in v || "think" in v -> Icons.Outlined.Psychology
                    "spark" in v || "star" in v -> Icons.Outlined.AutoAwesome
                    "hub" in v || "net" in v -> Icons.Outlined.Hub
                    else -> Icons.Outlined.SmartToy
                }
                Icon(
                    imageVector = icon,
                    contentDescription = name,
                    tint = Color.White,
                    modifier = Modifier.size((size.value * 0.52f).dp),
                )
            }
            else -> {
                val trimmed = avatar?.takeIf { it.isNotBlank() && !it.startsWith("image:") } ?: name.trim()
                val letter = trimmed.firstOrNull()?.uppercase() ?: "A"
                Text(
                    text = letter,
                    color = Color.White,
                    fontSize = (size.value * 0.42f).sp,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }
    }
}
