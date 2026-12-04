package app.lever.mobile

import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import app.lever.mobile.core.push.LeverMessagingService
import app.lever.mobile.model.AppThemePreference
import app.lever.mobile.theme.LeverAppTheme
import app.lever.mobile.ui.RootContainer

class MainActivity : ComponentActivity() {
    private val appStore get() = (application as LeverApplication).store

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        handleIntent(intent)

        setContent {
            val state by appStore.state.collectAsState()
            val dark = when (state.themePreference) {
                AppThemePreference.SYSTEM -> isSystemInDarkTheme()
                AppThemePreference.LIGHT -> false
                AppThemePreference.DARK -> true
            }
            LaunchedEffect(dark) {
                enableEdgeToEdge(
                    statusBarStyle = if (dark) {
                        SystemBarStyle.dark(Color.TRANSPARENT)
                    } else {
                        SystemBarStyle.light(Color.TRANSPARENT, Color.TRANSPARENT)
                    },
                    navigationBarStyle = if (dark) {
                        SystemBarStyle.dark(Color.TRANSPARENT)
                    } else {
                        SystemBarStyle.light(Color.TRANSPARENT, Color.TRANSPARENT)
                    },
                )
            }
            LeverAppTheme(preference = state.themePreference) {
                RootContainer(store = appStore)
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleIntent(intent)
    }

    private fun handleIntent(intent: Intent?) {
        if (intent == null) return
        val pushPayload = intent.getStringExtra(LeverMessagingService.EXTRA_PUSH_PAYLOAD)
        if (!pushPayload.isNullOrBlank()) {
            appStore.handlePushPayloadOpen(pushPayload)
            return
        }
        intent.data?.let { uri ->
            appStore.handleIncomingUri(uri)
        }
    }
}
