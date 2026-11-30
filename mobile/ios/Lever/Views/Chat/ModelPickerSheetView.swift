import SwiftUI

/// Desktop-aligned Multi-Provider Model, Starred Favorites, Reasoning Effort, and Speed Picker.
struct ModelPickerSheetView: View {
    @Bindable var store: LeverStore
    let deviceId: String
    let agentId: String
    let defaultProviderId: String?
    let defaultModelId: String?
    let defaultEffort: String?
    let defaultSpeed: String
    let defaultBadgeText: String
    let fallbackAgent: ArchiveRecord?

    @Binding var selectedProviderId: String?
    @Binding var selectedModelId: String?
    @Binding var selectedEffort: String?
    @Binding var selectedSpeed: String?
    var showPermissionControl: Bool = false
    var defaultPermission: String? = nil
    var agentPermissionPolicy: String? = nil
    var selectedPermission: Binding<String?> = .constant(nil)
    var activeRun: ArchiveRecord? = nil
    var isUpdatingPermission: Bool = false
    var onSelectionChanged: ((String, String, String?, String) -> Void)? = nil
    var onSelectPermission: ((String, ArchiveRecord?) -> Void)? = nil
    var onToggleAllowApprovals: ((ArchiveRecord, Bool) -> Void)? = nil

    @Environment(\.dismiss) private var dismiss
    @State private var activeTab: ProviderRailTab = .provider("")
    @State private var searchText = ""
    @State private var didInitTab = false
    @FocusState private var searchFocused: Bool

    private enum ProviderRailTab: Hashable {
        case favorites
        case provider(String)
    }

    private struct ModelRowEntry: Identifiable {
        let provider: ProviderCatalog
        let model: ModelOption
        let starred: Bool
        var id: String { "\(provider.id):\(model.id)" }
    }

    private var providers: [ProviderCatalog] {
        store.providerCatalogs(deviceId: deviceId, fallbackAgent: fallbackAgent)
    }

    private var effectiveProviderId: String {
        selectedProviderId ?? defaultProviderId ?? providers.first?.id ?? ""
    }

    private var effectiveModelId: String {
        selectedModelId ?? defaultModelId ?? ""
    }

    private var availableSpeeds: [String] {
        activeModelOption?.availableSpeeds ?? []
    }

    private var effectiveSpeed: String {
        let candidate = selectedSpeed ?? defaultSpeed
        return availableSpeeds.contains(candidate) ? candidate : ""
    }

    private var starredMap: [String: Set<String>] {
        store.starredModels(deviceId: deviceId)
    }

    private var totalStarredCount: Int {
        starredMap.values.reduce(0) { $0 + $1.count }
    }

    private var activeProvider: ProviderCatalog? {
        providers.first(where: { $0.id == effectiveProviderId }) ?? providers.first
    }

    private var activeModelOption: ModelOption? {
        guard !effectiveModelId.isEmpty else { return nil }
        if let prov = activeProvider,
           let match = (prov.models ?? []).first(where: { $0.id == effectiveModelId }) {
            return match
        }
        if effectiveProviderId.isEmpty || effectiveProviderId == fallbackAgent?.provider,
           let match = (fallbackAgent?.models ?? []).first(where: { $0.id == effectiveModelId }) {
            return match
        }
        return nil
    }

    private var activeModelDisplayName: String {
        if let opt = activeModelOption { return opt.compactDisplayName }
        return compactModelDisplayName(effectiveModelId)
    }

    private var activeEntryId: String {
        "\(effectiveProviderId):\(effectiveModelId)"
    }

    private var hasDockControls: Bool {
        !availableEfforts.isEmpty || !availableSpeeds.isEmpty
    }

