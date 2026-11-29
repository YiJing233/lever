import SwiftUI

// MARK: - Apple Native Liquid Glass Containers & Buttons (iOS 26+ Native, iOS 18 Fallback)

struct LiquidGlassGroup<Content: View>: View {
    var spacing: CGFloat = 8
    @ViewBuilder let content: () -> Content

    var body: some View {
        if #available(iOS 26.0, *) {
            GlassEffectContainer(spacing: spacing) {
                content()
            }
        } else {
            content()
        }
    }
}

enum LiquidGlassButtonSize {
    case xs
    case sm
    case md

    var fontSize: CGFloat {
        switch self {
        case .xs: 12
        case .sm: 13
        case .md: 14.5
        }
    }

    var iconSize: CGFloat {
        switch self {
        case .xs: 11
        case .sm: 12.5
        case .md: 14
        }
    }

    var horizontalPadding: CGFloat {
        switch self {
        case .xs: 8
        case .sm: 11
        case .md: 15
        }
    }

    var verticalPadding: CGFloat {
        switch self {
        case .xs: 4.5
        case .sm: 6.5
        case .md: 9
        }
    }

    var fallbackHeight: CGFloat {
        switch self {
        case .xs: 28
        case .sm: 33
        case .md: 40
        }
    }
}

/// Circular Apple Liquid Glass icon button for headers, cards, and floating toolbars.
struct LiquidGlassIconButton: View {
    let systemImage: String
    var accessibilityLabel: String
    var size: CGFloat = 36
    var iconSize: CGFloat? = nil
    var weight: Font.Weight = .semibold
    var foreground: Color = LeverTheme.inkPrimary
    var activeTint: Color? = nil
    var badgeDotColor: Color? = nil
    var isLoading: Bool = false
    let action: () -> Void

    var body: some View {
        Button {
            Haptics.light()
            action()
        } label: {
            iconBody
                .overlay(alignment: .topTrailing) {
                    if let badgeDotColor {
                        Circle()
                            .fill(badgeDotColor)
                            .frame(width: 8, height: 8)
                            .overlay(Circle().strokeBorder(LeverTheme.canvas, lineWidth: 1.5))
                            .offset(x: -1, y: 1)
                            .allowsHitTesting(false)
                    }
                }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(accessibilityLabel)
    }

    @ViewBuilder
    private var iconBody: some View {
        let glyph = Group {
            if isLoading {
                ProgressView()
                    .controlSize(.small)
                    .tint(activeTint != nil ? LeverTheme.canvas : foreground)
            } else {
                Image(systemName: systemImage)
                    .font(.system(size: iconSize ?? (size * 0.41), weight: weight))
                    .foregroundStyle(activeTint != nil ? LeverTheme.canvas : foreground)
            }
        }
        .frame(width: size, height: size)
        .contentShape(Circle())

        if #available(iOS 26.0, *) {
            if let activeTint {
                glyph.glassEffect(.regular.tint(activeTint).interactive(), in: Circle())
            } else {
                glyph.glassEffect(.regular.interactive(), in: Circle())
            }
        } else {
            glyph
                .background(activeTint ?? LeverTheme.surfaceInset, in: Circle())
                .overlay(
                    Circle()
                        .strokeBorder(activeTint != nil ? Color.clear : LeverTheme.hairline, lineWidth: 0.5)
                )
        }
    }
}

/// Native SwiftUI `.buttonStyle(.glass)` capsule button for secondary / contextual actions.
struct LiquidGlassCapsuleButton: View {
    let title: String
    var systemImage: String? = nil
    var size: LiquidGlassButtonSize = .sm
    var role: ButtonRole? = nil
    var foreground: Color? = nil
    var isLoading: Bool = false
    var fullWidth: Bool = false
    let action: () -> Void

    private var resolvedForeground: Color {
        if let foreground { return foreground }
        if role == .destructive { return LeverTheme.unreadRed }
        return LeverTheme.inkPrimary
    }

    var body: some View {
        if #available(iOS 26.0, *) {
            Button(role: role) {
                Haptics.light()
                action()
            } label: {
                labelContent
                    .padding(.horizontal, size.horizontalPadding - 4)
                    .padding(.vertical, max(1, size.verticalPadding - 4))
                    .frame(maxWidth: fullWidth ? .infinity : nil)
            }
            .buttonStyle(.glass)
            .buttonBorderShape(.capsule)
            .tint(role == .destructive ? LeverTheme.unreadRed : nil)
        } else {
            Button(role: role) {
                Haptics.light()
                action()
            } label: {
                labelContent
                    .padding(.horizontal, size.horizontalPadding)
                    .frame(height: size.fallbackHeight)
                    .frame(maxWidth: fullWidth ? .infinity : nil)
                    .background(LeverTheme.surfaceInset, in: Capsule())
                    .overlay(Capsule().strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
            }
            .buttonStyle(.plain)
        }
    }

