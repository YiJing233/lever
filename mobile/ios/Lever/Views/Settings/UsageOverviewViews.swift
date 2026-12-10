import SwiftUI

// MARK: - Formatting & Pace Calculation (Mirrors web/src/features/usage/format.ts)

struct UsageWindowPace: Equatable {
    enum Status: Equatable {
        case fast
        case ok
        case steady
    }

    let usedPercent: Int
    let remainingPercent: Int
    let elapsedPercent: Int?
    let delta: Int?
    let status: Status

    static func compute(for window: UsageWindow, now: Date) -> UsageWindowPace {
        let clampedUsed = max(0, min(100, Int(window.usedPercent.rounded())))
        let remaining = max(0, 100 - clampedUsed)
        let totalSec = Double(window.minutes ?? 0) * 60.0
        var elapsed: Int? = nil
        if totalSec > 0, let reset = window.resetDate, reset > now {
            let remainingSec = min(totalSec, reset.timeIntervalSince(now))
            let ratio = (totalSec - remainingSec) / totalSec
            elapsed = max(0, min(100, Int((ratio * 100.0).rounded())))
        }
        let delta = elapsed.map { clampedUsed - $0 }
        let status: Status
        if clampedUsed >= 90 || (delta != nil && delta! >= 6) {
            status = .fast
        } else if let delta, delta <= -6 {
            status = .ok
        } else {
            status = .steady
        }
        return UsageWindowPace(
            usedPercent: clampedUsed,
            remainingPercent: remaining,
            elapsedPercent: elapsed,
            delta: delta,
            status: status
        )
    }
}

enum UsageDisplay {
    static func windowLabel(_ window: UsageWindow) -> String {
        if window.id == "individual" {
            return L("月度积分", "Monthly Credits")
        }
        let minutes = window.minutes ?? 0
        if minutes <= 0 {
            if let group = window.group, !group.isEmpty {
                return L("额度", "Quota")
            }
            return window.id == "primary" ? L("主要额度", "Primary") : L("次要额度", "Secondary")
        }
        if minutes % 1440 == 0 {
            return "\(minutes / 1440)d"
        }
        if minutes % 60 == 0 {
            return "\(minutes / 60)h"
        }
        return "\(minutes)m"
    }

    static func compactWindowTag(_ window: UsageWindow) -> String {
        if let group = window.group, !group.isEmpty {
            let minutes = window.minutes ?? 0
            if minutes <= 0 && window.id != "individual" {
                return group
            }
            return "\(group) · \(windowLabel(window))"
        }
        return windowLabel(window)
    }

    static func resetCountdown(until date: Date?, now: Date) -> String? {
        guard let date else { return nil }
        let remainingSec = date.timeIntervalSince(now)
        guard remainingSec > 0 else { return nil }
        let totalMin = Int(remainingSec / 60)
        let days = totalMin / 1440
        let hours = (totalMin / 60) % 24
        if days > 0 {
            return hours > 0 ? "\(days)d \(hours)h" : "\(days)d"
        }
        let mins = totalMin % 60
        if hours > 0 {
            return mins > 0 ? "\(hours)h \(mins)m" : "\(hours)h"
        }
        return mins > 0 ? "\(mins)m" : "<1m"
    }

    static func paceBadgeText(for pace: UsageWindowPace) -> String? {
        if pace.usedPercent >= 90 {
            return L("接近上限", "Near limit")
        }
        guard let delta = pace.delta else { return nil }
        if delta >= 6 {
            return L("略快 +\(delta)%", "Fast +\(delta)%")
        }
        if delta <= -6 {
            return L("充裕", "Ample")
        }
        return L("持平", "On pace")
    }

    static func barFillColor(for pace: UsageWindowPace) -> Color {
        if pace.remainingPercent <= 10 {
            return LeverTheme.unreadRed
        }
        if pace.remainingPercent <= 25 || pace.status == .fast {
            return LeverTheme.approvalAmber
        }
        return LeverTheme.inkPrimary
    }

