import Network
import SwiftUI
import UIKit
import UserNotifications

final class LeverAppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    weak var store: LeverStore?

    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        let hex = deviceToken.map { String(format: "%02x", $0) }.joined()
        Task { @MainActor [weak self] in
            self?.store?.handleAPNsDeviceToken(hex)
        }
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        Task { @MainActor [weak self] in
            self?.store?.errorMessage = "系统推送注册失败：\(error.localizedDescription)"
        }
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        Task { @MainActor [weak self] in
            await self?.store?.refreshAll(silent: true)
        }
        return [.banner, .sound, .badge]
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        let userInfo = response.notification.request.content.userInfo
        if let payload = userInfo["lever"] as? String {
            await MainActor.run { [weak self] in
                self?.store?.handlePushOpened(leverPayload: payload)
            }
        }
    }
}

@main
struct LeverApp: App {
    @UIApplicationDelegateAdaptor(LeverAppDelegate.self) private var delegate
    @Environment(\.scenePhase) private var scenePhase
    @State private var store = LeverStore()
    @State private var pathMonitor: NWPathMonitor?

    var body: some Scene {
        WindowGroup {
            RootContainerView(store: store)
                .preferredColorScheme(preferredColorScheme)
                .background(WindowInterfaceStyleSync(preference: store.themePreference))
                .task {
                    delegate.store = store
                    startNetworkMonitor()
                    await store.bootstrap()
                }
                .onOpenURL { url in
                    store.handleIncomingURL(url)
                }
                .onChange(of: scenePhase) { _, phase in
                    store.handleSceneActive(phase == .active)
                }
        }
    }

    private var preferredColorScheme: ColorScheme? {
        switch store.themePreference {
        case .system: return nil
        case .light: return .light
        case .dark: return .dark
        }
    }

    private func startNetworkMonitor() {
        guard pathMonitor == nil else { return }
        let monitor = NWPathMonitor()
        monitor.pathUpdateHandler = { _ in
            Task { @MainActor in
                store.handleNetworkChanged()
            }
        }
        monitor.start(queue: DispatchQueue(label: "app.lever.mobile.network"))
        pathMonitor = monitor
    }
}

private enum RootTab: Hashable {
    case chats
    case settings
}

private struct RootContainerView: View {
    @Bindable var store: LeverStore
    @State private var selectedTab: RootTab = .chats
    @State private var navPath: [NavDestination] = []

    var body: some View {
        Group {
            if store.isBootstrapping {
                ZStack {
                    LeverTheme.canvas.ignoresSafeArea()
                    VStack(spacing: 14) {
                        LeverBrandMark(size: 58)
                        ProgressView()
                            .tint(LeverTheme.inkSecondary)
                    }
                }
            } else if !store.isPaired {
                PairingView(store: store)
            } else {
                NavigationStack(path: $navPath) {
                    nativeTabView
                        .toolbar(.hidden, for: .navigationBar)
                        .navigationDestination(for: NavDestination.self) { dest in
                            switch dest {
                            case .search(let searchRoute):
                                SearchView(
                                    store: store,
                                    initialDeviceId: searchRoute.initialDeviceId,
                                    onOpenChat: { chatRoute in
                                        navPath.append(.chat(chatRoute))
                                    },
                                    onOpenTopic: { topicRoute in
                                        navPath.append(.topic(topicRoute))
                                    }
                                )
                            case .chat(let route):
                                ChatDetailView(
                                    store: store,
                                    route: route,
                                    onOpenTopic: { topicRoute in
                                        navPath.append(.topic(topicRoute))
                                    }
                                )
                                .id(route)
                            case .topic(let topicRoute):
                                TopicDetailView(
                                    store: store,
                                    route: topicRoute,
                                    onSelectTopic: { nextTopic in
                                        guard nextTopic != topicRoute else { return }
                                        let prefix: [NavDestination] = {
                                            if let first = navPath.first, case .search = first { return [first] }
                                            return []
                                        }()
                                        let cameFromChat = navPath.dropLast().contains {
                                            if case .chat = $0 { return true }
                                            return false
                                        }
                                        if cameFromChat {
                                            let parentChat = ChatRoute(
                                                deviceId: nextTopic.deviceId,
                                                agentId: nextTopic.agentId,
                                                chatId: nextTopic.chatId,
                                                isPrivate: nextTopic.isPrivate,
                                                initialTopicId: nil
                                            )
                                            navPath = prefix + [.chat(parentChat), .topic(nextTopic)]
                                        } else {
                                            navPath = prefix + [.topic(nextTopic)]
                                        }
                                    },
                                    onSelectChat: { chatRoute in
                                        let prefix: [NavDestination] = {
                                            if let first = navPath.first, case .search = first { return [first] }
                                            return []
                                        }()
                                        navPath = prefix + [.chat(chatRoute)]
                                    },
                                    onStartNewChat: { newChatRoute in
                                        let prefix: [NavDestination] = {
                                            if let first = navPath.first, case .search = first { return [first] }
                                            return []
                                        }()
                                        navPath = prefix + [.chat(newChatRoute)]
                                    }
                                )
                                .id(topicRoute)
                            }
                        }
                }
            }
        }
        .overlay(alignment: .top) {
            if let banner = store.lastSyncBanner {
                LeverFloatingToast(message: banner)
                    .transition(.move(edge: .top).combined(with: .opacity))
                    .allowsHitTesting(false)
            }
        }
        .animation(.spring(response: 0.3, dampingFraction: 0.86), value: store.lastSyncBanner != nil)
        .sheet(isPresented: Binding(get: { store.isPaired && store.pendingPairLink != nil }, set: { if !$0 { store.pendingPairLink = nil } })) {
            PairingView(store: store)
        }
        .onChange(of: navPath) { oldPath, path in
            let enteringSearchFromRoot: Bool = {
                guard oldPath.isEmpty, case .search = path.last else { return false }
                return true
            }()
            if !enteringSearchFromRoot {
                dismissKeyboard()
            }
            switch path.last {
            case nil, .search:
                store.activeTopicId = nil
                store.activeChatKey = nil
            case .chat:
                store.activeTopicId = nil
            case .topic(let topicRoute):
                store.activeChatKey = store.chatKey(
                    deviceId: topicRoute.deviceId,
                    chatId: topicRoute.chatId,
                    isPrivate: topicRoute.isPrivate
                )
                store.activeTopicId = topicRoute.topicId
            }
        }
        .onChange(of: store.pendingNavigationRoute, initial: true) { _, route in
            guard let route else { return }
            selectedTab = .chats
            if let cid = route.chatId, let tid = route.initialTopicId, !tid.isEmpty {
                navPath = [.topic(TopicRoute(
                    deviceId: route.deviceId,
                    agentId: route.agentId,
                    chatId: cid,
                    isPrivate: route.isPrivate,
                    topicId: tid
                ))]
            } else {
                navPath = [.chat(route)]
            }
            store.pendingNavigationRoute = nil
        }
    }