    private var labelContent: some View {
        HStack(spacing: 5) {
            if isLoading {
                ProgressView()
                    .controlSize(.mini)
                    .tint(resolvedForeground)
            } else if let systemImage {
                Image(systemName: systemImage)
                    .font(.system(size: size.iconSize, weight: .semibold))
            }
            Text(title)
                .font(.system(size: size.fontSize, weight: .medium))
                .lineLimit(1)
        }
        .foregroundStyle(resolvedForeground)
    }
}

/// Native SwiftUI `.buttonStyle(.glassProminent)` capsule button for primary task-advancing actions.
struct LiquidGlassProminentButton: View {
    let title: String
    var systemImage: String? = nil
    var size: LiquidGlassButtonSize = .sm
    var tint: Color = LeverTheme.inkPrimary
    var foreground: Color = LeverTheme.canvas
    var isLoading: Bool = false
    var fullWidth: Bool = false
    let action: () -> Void

    var body: some View {
        if #available(iOS 26.0, *) {
            Button {
                Haptics.medium()
                action()
            } label: {
                labelContent
                    .padding(.horizontal, size.horizontalPadding - 3)
                    .padding(.vertical, max(1.5, size.verticalPadding - 3.5))
                    .frame(maxWidth: fullWidth ? .infinity : nil)
            }
            .buttonStyle(.glassProminent)
            .buttonBorderShape(.capsule)
            .tint(tint)
        } else {
            Button {
                Haptics.medium()
                action()
            } label: {
                labelContent
                    .padding(.horizontal, size.horizontalPadding + 2)
                    .frame(height: size.fallbackHeight)
                    .frame(maxWidth: fullWidth ? .infinity : nil)
                    .background(tint, in: Capsule())
            }
            .buttonStyle(.plain)
        }
    }

    private var labelContent: some View {
        HStack(spacing: 5.5) {
            if isLoading {
                ProgressView()
                    .controlSize(.mini)
                    .tint(foreground)
            } else if let systemImage {
                Image(systemName: systemImage)
                    .font(.system(size: size.iconSize, weight: .semibold))
            }
            Text(title)
                .font(.system(size: size.fontSize, weight: .semibold))
                .lineLimit(1)
        }
        .foregroundStyle(foreground)
    }
}

// MARK: - Liquid Glass Segmented Switcher

struct SegmentedOptionItem<T: Hashable>: Identifiable {
    let value: T
    let title: String
    var systemImage: String? = nil
    var badge: Int = 0
    var badgeTone: StatusPillTone = .neutral

    var id: T { value }
}

struct LiquidGlassSegmentedBar<T: Hashable>: View {
    let items: [SegmentedOptionItem<T>]
    @Binding var selection: T
    @Namespace private var thumbNamespace

    var body: some View {
        let row = HStack(spacing: 3) {
            ForEach(items) { item in
                let active = selection == item.value
                Button {
                    guard selection != item.value else { return }
                    Haptics.light()
                    withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                        selection = item.value
                    }
                } label: {
                    HStack(spacing: 5) {
                        if let icon = item.systemImage {
                            Image(systemName: icon)
                                .font(.system(size: 12, weight: active ? .semibold : .medium))
                        }
                        Text(item.title)
                            .font(.system(size: 13.5, weight: active ? .semibold : .medium))
                            .lineLimit(1)

                        if item.badge > 0 {
                            Text(item.badge > 99 ? "99+" : "\(item.badge)")
                                .font(.system(size: 11, weight: .semibold).monospacedDigit())
                                .foregroundStyle(badgeForeground(active: active, tone: item.badgeTone))
                                .padding(.horizontal, item.badge > 9 ? 5.5 : 0)
                                .frame(minWidth: 18, minHeight: 18)
                                .background(badgeBackground(active: active, tone: item.badgeTone), in: Capsule())
                        }
                    }
                    .foregroundStyle(active ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                    .frame(maxWidth: .infinity)
                    .frame(height: 32)
                    .background {
                        if active {
                            Capsule()
                                .fill(LeverTheme.segmentedThumb)
                                .overlay(
                                    Capsule()
                                        .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
                                )
                                .shadow(color: Color.black.opacity(0.06), radius: 3, x: 0, y: 1)
                                .matchedGeometryEffect(id: "liquidSegmentedThumb", in: thumbNamespace)
                        }
                    }
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
            }
        }
        .padding(3)

        if #available(iOS 26.0, *) {
            row.glassEffect(.regular, in: Capsule())
        } else {
            row
                .background(LeverTheme.surfaceInset, in: Capsule())
                .overlay(Capsule().strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
        }
    }

    private func badgeForeground(active: Bool, tone: StatusPillTone) -> Color {
        switch tone {
        case .attention: LeverTheme.approvalAmber
        case .danger: LeverTheme.unreadRed
        case .running, .positive: LeverTheme.runningEmerald
        case .neutral: active ? LeverTheme.surface : LeverTheme.inkSecondary
        }
    }

    private func badgeBackground(active: Bool, tone: StatusPillTone) -> Color {
        switch tone {
        case .attention: LeverTheme.approvalAmberSoft
        case .danger: LeverTheme.unreadRed.opacity(0.14)
        case .running, .positive: LeverTheme.runningEmeraldSoft
        case .neutral: active ? LeverTheme.inkPrimary : LeverTheme.surfacePill
        }
    }
}

// MARK: - Liquid Glass Search Field

struct LiquidGlassSearchField: View {
    let placeholder: String
    @Binding var text: String
    var onClose: (() -> Void)? = nil
    @FocusState private var isFocused: Bool

