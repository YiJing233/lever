package app.lever.mobile.i18n

import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.util.Locale

enum class AppLanguagePreference(val rawValue: String) {
    SYSTEM("system"),
    ZH_CN("zh-CN"),
    EN_US("en-US");

    val label: String
        get() = when (this) {
            SYSTEM -> L("跟随系统", "System")
            ZH_CN -> "简体中文"
            EN_US -> "English"
        }

    companion object {
        fun fromRaw(raw: String?): AppLanguagePreference =
            entries.firstOrNull { it.rawValue == raw } ?: SYSTEM
    }
}

object AppLocale {
    private const val PREFS_NAME = "lever_prefs_v1"
    private const val KEY_LANGUAGE = "language"

    var preference: AppLanguagePreference by mutableStateOf(AppLanguagePreference.SYSTEM)
        private set

    var systemLocaleTag: String by mutableStateOf(Locale.getDefault().toLanguageTag())
        private set

    fun init(context: Context) {
        val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        preference = AppLanguagePreference.fromRaw(prefs.getString(KEY_LANGUAGE, null))
        systemLocaleTag = currentSystemLocaleTag(context)
    }

    fun updateSystemLocale(locale: Locale) {
        systemLocaleTag = locale.toLanguageTag()
    }

    fun setPreference(context: Context?, pref: AppLanguagePreference) {
        preference = pref
        context?.applicationContext
            ?.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            ?.edit()
            ?.putString(KEY_LANGUAGE, pref.rawValue)
            ?.apply()
    }

    val effectiveLanguageTag: String
        get() = when (preference) {
            AppLanguagePreference.ZH_CN -> "zh-CN"
            AppLanguagePreference.EN_US -> "en-US"
            AppLanguagePreference.SYSTEM ->
                if (systemLocaleTag.lowercase(Locale.ROOT).startsWith("zh")) "zh-CN" else "en-US"
        }

    val isChinese: Boolean
        get() = effectiveLanguageTag == "zh-CN"

    val effectiveLocale: Locale
        get() = if (isChinese) Locale.SIMPLIFIED_CHINESE else Locale.US

    private fun currentSystemLocaleTag(context: Context): String {
        val locales = context.resources?.configuration?.locales
        val primary = if (locales != null && !locales.isEmpty) locales[0] else Locale.getDefault()
        return (primary ?: Locale.getDefault()).toLanguageTag()
    }
}

fun L(zh: String, en: String): String = if (AppLocale.isChinese) zh else en