    static func remainingColor(for pace: UsageWindowPace) -> Color {
        if pace.remainingPercent <= 10 {
            return LeverTheme.unreadRed
        }
        if pace.remainingPercent <= 25 {
            return LeverTheme.approvalAmber
        }
        return LeverTheme.inkPrimary
    }

    static func formatTokens(_ n: Int64) -> String {
        guard n > 0 else { return "0" }
        let v = Double(n)
        if v >= 1e9 { return String(format: "%.2fB", v / 1e9) }
        if v >= 1e6 { return String(format: "%.1fM", v / 1e6) }
        if v >= 1e3 { return String(format: "%.1fK", v / 1e3) }
        return "\(n)"
    }

    static func formatUsd(_ n: Double) -> String {
        guard n.isFinite && n > 0 else { return "$0.00" }
        if n >= 1000 {
            let f = NumberFormatter()
            f.numberStyle = .decimal
            f.maximumFractionDigits = 0
            return "$" + (f.string(from: NSNumber(value: n.rounded())) ?? "\(Int(n.rounded()))")
        }
        if n >= 0.01 { return String(format: "$%.2f", n) }
        return String(format: "$%.3f", n)
    }

    static func formatPct(_ ratio: Double) -> String {
        guard ratio.isFinite && ratio > 0 else { return "0%" }
        let pct = ratio * 100.0
        if pct < 0.1 { return "<0.1%" }
        if pct >= 99.95 { return "100%" }
        let s = String(format: "%.1f", pct)
        return (s.hasSuffix(".0") ? String(s.dropLast(2)) : s) + "%"
    }

    static func formatShortTime(_ date: Date) -> String {
        let cal = Calendar.current
        let f = DateFormatter()
        if cal.isDateInToday(date) {
            f.dateFormat = "HH:mm"
            return f.string(from: date)
        }
        f.dateFormat = "MM/dd HH:mm"
        return f.string(from: date)
    }

    /// Pick the most urgent / primary live window for single-line compact previews.
    static func leadWindow(for sub: PeerProviderUsage, now: Date) -> UsageWindow? {
        let live = sub.liveWindows(at: now)
        guard !live.isEmpty else { return nil }
        // Prefer the first window (e.g. 5h) unless another window is critically tight (>= 85% used).
        if let urgent = live.max(by: { $0.usedPercent < $1.usedPercent }), urgent.usedPercent >= 85 {
            return urgent
        }
        return live.first
    }
}

// MARK: - Reusable Monochrome Progress Bar with Optional Elapsed-Time Pace Tick

struct UsagePaceBarView: View {
    let pace: UsageWindowPace
    var height: CGFloat = 5

    var body: some View {
        GeometryReader { geo in
            let w = max(1, geo.size.width)
            let fillW = w * CGFloat(pace.usedPercent) / 100.0
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(LeverTheme.surfaceInset)
                    .frame(height: height)

                if pace.usedPercent > 0 {
                    Capsule()
                        .fill(UsageDisplay.barFillColor(for: pace))
                        .frame(width: max(height, fillW), height: height)
                }

                if let elapsed = pace.elapsedPercent, elapsed > 1, elapsed < 99 {
                    let tickX = max(1, min(w - 2, w * CGFloat(elapsed) / 100.0))
                    RoundedRectangle(cornerRadius: 0.75, style: .continuous)
                        .fill(LeverTheme.inkPrimary.opacity(0.62))
                        .frame(width: 1.5, height: height + 4)
                        .offset(x: tickX - 0.75)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
        }
        .frame(height: height + 4)
    }
}

// MARK: - Compact Level-1 Settings Preview Row

struct SettingsUsagePreviewRow: View {
    @Bindable var store: LeverStore
    let action: () -> Void

    private struct CompactLimitItem: Identifiable {
        let deviceId: String
        let deviceName: String
        let sub: PeerProviderUsage
        let window: UsageWindow
        let pace: UsageWindowPace
        var id: String { "\(deviceId):\(sub.providerId):\(window.id)" }
    }