    var body: some View {
        LiquidGlassGroup(spacing: 8) {
            HStack(spacing: 8) {
                fieldCapsule

                if let onClose {
                    LiquidGlassIconButton(
                        systemImage: "xmark",
                        accessibilityLabel: "关闭搜索",
                        size: 38,
                        iconSize: 13.5,
                        action: {
                            text = ""
                            isFocused = false
                            onClose()
                        }
                    )
                }
            }
        }
        .onAppear {
            if onClose != nil {
                isFocused = true
            }
        }
    }

    @ViewBuilder
    private var fieldCapsule: some View {
        let inner = HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 14.5, weight: .medium))
                .foregroundStyle(LeverTheme.inkSecondary)

            TextField(placeholder, text: $text)
                .focused($isFocused)
                .font(.system(size: 14.5))
                .foregroundStyle(LeverTheme.inkPrimary)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.search)

            if !text.isEmpty {
                Button {
                    Haptics.light()
                    text = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("清空搜索词")
            }
        }
        .padding(.horizontal, 13)
        .frame(height: 38)
        .contentShape(Capsule())

        if #available(iOS 26.0, *) {
            inner.glassEffect(.regular.interactive(), in: Capsule())
        } else {
            inner
                .background(LeverTheme.surfaceInset, in: Capsule())
                .overlay(Capsule().strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
        }
    }
}

// MARK: - Unified Liquid Glass Detail Navigation Header

struct LiquidGlassNavHeader<Trailing: View>: View {
    let title: String
    var subtitle: String? = nil
    var showsTitle: Bool = true
    let onBack: () -> Void
    @ViewBuilder var trailing: () -> Trailing

    var body: some View {
        LiquidGlassGroup(spacing: 8) {
            HStack(spacing: 8) {
                LiquidGlassIconButton(
                    systemImage: "chevron.left",
                    accessibilityLabel: "返回",
                    size: 38,
                    iconSize: 16,
                    action: onBack
                )

                if showsTitle || (subtitle?.isEmpty == false) {
                    titlePill
                        .transition(.opacity.combined(with: .scale(scale: 0.96, anchor: .leading)))
                }

                Spacer(minLength: 0)

                trailing()
            }
        }
        .padding(.horizontal, 12)
        .padding(.top, 4)
        .padding(.bottom, 8)
    }

    @ViewBuilder
    private var titlePill: some View {
        let content = HStack(spacing: 6) {
            if showsTitle {
                Text(title)
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }

            if let subtitle, !subtitle.isEmpty {
                if showsTitle {
                    Text("·")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                Text(subtitle)
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .lineLimit(1)
            }
        }

        if #available(iOS 26.0, *) {
            content
                .padding(.horizontal, 13)
                .frame(height: 38)
                .glassEffect(.regular, in: Capsule())
        } else {
            content
                .padding(.horizontal, 10)
                .frame(height: 36)
                .background(LeverTheme.surfaceInset, in: Capsule())
        }
    }
}

// MARK: - Workbench Cards, Semantic Pills & Avatar Stacks

enum StatusPillTone: Hashable {
    case running
    case positive
    case attention
    case danger
    case neutral
}

struct WorkbenchStatusPill: View {
    let text: String
    var systemImage: String? = nil
    var showDot: Bool = false
    var tone: StatusPillTone = .neutral

    private var fg: Color {
        switch tone {
        case .running, .positive: LeverTheme.runningEmerald
        case .attention: LeverTheme.approvalAmber
        case .danger: LeverTheme.unreadRed
        case .neutral: LeverTheme.inkSecondary
        }
    }