    private var visibleEntries: [ModelRowEntry] {
        let q = searchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let sourceProviders: [ProviderCatalog]
        let onlyStarred: Bool
        switch activeTab {
        case .favorites:
            sourceProviders = providers
            onlyStarred = true
        case .provider(let pid):
            if let match = providers.first(where: { $0.id == pid }) {
                sourceProviders = [match]
            } else {
                sourceProviders = activeProvider.map { [$0] } ?? []
            }
            onlyStarred = false
        }

        var entries: [ModelRowEntry] = []
        for prov in sourceProviders {
            let starredSet = starredMap[prov.id] ?? []
            var list = prov.models ?? []
            if !onlyStarred && prov.id == effectiveProviderId && !effectiveModelId.isEmpty && !list.contains(where: { $0.id == effectiveModelId }) {
                list.insert(
                    ModelOption(id: effectiveModelId, name: effectiveModelId, description: nil, resolvedModel: nil, efforts: nil, defaultEffort: nil, fast: nil, speeds: nil),
                    at: 0
                )
            }
            for m in list {
                let isStar = starredSet.contains(m.id)
                if onlyStarred && !isStar { continue }
                if !q.isEmpty {
                    let hay = [m.displayName, m.compactDisplayName, m.id, m.resolvedModel ?? "", onlyStarred ? prov.name : ""]
                        .joined(separator: " ")
                        .lowercased()
                    if !hay.contains(q) { continue }
                }
                entries.append(ModelRowEntry(provider: prov, model: m, starred: isStar))
            }
        }

        return entries.filter(\.starred) + entries.filter { !$0.starred }
    }

    private var availableEfforts: [String] {
        activeModelOption?.efforts ?? []
    }

    private var effectiveEffort: String {
        if let e = selectedEffort, !e.isEmpty { return e }
        if selectedModelId == nil && selectedProviderId == nil, let def = defaultEffort, !def.isEmpty {
            return def
        }
        if let def = activeModelOption?.defaultEffort, !def.isEmpty {
            return def
        }
        return availableEfforts.last ?? ""
    }

    private var globalPermissionMode: String {
        store.effectiveGlobalPermissionMode(for: deviceId)
    }

    private var activePermissionCatalog: PermissionHelper.EffectiveCatalog {
        PermissionHelper.effectiveCatalog(
            for: activeProvider,
            fallbackProviderType: effectiveProviderId,
            globalMode: globalPermissionMode
        )
    }

    private var matchingActiveRun: ArchiveRecord? {
        guard let run = activeRun,
              (run.status == "running" || run.status == "waiting_user"),
              let rp = run.provider, !rp.isEmpty,
              rp == effectiveProviderId else {
            return nil
        }
        return run
    }

    private var livePermissionRun: ArchiveRecord? {
        guard let run = matchingActiveRun, run.permissionMutable == true else { return nil }
        return run
    }

    private var approvalRun: ArchiveRecord? {
        guard let run = matchingActiveRun,
              (run.permission == "ask" || run.allowApprovals == true) else {
            return nil
        }
        return run
    }

    private var effectivePermissionId: String {
        let cat = activePermissionCatalog
        if let explicit = selectedPermission.wrappedValue, !explicit.isEmpty {
            if cat.find(explicit) != nil { return explicit }
        }
        if let live = livePermissionRun, let lp = live.permission, !lp.isEmpty, cat.find(lp) != nil {
            return lp
        }
        let sameProviderAsDefault = selectedProviderId == nil || selectedProviderId == defaultProviderId
        if sameProviderAsDefault, let defPerm = defaultPermission, !defPerm.isEmpty, cat.find(defPerm) != nil {
            return defPerm
        }
        return cat.resolveAgentPolicy(agentPermissionPolicy ?? fallbackAgent?.permission)
    }

    private var activePermissionOption: PermissionOption? {
        activePermissionCatalog.find(effectivePermissionId)
    }

    private var permissionMenuHeader: String {
        let cat = activePermissionCatalog
        let currentLabel = PermissionHelper.label(
            providerType: cat.providerType,
            optionId: effectivePermissionId,
            fallbackName: activePermissionOption?.name
        )
        if let run = matchingActiveRun {
            if livePermissionRun != nil {
                if let activePerm = run.permission, !activePerm.isEmpty, activePerm != effectivePermissionId {
                    let activeLabel = PermissionHelper.label(
                        providerType: cat.providerType,
                        optionId: activePerm,
                        fallbackName: cat.find(activePerm)?.name
                    )
                    return "执行权限 · 本轮 \(activeLabel)，下轮 \(currentLabel)"
                }
                return "执行权限 · \(currentLabel)（支持实时切换）"
            }
            return "执行权限 · \(currentLabel)（下条消息生效）"
        }
        return "执行权限 · \(currentLabel)"
    }

