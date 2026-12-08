package app.lever.mobile.theme

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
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
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.R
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

private val NAMED_COLORS = mapOf(
    "white" to (Color(0xFFFFFFFF) to Color(0xFF19191C)),
    "gray" to (Color(0xFFA3A3A3) to Color(0xFF19191C)),
    "black" to (Color(0xFF000000) to Color.White),
    "red" to (Color(0xFFAD3849) to Color.White),
    "amber" to (Color(0xFFDCA753) to Color(0xFF19191C)),
    "green" to (Color(0xFF72AD87) to Color(0xFF19191C)),
    "blue" to (Color(0xFF315FA0) to Color.White),
    "violet" to (Color(0xFFB097DF) to Color(0xFF19191C)),
    "orange" to (Color(0xFFED945D) to Color(0xFF19191C)),
    "yellow" to (Color(0xFFF2D977) to Color(0xFF19191C)),
    "lime" to (Color(0xFFAFCE78) to Color(0xFF19191C)),
    "teal" to (Color(0xFF236961) to Color.White),
    "cyan" to (Color(0xFF78C9D8) to Color(0xFF19191C)),
    "indigo" to (Color(0xFF4E4E86) to Color.White),
    "magenta" to (Color(0xFF973E79) to Color.White),
    "pink" to (Color(0xFFECA2BB) to Color(0xFF19191C)),
    "gradient-prism" to (Color(0xFFAA8DE7) to Color.White),
    "gradient-coral" to (Color(0xFF84D6AA) to Color.White),
    "gradient-citrus" to (Color(0xFFF7DF78) to Color.White),
    "gradient-coast" to (Color(0xFF6A95F1) to Color.White),
    "gradient-sunset" to (Color(0xFFEF805F) to Color.White),
    "gradient-jade" to (Color(0xFF4BBFA4) to Color.White),
    "gradient-glacier" to (Color(0xFF6B98F0) to Color.White),
    "gradient-orchid" to (Color(0xFFA07CE9) to Color.White),
    "gradient-pearl" to (Color(0xFFA79EB7) to Color.White),
    "gradient-rose" to (Color(0xFFC46A79) to Color.White),
    "gradient-ember" to (Color(0xFFEF9062) to Color.White),
    "gradient-dune" to (Color(0xFFD7B58A) to Color.White),
    "gradient-meadow" to (Color(0xFF77A468) to Color.White),
    "gradient-lagoon" to (Color(0xFF41849C) to Color.White),
    "gradient-twilight" to (Color(0xFF6065AB) to Color.White),
    "gradient-iris" to (Color(0xFF8262AD) to Color.White),
)

private fun resolveSwatch(colorKey: String?, seed: String): Pair<Color, Color> {
    val key = colorKey?.trim().orEmpty()
    NAMED_COLORS[key]?.let { return it }
    if (key.isNotEmpty()) {
        val cleaned = key.removePrefix("#")
        runCatching {
            val rgb = cleaned.toLong(16)
            when (cleaned.length) {
                6 -> return Color((0xFF000000L or rgb).toInt()) to Color.White
                8 -> return Color(rgb.toInt()) to Color.White
            }
        }
    }
    return AVATAR_PALETTE[abs(seed.hashCode()) % AVATAR_PALETTE.size] to Color.White
}

/**
 * Circular Desktop/iOS-matched Agent avatar view:
 * "image" (authenticated via Coil LeverMedia with recipe fallback while loading),
 * "preset" (bundled Lever logo), "emoji", "lucide", and "monogram".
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
    val shape = CircleShape

    if (avatarSpec?.kind == "preset" && avatarSpec.value == "lever") {
        Image(
            painter = painterResource(R.drawable.lever_preset_logo),
            contentDescription = name,
            contentScale = ContentScale.Crop,
            modifier = modifier
                .size(size)
                .clip(shape)
                .border(0.5.dp, colors.hairline, shape),
        )
        return
    }

    val fallbackKind = when {
        avatarSpec?.kind == "image" -> avatarSpec.source?.kind
        else -> avatarSpec?.kind
    }
    val fallbackValue = when {
        avatarSpec?.kind == "image" -> avatarSpec.source?.value
        else -> avatarSpec?.value
    }
    val fallbackColorKey = when {
        avatarSpec?.kind == "image" -> avatarSpec.source?.color
        else -> avatarSpec?.color
    }
    val (bgColor, fgColor) = remember(fallbackColorKey, name) {
        resolveSwatch(fallbackColorKey, name)
    }

    val imageId = remember(avatarSpec, avatar) {
        when {
            avatarSpec?.kind == "image" && !avatarSpec.value.isNullOrBlank() -> avatarSpec.value
            !avatar.isNullOrBlank() && avatar.startsWith("image:") -> avatar.removePrefix("image:")
            else -> null
        }
    }
    val media = remember(spaceId, deviceId, imageId) {
        if (imageId != null && !deviceId.isNullOrBlank()) {
            LeverMedia.avatar(spaceId, deviceId, imageId)
        } else {
            null
        }
    }

    Box(
        contentAlignment = Alignment.Center,
        modifier = modifier
            .size(size)
            .clip(shape)
            .background(bgColor)
            .border(0.5.dp, colors.hairline, shape),
    ) {
        when (fallbackKind) {
            "emoji" -> {
                Text(
                    text = fallbackValue?.takeIf { it.isNotBlank() } ?: "🤖",
                    fontSize = (size.value * 0.52f).sp,
                )
            }
            "lucide", "preset" -> {
                val v = fallbackValue.orEmpty().lowercase()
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
                    tint = fgColor,
                    modifier = Modifier.size((size.value * 0.50f).dp),
                )
            }
            "monogram" -> {
                val text = fallbackValue?.trim()?.takeIf { it.isNotEmpty() }?.take(2)
                    ?: name.trim().take(2).uppercase().ifEmpty { "AG" }
                Text(
                    text = text,
                    color = fgColor,
                    fontSize = (size.value * if (text.length > 1) 0.38f else 0.44f).sp,
                    fontWeight = FontWeight.SemiBold,
                )
            }
            else -> {
                val trimmed = avatar?.takeIf { it.isNotBlank() && !it.startsWith("image:") } ?: name.trim()
                val letter = trimmed.take(2).uppercase().ifEmpty { "AG" }
                Text(
                    text = letter,
                    color = fgColor,
                    fontSize = (size.value * if (letter.length > 1) 0.38f else 0.44f).sp,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }

        if (media != null && imageLoader != null) {
            AsyncImage(
                model = media,
                imageLoader = imageLoader,
                contentDescription = name,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize(),
            )
        }
    }
}