    var body: some View {
        TimelineView(.periodic(from: .now, by: 60)) { context in
            let now = context.date
            let items = collectPreviewItems(now: now)
            let shown = Array(items.prefix(3))
            let overflow = max(0, items.count - shown.count)
            let showDeviceTag = Set(items.map(\.deviceId)).count > 1
            let warningColor = tightestWarningColor(items: items)
            let summary = trailingSummaryText(itemsCount: items.count)

            Button {
                Haptics.light()
                action()
            } label: {
                VStack(alignment: .leading, spacing: shown.isEmpty ? 0 : 9) {
                    HStack(spacing: 11) {
                        Image(systemName: "gauge.with.dots.needle.33percent")
                            .font(.system(size: 13.5, weight: .medium))
                            .foregroundStyle(store.hostDevices.isEmpty ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                            .frame(width: 28, height: 28)
                            .background(
                                RoundedRectangle(cornerRadius: 7, style: .continuous)
                                    .fill(LeverTheme.surfaceInset)
                            )

                        Text(L("用量与额度", "Usage & Limits"))
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(store.hostDevices.isEmpty ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)

                        Spacer(minLength: 8)

                        if let warningColor {
                            Circle()
                                .fill(warningColor)
                                .frame(width: 7, height: 7)
                        }

                        if !summary.isEmpty {
                            Text(summary)
                                .font(.system(size: 13).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkSecondary)
                                .lineLimit(1)
                        } else if !store.usageLoadingDevices.isEmpty {
                            ProgressView()
                                .scaleEffect(0.72)
                        }

                        Image(systemName: "chevron.right")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }

                    if !shown.isEmpty {
                        VStack(spacing: 6) {
                            ForEach(shown) { item in
                                HStack(spacing: 7) {
                                    ProviderIconView(
                                        providerId: item.sub.providerId,
                                        providerType: item.sub.type,
                                        pluginId: item.sub.pluginId,
                                        size: 13
                                    )
                                    .foregroundStyle(LeverTheme.inkPrimary)

                                    HStack(spacing: 4) {
                                        Text(item.sub.name)
                                            .font(.system(size: 12.5, weight: .medium))
                                            .foregroundStyle(LeverTheme.inkPrimary)
                                            .lineLimit(1)
                                        Text(UsageDisplay.compactWindowTag(item.window))
                                            .font(.system(size: 11.5))
                                            .foregroundStyle(LeverTheme.inkTertiary)
                                            .lineLimit(1)
                                        if showDeviceTag {
                                            Text("· \(item.deviceName)")
                                                .font(.system(size: 11))
                                                .foregroundStyle(LeverTheme.inkTertiary)
                                                .lineLimit(1)
                                        }
                                    }

                                    Spacer(minLength: 6)

                                    UsagePaceBarView(pace: item.pace, height: 4)
                                        .frame(width: 54)

                                    Text("\(item.pace.remainingPercent)%")
                                        .font(.system(size: 12, weight: .semibold).monospacedDigit())
                                        .foregroundStyle(UsageDisplay.remainingColor(for: item.pace))
                                        .frame(minWidth: 34, alignment: .trailing)
                                }
                            }

                            if overflow > 0 {
                                HStack {
                                    Spacer()
                                    Text(L("还有 \(overflow) 项订阅额度", "+\(overflow) more limits"))
                                        .font(.system(size: 11))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                }
                            }
                        }
                        .padding(.leading, 39)
                    }
                }
                .padding(.vertical, 2)
                .contentShape(Rectangle())
            }
            .disabled(store.hostDevices.isEmpty)
        }
    }

    private func collectPreviewItems(now: Date) -> [CompactLimitItem] {
        // Order online hosts first so active devices appear at the top.
        let orderedHosts = store.hostDevices.sorted { lhs, rhs in
            if lhs.online != rhs.online { return lhs.online && !rhs.online }
            return false
        }
        var out: [CompactLimitItem] = []
        for host in orderedHosts {
            guard let overview = store.usageOverviewByDevice[host.id] else { continue }
            for sub in overview.subscriptions {
                guard let lead = UsageDisplay.leadWindow(for: sub, now: now) else { continue }
                let pace = UsageWindowPace.compute(for: lead, now: now)
                out.append(CompactLimitItem(
                    deviceId: host.id,
                    deviceName: host.name,
                    sub: sub,
                    window: lead,
                    pace: pace
                ))
            }
        }
        return out
    }

    private func tightestWarningColor(items: [CompactLimitItem]) -> Color? {
        guard let minRemaining = items.map(\.pace.remainingPercent).min() else { return nil }
        if minRemaining <= 10 { return LeverTheme.unreadRed }
        if minRemaining <= 25 { return LeverTheme.approvalAmber }
        return nil
    }

    private func trailingSummaryText(itemsCount: Int) -> String {
        if store.hostDevices.isEmpty { return L("未连接", "Offline") }
        var todayTokens: Int64 = 0
        var todayCost: Double = 0
        var weekTokens: Int64 = 0
        var weekCost: Double = 0
        for host in store.hostDevices {
            guard let local = store.usageOverviewByDevice[host.id]?.local else { continue }
            todayTokens += local.today.tokens
            todayCost += local.today.costUsd
            weekTokens += local.last7d.tokens
            weekCost += local.last7d.costUsd
        }
        if todayTokens > 0 || todayCost > 0 {
            if todayCost > 0 && todayTokens > 0 {
                return L(
                    "今日 \(UsageDisplay.formatUsd(todayCost)) · \(UsageDisplay.formatTokens(todayTokens))",
                    "Today \(UsageDisplay.formatUsd(todayCost)) · \(UsageDisplay.formatTokens(todayTokens))"
                )
            }
            return todayCost > 0
                ? L("今日 \(UsageDisplay.formatUsd(todayCost))", "Today \(UsageDisplay.formatUsd(todayCost))")
                : L("今日 \(UsageDisplay.formatTokens(todayTokens))", "Today \(UsageDisplay.formatTokens(todayTokens))")
        }
        if weekTokens > 0 || weekCost > 0 {
            return weekCost > 0
                ? L("7天 \(UsageDisplay.formatUsd(weekCost))", "7d \(UsageDisplay.formatUsd(weekCost))")
                : L("7天 \(UsageDisplay.formatTokens(weekTokens))", "7d \(UsageDisplay.formatTokens(weekTokens))")
        }
        let allUnsupported = !store.hostDevices.isEmpty && store.hostDevices.allSatisfy { !store.deviceSupportsUsage($0.id) }
        if allUnsupported { return L("需升级桌面端", "Update Desktop") }
        return itemsCount > 0 ? "" : L("概览", "Overview")
    }
}

// MARK: - Usage Overview Subpage (Settings → 用量与额度)

struct UsageOverviewView: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable var store: LeverStore