    var body: some View {
        NavigationStack {
            ScrollViewReader { proxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        if visibleEntries.isEmpty {
                            emptyState
                        } else {
                            ForEach(Array(visibleEntries.enumerated()), id: \.element.id) { idx, entry in
                                modelRow(entry)
                                    .id(entry.id)
                                if idx < visibleEntries.count - 1 {
                                    Rectangle()
                                        .fill(LeverTheme.hairline)
                                        .frame(height: 0.5)
                                        .padding(.leading, 16)
                                }
                            }
                        }
                    }
                    .background(LeverTheme.surface)
                    .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 14, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                }
                .scrollDismissesKeyboard(.interactively)
                .background(LeverTheme.canvas)
                .safeAreaInset(edge: .top, spacing: 0) {
                    VStack(spacing: 0) {
                        providerRail
                        searchBar
                        Rectangle().fill(LeverTheme.hairline).frame(height: 0.5)
                    }
                }
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    if !searchFocused && hasDockControls {
                        pinnedControlsDock
                            .transition(.move(edge: .bottom).combined(with: .opacity))
                    }
                }
                .onChange(of: activeTab) { _, _ in
                    scrollToSelectedModel(proxy: proxy)
                }
                .onChange(of: didInitTab) { _, initialized in
                    if initialized {
                        scrollToSelectedModel(proxy: proxy)
                    }
                }
            }
            .animation(.easeInOut(duration: 0.16), value: searchFocused)
            .background(LeverTheme.canvas)
            .navigationTitle("模型与推理强度")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if showPermissionControl && !activePermissionCatalog.permissions.isEmpty {
                    ToolbarItem(placement: .topBarLeading) {
                        permissionToolbarMenu
                    }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button("完成") { dismiss() }
                        .fontWeight(.semibold)
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
            .task {
                if !didInitTab {
                    if starredMap[effectiveProviderId]?.contains(effectiveModelId) == true && totalStarredCount > 0 {
                        activeTab = .favorites
                    } else if !effectiveProviderId.isEmpty {
                        activeTab = .provider(effectiveProviderId)
                    } else if let first = providers.first {
                        activeTab = .provider(first.id)
                    }
                    didInitTab = true
                }
                await store.loadComposerMeta(deviceId: deviceId, agentId: agentId)
                if case .provider(let pid) = activeTab, pid.isEmpty, let first = providers.first {
                    activeTab = .provider(first.id)
                }
            }
        }
    }

    private var permissionToolbarMenu: some View {
        let cat = activePermissionCatalog
        let autoApproving = approvalRun?.allowApprovals == true
        let appearance = PermissionHelper.appearance(for: activePermissionOption, autoApproving: autoApproving)
        let currentLabel = PermissionHelper.label(
            providerType: cat.providerType,
            optionId: effectivePermissionId,
            fallbackName: activePermissionOption?.name
        )
        let isLegacyCurrent = !effectivePermissionId.isEmpty
            && !cat.permissions.contains(where: { $0.id == effectivePermissionId })

        return Menu {
            Section(permissionMenuHeader) {
                ForEach(cat.permissions) { opt in
                    let isSelected = opt.id == effectivePermissionId
                    let optLabel = PermissionHelper.label(
                        providerType: cat.providerType,
                        optionId: opt.id,
                        fallbackName: opt.name
                    )
                    let baseDetail = PermissionHelper.detail(providerType: cat.providerType, option: opt)
                    let subtitle: String = {
                        if matchingActiveRun != nil && opt.nextTurnOnly == true {
                            return baseDetail.isEmpty ? "下条消息生效" : "\(baseDetail)（下条消息生效）"
                        }
                        return baseDetail
                    }()
                    let optAppearance = PermissionHelper.appearance(for: opt)
                    Button {
                        Haptics.light()
                        let liveTarget = (opt.nextTurnOnly == true) ? nil : livePermissionRun
                        if liveTarget == nil {
                            selectedPermission.wrappedValue = opt.id
                        }
                        onSelectPermission?(opt.id, liveTarget)
                    } label: {
                        Text(optLabel)
                        if !subtitle.isEmpty {
                            Text(subtitle)
                        }
                        Image(systemName: isSelected ? "checkmark" : optAppearance.symbol)
                    }
                }
                if isLegacyCurrent {
                    Text("当前已保存：\(currentLabel)")
                }
            }

            if let run = approvalRun, let onToggleAllowApprovals {
                Section {
                    if run.allowApprovals == true {
                        Button {
                            Haptics.light()
                            onToggleAllowApprovals(run, false)
                        } label: {
                            Label("本次运行恢复询问", systemImage: "shield.lefthalf.filled")
                        }
                    } else {
                        Button {
                            Haptics.light()
                            onToggleAllowApprovals(run, true)
                        } label: {
                            Text("本轮自动批准")
                            Text("本轮内可单次批准的操作将自动获准")
                            Image(systemName: "checkmark.shield")
                        }
                    }
                }
            }
        } label: {
            Group {
                if isUpdatingPermission {
                    ProgressView()
                        .controlSize(.small)
                } else {
                    Image(systemName: appearance.symbol)
                        .font(.system(size: 16, weight: .medium))
                        .foregroundStyle(appearance.color)
                }
            }
            .frame(width: 32, height: 32)
            .contentShape(Rectangle())
        }
        .disabled(isUpdatingPermission)
        .accessibilityLabel("执行权限：\(autoApproving ? "\(currentLabel)，本轮自动批准" : currentLabel)")
    }

    private func scrollToSelectedModel(proxy: ScrollViewProxy) {
        let targetId = activeEntryId
        guard visibleEntries.contains(where: { $0.id == targetId }) else { return }
        DispatchQueue.main.async {
            proxy.scrollTo(targetId, anchor: .center)
        }
    }

    // MARK: - Provider Rail (Favorites + All Enabled Providers with Authentic Icons)

    private var providerRail: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 7) {
                railChip(
                    tab: .favorites,
                    title: totalStarredCount > 0 ? "收藏 \(totalStarredCount)" : "收藏",
                    icon: {
                        Image(systemName: "star.fill")
                            .font(.system(size: 12, weight: .semibold))
                    }
                )

                ForEach(providers) { prov in
                    railChip(
                        tab: .provider(prov.id),
                        title: prov.name,
                        icon: {
                            ProviderIconView(
                                providerId: prov.id,
                                providerType: prov.type,
                                pluginId: prov.pluginId,
                                size: 15
                            )
                        }
                    )
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
        }
        .background(LeverTheme.surface)
    }

    private func railChip<Icon: View>(
        tab: ProviderRailTab,
        title: String,
        @ViewBuilder icon: () -> Icon
    ) -> some View {
        let selected = activeTab == tab
        return Button {
            Haptics.light()
            withAnimation(.easeInOut(duration: 0.16)) {
                activeTab = tab
            }
        } label: {
            HStack(spacing: 6) {
                icon()
                Text(title)
                    .font(.system(size: 13, weight: selected ? .semibold : .medium))
                    .lineLimit(1)
            }
            .foregroundStyle(selected ? LeverTheme.surface : LeverTheme.inkSecondary)
            .padding(.horizontal, 11)
            .frame(height: 34)
            .background(selected ? LeverTheme.inkPrimary : LeverTheme.surfaceInset)
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    // MARK: - Search Bar

    private var searchBar: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(LeverTheme.inkTertiary)
            TextField("搜索模型或 Provider", text: $searchText)
                .font(.system(size: 14))
                .foregroundStyle(LeverTheme.inkPrimary)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .focused($searchFocused)
            if !searchText.isEmpty {
                Button {
                    searchText = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                .buttonStyle(.plain)
            }
        }
        .padding(.horizontal, 11)
        .frame(height: 36)
        .background(LeverTheme.surfaceInset)
        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .padding(.horizontal, 14)
        .padding(.bottom, 10)
        .background(LeverTheme.surface)
    }

    // MARK: - Model Row (With Provider Icon in Favorites + Synced Star Toggle)

    private func rowModelTitle(for entry: ModelRowEntry) -> String {
        let type = entry.provider.type.lowercased()
        let isSingleFamily = type == "codex"
            || type == "claude"
            || type == "antigravity"
            || entry.provider.pluginId == "lever.dsh"
        return isSingleFamily ? entry.model.compactDisplayName : entry.model.displayName
    }

    private func modelRow(_ entry: ModelRowEntry) -> some View {
        let isSelected = entry.provider.id == effectiveProviderId && entry.model.id == effectiveModelId
        let isDefault = entry.provider.id == defaultProviderId && entry.model.id == defaultModelId
        let inFavoritesTab = activeTab == .favorites

        return HStack(spacing: 10) {
            Button {
                selectModel(entry)
            } label: {
                HStack(spacing: 10) {
                    if inFavoritesTab {
                        ProviderIconView(
                            providerId: entry.provider.id,
                            providerType: entry.provider.type,
                            pluginId: entry.provider.pluginId,
                            size: 18
                        )
                    }

                    VStack(alignment: .leading, spacing: 2.5) {
                        HStack(spacing: 6) {
                            Text(rowModelTitle(for: entry))
                                .font(.system(size: 14.5, weight: isSelected ? .semibold : .regular))
                                .foregroundStyle(LeverTheme.inkPrimary)
                                .lineLimit(1)

                            if isDefault {
                                Text(defaultBadgeText)
                                    .font(.system(size: 10.5, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 1.5)
                                    .background(LeverTheme.surfaceInset)
                                    .clipShape(Capsule())
                            }
                        }

                        let sub = [
                            inFavoritesTab ? entry.provider.name : nil,
                            entry.model.subtitleText,
                        ]
                        .compactMap { $0 }
                        .filter { !$0.isEmpty }
                        .joined(separator: " · ")

                        if !sub.isEmpty {
                            Text(sub)
                                .font(.system(size: 11.5))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .lineLimit(1)
                        }
                    }

                    Spacer(minLength: 6)

                    if isSelected {
                        Image(systemName: "checkmark")
                            .font(.system(size: 13.5, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            // Star / Favorite Toggle (bidirectionally synced with Lever Desktop!)
            Button {
                store.toggleStarredModel(
                    deviceId: deviceId,
                    providerId: entry.provider.id,
                    modelId: entry.model.id
                )
            } label: {
                Image(systemName: entry.starred ? "star.fill" : "star")
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(entry.starred ? LeverTheme.approvalAmber : LeverTheme.inkTertiary.opacity(0.65))
                    .frame(width: 30, height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(entry.starred ? "取消收藏" : "收藏模型")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
    }

    // MARK: - Pinned Bottom Controls Dock (Always Visible Without Scrolling)

    private var pinnedControlsDock: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !availableEfforts.isEmpty {
                effortSection
            }
            if !availableSpeeds.isEmpty {
                speedSection
            }
        }
        .padding(.horizontal, 14)
        .padding(.top, 11)
        .padding(.bottom, 12)
        .background(LeverTheme.surface, ignoresSafeAreaEdges: .bottom)
        .overlay(alignment: .top) {
            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)
        }
    }

    // MARK: - Reasoning Effort Section

    private var effortSection: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                Text("推理强度")
                    .font(.system(size: 12.5, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkSecondary)

                Spacer(minLength: 8)

                if !activeModelDisplayName.isEmpty {
                    Text(activeModelDisplayName)
                        .font(.system(size: 11.5, weight: .medium))
                        .foregroundStyle(LeverTheme.inkTertiary)
                        .lineLimit(1)
                }
            }
            .padding(.horizontal, 2)

            if availableEfforts.count <= 5 {
                HStack(spacing: 3) {
                    ForEach(availableEfforts, id: \.self) { effort in
                        effortSegment(effort, expands: true)
                    }
                }
                .padding(3)
                .background(LeverTheme.surfaceInset)
                .clipShape(RoundedRectangle(cornerRadius: 10.5, style: .continuous))
            } else {
                ScrollViewReader { proxy in
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 4) {
                            ForEach(availableEfforts, id: \.self) { effort in
                                effortSegment(effort, expands: false)
                                    .id(effort.lowercased())
                            }
                        }
                        .padding(3)
                    }
                    .background(LeverTheme.surfaceInset)
                    .clipShape(RoundedRectangle(cornerRadius: 10.5, style: .continuous))
                    .onAppear {
                        let target = effectiveEffort.lowercased()
                        if !target.isEmpty {
                            proxy.scrollTo(target, anchor: .center)
                        }
                    }
                }
            }
        }
    }

    private func effortSegment(_ effort: String, expands: Bool) -> some View {
        let isSelected = EffortMapper.normalizeKey(effort) == EffortMapper.normalizeKey(effectiveEffort)
        return Button {
            Haptics.light()
            withAnimation(.easeInOut(duration: 0.14)) {
                selectedEffort = effort
            }
            onSelectionChanged?(effectiveProviderId, effectiveModelId, effort, effectiveSpeed)
        } label: {
            Text(formatEffortLabel(effort))
                .font(.system(size: 12.5, weight: isSelected ? .semibold : .medium))
                .lineLimit(1)
                .minimumScaleFactor(0.82)
                .foregroundStyle(isSelected ? LeverTheme.surface : LeverTheme.inkSecondary)
                .padding(.horizontal, expands ? 4 : 12)
                .frame(maxWidth: expands ? .infinity : nil)
                .frame(height: 32)
                .background(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .fill(isSelected ? LeverTheme.inkPrimary : Color.clear)
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    // MARK: - Speed Section (Compact Inline Row: Standard / Fast / Ultrafast)

    private var speedSection: some View {
        HStack(spacing: 10) {
            Text("响应速度")
                .font(.system(size: 12.5, weight: .semibold))
                .foregroundStyle(LeverTheme.inkSecondary)
                .padding(.leading, 2)

            Spacer(minLength: 6)

            HStack(spacing: 3) {
                speedChip(title: "标准", speed: "")
                if availableSpeeds.contains("fast") {
                    speedChip(title: "快速", speed: "fast")
                }
                if availableSpeeds.contains("ultrafast") {
                    speedChip(title: "极速", speed: "ultrafast")
                }
            }
            .padding(3)
            .background(LeverTheme.surfaceInset)
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        }
    }

    private func speedChip(title: String, speed: String) -> some View {
        let isSelected = effectiveSpeed == speed
        return Button {
            Haptics.light()
            withAnimation(.easeInOut(duration: 0.14)) {
                selectedSpeed = speed
            }
            let currentEffort = effectiveEffort.isEmpty ? nil : effectiveEffort
            onSelectionChanged?(effectiveProviderId, effectiveModelId, currentEffort, speed)
        } label: {
            HStack(spacing: 4) {
                if !speed.isEmpty {
                    SpeedIconView(speed: speed, size: 11)
                }
                Text(title)
                    .font(.system(size: 12.5, weight: isSelected ? .semibold : .medium))
                    .lineLimit(1)
            }
            .foregroundStyle(isSelected ? LeverTheme.surface : LeverTheme.inkSecondary)
            .padding(.horizontal, 11)
            .frame(height: 30)
            .background(
                RoundedRectangle(cornerRadius: 7.5, style: .continuous)
                    .fill(isSelected ? LeverTheme.inkPrimary : Color.clear)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private var emptyState: some View {
        VStack(spacing: 8) {
            Image(systemName: activeTab == .favorites ? "star" : "magnifyingglass")
                .font(.system(size: 24, weight: .light))
                .foregroundStyle(LeverTheme.inkTertiary)
            Text(activeTab == .favorites && searchText.isEmpty ? "暂无收藏模型，点击任意模型右侧星标即可收藏并同步桌面" : "未找到匹配的模型")
                .font(.system(size: 13))
                .foregroundStyle(LeverTheme.inkTertiary)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 34)
        .padding(.horizontal, 20)
    }

    private func selectModel(_ entry: ModelRowEntry) {
        Haptics.light()
        let previousProviderId = effectiveProviderId
        let previousPermissionCatalog = activePermissionCatalog
        let previousExplicitPermission = selectedPermission.wrappedValue
        let previousEffort = effectiveEffort
        let previousEfforts = availableEfforts
        let previousSpeed = effectiveSpeed
        searchFocused = false
        selectedProviderId = entry.provider.id
        selectedModelId = entry.model.id

        // Harmonize explicit permission across providers when switching provider.
        if showPermissionControl && entry.provider.id != previousProviderId {
            let targetCatalog = PermissionHelper.effectiveCatalog(
                for: entry.provider,
                fallbackProviderType: entry.provider.id,
                globalMode: globalPermissionMode
            )
            if let prevPerm = previousExplicitPermission, !prevPerm.isEmpty {
                selectedPermission.wrappedValue = PermissionHelper.mapPermission(
                    prevPerm,
                    from: previousPermissionCatalog,
                    to: targetCatalog
                )
            } else {
                selectedPermission.wrappedValue = nil
            }
        }

        // Harmonize effort for the newly chosen model while preserving the user's effort habit across scales.
        let efforts = entry.model.efforts ?? []
        let nextEffort = EffortMapper.harmonize(
            previousEffort: previousEffort,
            previousEfforts: previousEfforts,
            targetEfforts: efforts,
            targetDefault: entry.model.defaultEffort
        )
        selectedEffort = nextEffort

        let nextSpeeds = entry.model.availableSpeeds
        let nextSpeed = (!previousSpeed.isEmpty && nextSpeeds.contains(previousSpeed)) ? previousSpeed : ""
        selectedSpeed = nextSpeed

        onSelectionChanged?(entry.provider.id, entry.model.id, nextEffort, nextSpeed)

        // Refresh skills for the newly selected provider in background
        Task {
            await store.loadComposerMeta(deviceId: deviceId, agentId: agentId, providerId: entry.provider.id)
        }
        if efforts.isEmpty && nextSpeeds.isEmpty {
            dismiss()
        }
    }
}