    private var bg: Color {
        switch tone {
        case .running, .positive: LeverTheme.runningEmeraldSoft
        case .attention: LeverTheme.approvalAmberSoft
        case .danger: LeverTheme.unreadRed.opacity(0.12)
        case .neutral: LeverTheme.surfaceInset
        }
    }

    var body: some View {
        HStack(spacing: 4.5) {
            if let systemImage {
                Image(systemName: systemImage)
                    .font(.system(size: 10.5, weight: .semibold))
            } else if showDot {
                Circle()
                    .fill(fg)
                    .frame(width: 6, height: 6)
            }
            Text(text)
                .font(.system(size: 11.5, weight: .semibold).monospacedDigit())
                .lineLimit(1)
        }
        .foregroundStyle(fg)
        .padding(.horizontal, 8)
        .padding(.vertical, 3.5)
        .background(bg, in: Capsule())
    }
}

struct WorkbenchCard<Content: View>: View {
    var padding: CGFloat = 14
    var cornerRadius: CGFloat = 14
    @ViewBuilder let content: () -> Content

    var body: some View {
        content()
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )
    }
}

struct WorkbenchSectionHeader: View {
    let title: String
    var count: Int? = nil
    var subtitle: String? = nil

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text(title)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(LeverTheme.inkSecondary)

            if let count {
                Text("\(count)")
                    .font(.system(size: 12, weight: .medium).monospacedDigit())
                    .foregroundStyle(LeverTheme.inkTertiary)
            }

            if let subtitle, !subtitle.isEmpty {
                Spacer(minLength: 4)
                Text(subtitle)
                    .font(.system(size: 11.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
                    .lineLimit(1)
            } else {
                Spacer(minLength: 0)
            }
        }
        .padding(.horizontal, 4)
    }
}

/// Overlapping 1..4 Agent avatars matching Desktop `automation-avatar-stack`.
struct AgentAvatarStack: View {
    let store: LeverStore
    let deviceId: String
    let agentIds: [String]
    var size: CGFloat = 24

    private var uniqueIds: [String] {
        var seen = Set<String>()
        return agentIds.filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    var body: some View {
        let shown = Array(uniqueIds.prefix(4))
        if shown.isEmpty {
            Circle()
                .fill(LeverTheme.surfaceInset)
                .frame(width: size, height: size)
                .overlay(
                    Image(systemName: "person.slash")
                        .font(.system(size: size * 0.44, weight: .medium))
                        .foregroundStyle(LeverTheme.inkTertiary)
                )
        } else {
            HStack(spacing: -size * 0.28) {
                ForEach(Array(shown.enumerated()), id: \.offset) { idx, aid in
                    let rec = store.mergedIndex(for: deviceId).first { $0.kind == "agent" && $0.id == aid }
                    AgentAvatarView(
                        name: rec?.title ?? "AG",
                        avatar: rec?.avatar,
                        avatarSpec: rec?.avatarSpec,
                        deviceId: deviceId,
                        store: store,
                        seed: aid,
                        size: size
                    )
                    .overlay(Circle().strokeBorder(LeverTheme.surface, lineWidth: 1.5))
                    .zIndex(Double(shown.count - idx))
                }
            }
        }
    }
}

/// 7-dot pulse bar visualizing `Automation.recentRuns`, aligned with Desktop `AutomationSparkline`.
struct AutomationPulseDots: View {
    let runs: [AutomationRunSummary]

    private var slots: [AutomationRunSummary?] {
        let recent = Array(runs.prefix(7).reversed())
        let padCount = max(0, 7 - recent.count)
        return Array(repeating: nil, count: padCount) + recent.map { Optional($0) }
    }

    var body: some View {
        HStack(spacing: 3.5) {
            ForEach(Array(slots.enumerated()), id: \.offset) { _, item in
                RoundedRectangle(cornerRadius: 2, style: .continuous)
                    .fill(color(for: item?.status))
                    .frame(width: 4.5, height: item == nil ? 8 : 13)
            }
        }
        .accessibilityHidden(true)
    }

    private func color(for status: String?) -> Color {
        guard let status else { return LeverTheme.inkTertiary.opacity(0.22) }
        switch status {
        case "completed":
            return LeverTheme.runningEmerald
        case "running", "starting", "queued":
            return LeverTheme.syncBlue
        case "waiting_user":
            return LeverTheme.approvalAmber
        case "failed":
            return LeverTheme.unreadRed
        default:
            return LeverTheme.inkTertiary.opacity(0.45)
        }
    }
}