    @ViewBuilder
    private var nativeTabView: some View {
        let baseTabView = TabView(selection: $selectedTab) {
            Tab("聊天", systemImage: "message", value: RootTab.chats) {
                FeedView(store: store, navPath: $navPath)
            }
            .badge(store.cachedTotalUnread)

            Tab("设置", systemImage: "gearshape", value: RootTab.settings) {
                SettingsView(store: store)
            }
        }
        .tint(LeverTheme.inkPrimary)

        if #available(iOS 26.0, *) {
            baseTabView.tabBarMinimizeBehavior(.never)
        } else {
            baseTabView
        }
    }
}

/// Syncs `UIWindow.overrideUserInterfaceStyle` with Lever's theme preference so UIKit Liquid Glass
/// chrome (e.g. `UITabBar`) always inherits the exact unified system appearance and transparency.
private struct WindowInterfaceStyleSync: UIViewRepresentable {
    let preference: AppThemePreference

    func makeUIView(context: Context) -> StyleSyncView {
        let view = StyleSyncView()
        view.preference = preference
        return view
    }

    func updateUIView(_ uiView: StyleSyncView, context: Context) {
        uiView.preference = preference
        uiView.apply()
    }

    final class StyleSyncView: UIView {
        var preference: AppThemePreference = .system

        override init(frame: CGRect) {
            super.init(frame: frame)
            isUserInteractionEnabled = false
            backgroundColor = .clear
        }

        required init?(coder: NSCoder) {
            fatalError("init(coder:) has not been implemented")
        }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            apply()
        }

        func apply() {
            guard let window else { return }
            let style: UIUserInterfaceStyle
            switch preference {
            case .system: style = .unspecified
            case .light: style = .light
            case .dark: style = .dark
            }
            if window.overrideUserInterfaceStyle != style {
                window.overrideUserInterfaceStyle = style
            }
        }
    }
}

struct LeverFloatingToast: View {
    let message: String

    private var isWarningOrInfo: Bool {
        message.contains("暂不支持") || message.contains("暂无") || message.contains("失败")
    }

    var body: some View {
        HStack(spacing: 7) {
            Image(systemName: isWarningOrInfo ? "info.circle.fill" : "checkmark.circle.fill")
                .font(.system(size: 13.5, weight: .semibold))
                .foregroundStyle(isWarningOrInfo ? LeverTheme.inkSecondary : LeverTheme.runningEmerald)
            Text(message)
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(LeverTheme.inkPrimary)
                .lineLimit(2)
                .multilineTextAlignment(.leading)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 9)
        .modifier(ToastCapsuleSurfaceModifier())
        .padding(.horizontal, 20)
        .padding(.top, 8)
    }
}

private struct ToastCapsuleSurfaceModifier: ViewModifier {
    func body(content: Content) -> some View {
        content
            .background(LeverTheme.surfaceElevated.opacity(0.97), in: Capsule())
            .overlay(
                Capsule()
                    .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.75)
            )
            .shadow(color: Color.black.opacity(0.18), radius: 14, x: 0, y: 6)
    }
}

struct LeverBrandMark: View {
    var size: CGFloat = 56

    var body: some View {
        Image("LeverPresetLogo")
            .resizable()
            .scaledToFill()
            .frame(width: size, height: size)
            .clipShape(RoundedRectangle(cornerRadius: size * 0.27, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: size * 0.27, style: .continuous)
                    .strokeBorder(Color.black.opacity(0.08), lineWidth: 0.5)
            )
    }
}