    private enum SummaryRange: String, CaseIterable, Identifiable {
        case today
        case last7d
        var id: String { rawValue }
        var label: String {
            switch self {
            case .today: return L("今日", "Today")
            case .last7d: return L("近 7 天", "Last 7 Days")
            }
        }
    }

    @State private var selectedDeviceId: String? = nil // nil = all devices
    @State private var summaryRange: SummaryRange = .today
    @State private var isRefreshing = false

    private var activeSelectedDeviceId: String? {
        guard let id = selectedDeviceId,
              store.hostDevices.contains(where: { $0.id == id }) else {
            return nil
        }
        return id
    }

    private var scopedDevices: [DeviceInfo] {
        if let id = activeSelectedDeviceId,
           let host = store.hostDevices.first(where: { $0.id == id }) {
            return [host]
        }
        return store.hostDevices
    }

    private var isAnyLoading: Bool {
        isRefreshing || scopedDevices.contains { store.usageLoadingDevices.contains($0.id) }
    }

    var body: some View {
        TimelineView(.periodic(from: .now, by: 60)) { context in
            let now = context.date
            List {
                if store.hostDevices.count > 1 {
                    devicePickerSection
                }

                subscriptionLimitsSections(now: now)
                localOverviewSection
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .refreshable {
                await refreshScoped(force: true)
            }
        }
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(
                title: L("用量与额度", "Usage & Limits"),
                subtitle: store.hostDevices.count == 1 ? store.hostDevices.first?.name : nil,
                onBack: { dismiss() }
            ) {
                Button {
                    Haptics.light()
                    Task { await refreshScoped(force: true) }
                } label: {
                    Group {
                        if isAnyLoading {
                            ProgressView()
                                .controlSize(.small)
                        } else {
                            Image(systemName: "arrow.clockwise")
                                .font(.system(size: 14, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkPrimary)
                        }
                    }
                    .frame(width: 34, height: 34)
                    .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .disabled(isAnyLoading)
                .accessibilityLabel(L("刷新用量与额度", "Refresh Usage & Limits"))
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .task {
            await refreshScoped(force: false)
        }
        .onChange(of: selectedDeviceId) { _, _ in
            Task { await refreshScoped(force: false) }
        }
    }

    @MainActor
    private func refreshScoped(force: Bool) async {
        isRefreshing = true
        defer { isRefreshing = false }
        if let id = activeSelectedDeviceId {
            await store.loadUsageOverview(deviceId: id, force: force)
        } else {
            await store.loadAllUsageOverviews(force: force)
        }
    }

    // MARK: - Multi-Device Filter Strip

    private var devicePickerSection: some View {
        Section {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    deviceChip(id: nil, title: L("全部设备", "All Devices"), online: nil)
                    ForEach(store.hostDevices) { host in
                        deviceChip(id: host.id, title: host.name, online: host.online)
                    }
                }
                .padding(.vertical, 2)
            }
            .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
            .listRowBackground(Color.clear)
        }
    }

    private func deviceChip(id: String?, title: String, online: Bool?) -> some View {
        let active = activeSelectedDeviceId == id
        return Button {
            guard activeSelectedDeviceId != id else { return }
            Haptics.light()
            selectedDeviceId = id
        } label: {
            HStack(spacing: 5) {
                if let online {
                    Circle()
                        .fill(online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary.opacity(0.6))
                        .frame(width: 5.5, height: 5.5)
                }
                Text(title)
                    .font(.system(size: 13, weight: active ? .semibold : .medium))
                    .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                    .lineLimit(1)
            }
            .padding(.horizontal, 12)
            .frame(height: 32)
            .background(
                Capsule()
                    .fill(active ? LeverTheme.inkPrimary : LeverTheme.surface)
                    .overlay(Capsule().strokeBorder(active ? Color.clear : LeverTheme.hairline, lineWidth: 0.5))
            )
        }
        .buttonStyle(.plain)
    }

    // MARK: - Section 1: Subscription Limits

    @ViewBuilder
    private func subscriptionLimitsSections(now: Date) -> some View {
        let showDeviceHeaders = scopedDevices.count > 1
        let anyPaceTick = scopedDevices.contains { dev in
            (store.usageOverviewByDevice[dev.id]?.subscriptions ?? []).contains { sub in
                sub.liveWindows(at: now).contains { UsageWindowPace.compute(for: $0, now: now).elapsedPercent != nil }
            }
        }

        if scopedDevices.isEmpty {
            Section(L("订阅额度", "Subscription Limits")) {
                Text(L("暂无已配对设备", "No paired devices"))
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
        } else if !showDeviceHeaders, let host = scopedDevices.first {
            Section {
                deviceSubscriptionRows(for: host, now: now)
            } header: {
                HStack {
                    Text(L("订阅额度", "Subscription Limits"))
                    Spacer()
                    if anyPaceTick {
                        Text(L("竖线 = 时间进度", "Tick = time elapsed"))
                            .font(.system(size: 11))
                            .foregroundStyle(LeverTheme.inkTertiary)
                            .textCase(nil)
                    }
                }
            }
        } else {
            ForEach(Array(scopedDevices.enumerated()), id: \.element.id) { idx, host in
                Section {
                    deviceSubscriptionRows(for: host, now: now)
                } header: {
                    HStack(spacing: 6) {
                        Circle()
                            .fill(host.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary.opacity(0.6))
                            .frame(width: 6, height: 6)
                        Text(host.name)
                        if !host.online {
                            Text(L("离线", "Offline"))
                                .font(.system(size: 11))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                        Spacer()
                        if idx == 0 && anyPaceTick {
                            Text(L("竖线 = 时间进度", "Tick = time elapsed"))
                                .font(.system(size: 11))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .textCase(nil)
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func deviceSubscriptionRows(for host: DeviceInfo, now: Date) -> some View {
        let supports = store.deviceSupportsUsage(host.id)
        let overview = store.usageOverviewByDevice[host.id]
        let subs = store.deviceLiveSubscriptions(host.id, now: now)
        let isLoading = store.usageLoadingDevices.contains(host.id)
        let errText = store.usageErrorByDevice[host.id]

        if !supports {
            HStack(spacing: 8) {
                Image(systemName: "arrow.up.circle")
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Text(L("请升级「\(host.name)」上的桌面端 Lever 以查看订阅额度与用量", "Update Lever Desktop on \(host.name) to view subscription limits and usage"))
                    .font(.system(size: 13))
                    .foregroundStyle(LeverTheme.inkSecondary)
            }
            .padding(.vertical, 2)
        } else if !subs.isEmpty {
            ForEach(subs) { sub in
                providerLimitBlock(sub: sub, hostOnline: host.online, now: now)
            }
        } else if isLoading && overview == nil {
            HStack(spacing: 10) {
                ProgressView()
                    .controlSize(.small)
                Text(L("正在读取订阅额度…", "Reading subscription limits…"))
                    .font(.system(size: 13.5))
                    .foregroundStyle(LeverTheme.inkSecondary)
            }
            .padding(.vertical, 4)
        } else if !host.online && overview == nil {
            Text(L("设备当前离线，恢复连接后可获取订阅额度", "Device is offline. Subscription limits will update once reconnected."))
                .font(.system(size: 13))
                .foregroundStyle(LeverTheme.inkTertiary)
                .padding(.vertical, 2)
        } else if let errText, !errText.isEmpty, overview == nil {
            Text(L("读取失败：\(errText)", "Failed to read: \(errText)"))
                .font(.system(size: 13))
                .foregroundStyle(LeverTheme.inkSecondary)
                .padding(.vertical, 2)
        } else {
            Text(L("当前未检测到支持订阅额度查询的 Provider", "No quota-reporting providers detected"))
                .font(.system(size: 13))
                .foregroundStyle(LeverTheme.inkTertiary)
                .padding(.vertical, 2)
        }
    }

    private func providerLimitBlock(sub: PeerProviderUsage, hostOnline: Bool, now: Date) -> some View {
        let windows = sub.liveWindows(at: now)
        let leadPace = windows.first.map { UsageWindowPace.compute(for: $0, now: now) }
        let badge = leadPace.flatMap(UsageDisplay.paceBadgeText(for:))

        return VStack(alignment: .leading, spacing: 9) {
            HStack(spacing: 8) {
                ProviderIconView(
                    providerId: sub.providerId,
                    providerType: sub.type,
                    pluginId: sub.pluginId,
                    size: 16
                )
                .foregroundStyle(LeverTheme.inkPrimary)

                Text(sub.name)
                    .font(.system(size: 14.5, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .lineLimit(1)

                Spacer(minLength: 6)

                if let badge, let leadPace {
                    Text(badge)
                        .font(.system(size: 11, weight: .medium).monospacedDigit())
                        .foregroundStyle(paceBadgeForeground(leadPace))
                        .padding(.horizontal, 7)
                        .padding(.vertical, 2.5)
                        .background(paceBadgeBackground(leadPace))
                        .clipShape(Capsule())
                }
            }

            if let notice = providerNoticeText(sub: sub, hostOnline: hostOnline) {
                Text(notice)
                    .font(.system(size: 11.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }

            ForEach(Array(windows.enumerated()), id: \.element.id) { idx, win in
                let pace = UsageWindowPace.compute(for: win, now: now)
                let showGroup = (win.group?.isEmpty == false) && win.group != (idx > 0 ? windows[idx - 1].group : nil)
                let countdown = UsageDisplay.resetCountdown(until: win.resetDate, now: now)

                VStack(alignment: .leading, spacing: 4) {
                    if showGroup, let group = win.group {
                        Text(group)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .padding(.top, idx > 0 ? 2 : 0)
                    }

                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(UsageDisplay.windowLabel(win))
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                        if let countdown {
                            Text(L("\(countdown) 后重置", "Resets in \(countdown)"))
                                .font(.system(size: 11.5).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                        Spacer(minLength: 6)
                        Text(L("剩余 \(pace.remainingPercent)%", "\(pace.remainingPercent)% left"))
                            .font(.system(size: 12.5, weight: .semibold).monospacedDigit())
                            .foregroundStyle(UsageDisplay.remainingColor(for: pace))
                    }

                    UsagePaceBarView(pace: pace, height: 5)
                }
            }
        }
        .padding(.vertical, 4)
    }

    private func paceBadgeForeground(_ pace: UsageWindowPace) -> Color {
        if pace.remainingPercent <= 10 { return LeverTheme.unreadRed }
        if pace.status == .fast { return LeverTheme.approvalAmber }
        if pace.status == .ok { return LeverTheme.runningEmerald }
        return LeverTheme.inkSecondary
    }

    private func paceBadgeBackground(_ pace: UsageWindowPace) -> Color {
        if pace.remainingPercent <= 10 { return LeverTheme.unreadRed.opacity(0.12) }
        if pace.status == .fast { return LeverTheme.approvalAmberSoft }
        if pace.status == .ok { return LeverTheme.runningEmeraldSoft }
        return LeverTheme.surfaceInset
    }

    private func providerNoticeText(sub: PeerProviderUsage, hostOnline: Bool) -> String? {
        if sub.notice == "read_failed" {
            return L("暂时无法读取实时额度，下拉可重新探测", "Unable to read live quota. Pull to refresh.")
        }
        if !hostOnline {
            if let sampled = sub.sampledDate {
                return L("设备离线 · 展示上次读取（\(UsageDisplay.formatShortTime(sampled))）", "Offline · Last reading (\(UsageDisplay.formatShortTime(sampled)))")
            }
            return L("设备离线 · 展示上次缓存快照", "Offline · Showing cached snapshot")
        }
        if sub.stale == true || sub.notice == "last_reading" {
            if let sampled = sub.sampledDate {
                return L("上次成功读取于 \(UsageDisplay.formatShortTime(sampled))", "Last successful reading at \(UsageDisplay.formatShortTime(sampled))")
            }
            return L("上次成功读取的额度", "Last successful reading")
        }
        return nil
    }

    // MARK: - Section 2: Quick Local Usage Overview (Today / 7d)

    private var aggregatedLocalPeriod: (period: LocalUsageQuickPeriod, hasData: Bool, latestRead: Date?, hasOfflineCache: Bool) {
        var tokens: Int64 = 0
        var cost: Double = 0
        var weightedHitNumerator: Double = 0
        var weightedHitDenom: Double = 0
        var sessions = 0
        var runs = 0
        var hasData = false
        var latestRead: Date? = nil
        var hasOfflineCache = false

        for host in scopedDevices {
            guard let overview = store.usageOverviewByDevice[host.id],
                  let local = overview.local else { continue }
            hasData = true
            if !host.online { hasOfflineCache = true }
            let bucket = (summaryRange == .today) ? local.today : local.last7d
            tokens += bucket.tokens
            cost += bucket.costUsd
            sessions += bucket.sessions
            runs += bucket.runs
            if bucket.tokens > 0 {
                weightedHitNumerator += bucket.cacheHitRate * Double(bucket.tokens)
                weightedHitDenom += Double(bucket.tokens)
            }
            if let d = overview.fetchedDate ?? local.readAt.flatMap(UsageDateParser.parse) {
                if latestRead == nil || d > latestRead! {
                    latestRead = d
                }
            }
        }
        let hitRate = weightedHitDenom > 0 ? (weightedHitNumerator / weightedHitDenom) : 0
        return (
            LocalUsageQuickPeriod(
                tokens: tokens,
                costUsd: cost,
                cacheHitRate: hitRate,
                sessions: sessions,
                runs: runs
            ),
            hasData,
            latestRead,
            hasOfflineCache
        )
    }

    private var localOverviewSection: some View {
        let agg = aggregatedLocalPeriod
        return Section {
            VStack(alignment: .leading, spacing: 12) {
                Picker(L("统计范围", "Time Range"), selection: $summaryRange) {
                    ForEach(SummaryRange.allCases) { range in
                        Text(range.label).tag(range)
                    }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .onChange(of: summaryRange) { _, _ in
                    Haptics.light()
                }

                if !agg.hasData && isAnyLoading {
                    HStack(spacing: 10) {
                        ProgressView().controlSize(.small)
                        Text(L("正在汇总消耗概览…", "Loading usage overview…"))
                            .font(.system(size: 13.5))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .padding(.vertical, 6)
                } else {
                    HStack(alignment: .top, spacing: 0) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(L("处理 Tokens", "Tokens"))
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(LeverTheme.inkTertiary)
                            Text(UsageDisplay.formatTokens(agg.period.tokens))
                                .font(.system(size: 21, weight: .bold).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text(L("缓存命中 \(UsageDisplay.formatPct(agg.period.cacheHitRate))", "Cache hit \(UsageDisplay.formatPct(agg.period.cacheHitRate))"))
                                .font(.system(size: 12).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)

                        Rectangle()
                            .fill(LeverTheme.hairline)
                            .frame(width: 0.5, height: 54)
                            .padding(.horizontal, 12)

                        VStack(alignment: .leading, spacing: 3) {
                            Text(L("估算费用", "Est. Cost"))
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(LeverTheme.inkTertiary)
                            Text(UsageDisplay.formatUsd(agg.period.costUsd))
                                .font(.system(size: 21, weight: .bold).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text(L("\(agg.period.sessions) 会话 · \(agg.period.runs) 轮", "\(agg.period.sessions) sessions · \(agg.period.runs) runs"))
                                .font(.system(size: 12).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.top, 2)
                }
            }
            .padding(.vertical, 4)
        } header: {
            Text(L("消耗概览", "Usage Overview"))
        } footer: {
            Text(localOverviewFooter(latestRead: agg.latestRead, hasOfflineCache: agg.hasOfflineCache))
        }
    }

    private func localOverviewFooter(latestRead: Date?, hasOfflineCache: Bool) -> String {
        var parts: [String] = [L("聚合电脑端 Lever 与 CLI 会话的等效估算", "Estimated API-equivalent usage across Lever and CLI sessions")]
        if let latestRead {
            parts.append(L("更新于 \(UsageDisplay.formatShortTime(latestRead))", "Updated \(UsageDisplay.formatShortTime(latestRead))"))
        }
        if hasOfflineCache {
            parts.append(L("含离线设备缓存", "Includes offline cached devices"))
        }
        return parts.joined(separator: " · ")
    }
}
