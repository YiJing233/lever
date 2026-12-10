import Foundation
import Observation

enum AppLanguagePreference: String, CaseIterable, Identifiable, Sendable {
    case system
    case zhCN = "zh-CN"
    case enUS = "en-US"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .system: return L("跟随系统", "System")
        case .zhCN: return "简体中文"
        case .enUS: return "English"
        }
    }
}

enum AppResolvedLanguage: String, Sendable {
    case zhCN = "zh-CN"
    case enUS = "en-US"

    var locale: Locale {
        Locale(identifier: self == .zhCN ? "zh_CN" : "en_US")
    }

    var languageTag: String { rawValue }
    var isChinese: Bool { self == .zhCN }
}

@Observable
final class AppLocalization: @unchecked Sendable {
    static let shared = AppLocalization()

    static let defaultsKey = "lever.language"
    static let appGroupID = "group.app.lever.mobile"
    static let didChangeNotification = Notification.Name("app.lever.mobile.languageDidChange")

    @ObservationIgnored
    private let lock = NSLock()
    @ObservationIgnored
    private let isAppExtension: Bool = Bundle.main.bundlePath.hasSuffix(".appex")
    @ObservationIgnored
    private var _preference: AppLanguagePreference
    private var revision: Int = 0

    var preference: AppLanguagePreference {
        get {
            _ = revision
            lock.lock()
            let v = _preference
            lock.unlock()
            return v
        }
        set {
            lock.lock()
            let changed = _preference != newValue
            _preference = newValue
            lock.unlock()
            Self.persist(newValue)
            if changed {
                revision &+= 1
                NotificationCenter.default.post(name: Self.didChangeNotification, object: newValue)
            }
        }
    }

    private init() {
        _preference = Self.readStoredPreference()
    }

    static func systemLanguage() -> AppResolvedLanguage {
        let preferred = Locale.preferredLanguages.first ?? Locale.current.identifier
        return preferred.lowercased().hasPrefix("zh") ? .zhCN : .enUS
    }

    static func resolve(_ pref: AppLanguagePreference) -> AppResolvedLanguage {
        switch pref {
        case .zhCN: return .zhCN
        case .enUS: return .enUS
        case .system: return systemLanguage()
        }
    }

    var resolved: AppResolvedLanguage {
        if isAppExtension {
            return Self.resolve(Self.readStoredPreference())
        }
        return Self.resolve(preference)
    }

    var isChinese: Bool { resolved.isChinese }
    var locale: Locale { resolved.locale }
    var languageTag: String { resolved.languageTag }

    func refreshSystemLocaleIfNeeded() {
        if preference == .system {
            revision &+= 1
        }
    }

    static func readStoredPreference() -> AppLanguagePreference {
        if let group = UserDefaults(suiteName: appGroupID),
           let raw = group.string(forKey: defaultsKey),
           let pref = AppLanguagePreference(rawValue: raw) {
            return pref
        }
        if let raw = UserDefaults.standard.string(forKey: defaultsKey),
           let pref = AppLanguagePreference(rawValue: raw) {
            return pref
        }
        return .system
    }

    private static func persist(_ pref: AppLanguagePreference) {
        UserDefaults.standard.set(pref.rawValue, forKey: defaultsKey)
        if let group = UserDefaults(suiteName: appGroupID) {
            group.set(pref.rawValue, forKey: defaultsKey)
        }
    }
}

@inline(__always)
func L(_ zh: String, _ en: String) -> String {
    AppLocalization.shared.isChinese ? zh : en
}
