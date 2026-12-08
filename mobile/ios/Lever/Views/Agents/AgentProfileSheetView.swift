import SwiftUI

// MARK: - Shared Monochrome Inline Segmented Control (Zero Focus Ring)

struct MonochromeSegmentedControl<T: Hashable>: View {
    let options: [(value: T, label: String)]
    @Binding var selection: T

    var body: some View {
        HStack(spacing: 3) {
            ForEach(Array(options.enumerated()), id: \.offset) { _, opt in
                let active = selection == opt.value
                Button {
                    guard selection != opt.value else { return }
                    Haptics.light()
                    selection = opt.value
                } label: {
                    Text(opt.label)
                        .font(.system(size: 12.5, weight: active ? .semibold : .medium))
                        .foregroundStyle(active ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                        .frame(maxWidth: .infinity)
                        .frame(height: 30)
                        .background(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .fill(active ? LeverTheme.segmentedThumb : Color.clear)
                        )
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .padding(3)
        .background(
            RoundedRectangle(cornerRadius: 9, style: .continuous)
                .fill(LeverTheme.surfaceInset)
        )
    }
}

// MARK: - Admin Runtime / Model / Effort / Speed Picker Sheet

struct AdminRuntimePickerSheetView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore
    let deviceId: String

    @Binding var providerId: String
    @Binding var modelId: String
    @Binding var effort: String
    @Binding var speed: String
    @Binding var selectedProviderCapabilities: ProviderCapabilities?

    @State private var providers: [AdminProviderChoice] = []
    @State private var modelsByProvider: [String: [ModelOption]] = [:]
    @State private var isLoadingProviders = true
    @State private var isLoadingModels = false
    @State private var searchQuery = ""

    private var activeProvider: AdminProviderChoice? {
        providers.first { $0.id == providerId } ?? providers.first(where: \.available) ?? providers.first
    }

    private var currentModels: [ModelOption] {
        guard let pid = activeProvider?.id else { return [] }
        let all = modelsByProvider[pid] ?? []
        let q = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !q.isEmpty else { return all }
        return all.filter {
            $0.displayName.lowercased().contains(q)
                || $0.id.lowercased().contains(q)
                || ($0.subtitleText?.lowercased().contains(q) == true)
        }
    }

    private var activeModelOption: ModelOption? {
        guard let pid = activeProvider?.id else { return nil }
        return (modelsByProvider[pid] ?? []).first { $0.id == modelId }
    }

    var body: some View {
        NavigationStack {
            Group {
                if isLoadingProviders {
                    ProgressView()
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 16) {
                            if providers.count > 1 {
                                ScrollView(.horizontal, showsIndicators: false) {
                                    HStack(spacing: 8) {
                                        ForEach(providers) { prov in
                                            let selected = prov.id == activeProvider?.id
                                            Button {
                                                guard prov.available || selected else { return }
                                                Haptics.light()
                                                providerId = prov.id
                                                selectedProviderCapabilities = prov.capabilities
                                                Task { await ensureModelsLoaded(for: prov.id, selectDefaultIfNeeded: true) }
                                            } label: {
                                                HStack(spacing: 5) {
                                                    Circle()
                                                        .fill(prov.available ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                                                        .frame(width: 6, height: 6)
                                                    Text(prov.name)
                                                        .font(.system(size: 13, weight: selected ? .semibold : .medium))
                                                }
                                                .foregroundStyle(selected ? LeverTheme.canvas : (prov.available ? LeverTheme.inkPrimary : LeverTheme.inkTertiary))
                                                .padding(.horizontal, 12)
                                                .frame(height: 32)
                                                .background(
                                                    Capsule()
                                                        .fill(selected ? LeverTheme.inkPrimary : LeverTheme.surface)
                                                        .overlay(
                                                            Capsule()
                                                                .strokeBorder(selected ? Color.clear : LeverTheme.hairline, lineWidth: 0.5)
                                                        )
                                                )
                                            }
                                            .buttonStyle(.plain)
                                        }
                                    }
                                }
                            }

                            if let opt = activeModelOption {
                                let efforts = opt.efforts ?? []
                                let speeds = opt.availableSpeeds
                                if !efforts.isEmpty || !speeds.isEmpty {
                                    VStack(alignment: .leading, spacing: 10) {
                                        if !efforts.isEmpty {
                                            HStack {
                                                Text("思考强度")
                                                    .font(.system(size: 12, weight: .medium))
                                                    .foregroundStyle(LeverTheme.inkSecondary)
                                                Spacer()
                                            }
                                            MonochromeSegmentedControl(
                                                options: efforts.map { ($0, formatEffortLabel($0)) },
                                                selection: Binding(
                                                    get: { effort.isEmpty ? (opt.defaultEffort ?? efforts.last ?? "") : effort },
                                                    set: { effort = $0 }
                                                )
                                            )
                                        }
                                        if !speeds.isEmpty {
                                            HStack {
                                                Text("生成速度")
                                                    .font(.system(size: 12, weight: .medium))
                                                    .foregroundStyle(LeverTheme.inkSecondary)
                                                Spacer()
                                            }
                                            let speedOpts: [(String, String)] = [("", "标准")] + speeds.map {
                                                ($0, $0 == "ultrafast" ? "极速" : "快速")
                                            }
                                            MonochromeSegmentedControl(options: speedOpts, selection: $speed)
                                        }
                                    }
                                    .padding(12)
                                    .background(
                                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                                            .fill(LeverTheme.surface)
                                            .overlay(
                                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                                    .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                                            )
                                    )
                                }
                            }

                            if (modelsByProvider[activeProvider?.id ?? ""] ?? []).count > 6 {
                                HStack(spacing: 8) {
                                    Image(systemName: "magnifyingglass")
                                        .font(.system(size: 13))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                    TextField("搜索模型", text: $searchQuery)
                                        .font(.system(size: 14))
                                        .textInputAutocapitalization(.never)
                                        .autocorrectionDisabled()
                                }
                                .padding(.horizontal, 12)
                                .frame(height: 36)
                                .background(
                                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                                        .fill(LeverTheme.surface)
                                        .overlay(
                                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                                        )
                                )
                            }

                            if isLoadingModels {
                                HStack {
                                    Spacer()
                                    ProgressView()
                                    Spacer()
                                }
                                .padding(.vertical, 24)
                            } else if currentModels.isEmpty {
                                Text("当前运行时未返回模型列表")
                                    .font(.system(size: 13))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .frame(maxWidth: .infinity, alignment: .center)
                                    .padding(.vertical, 20)
                            } else {
                                VStack(spacing: 0) {
                                    ForEach(Array(currentModels.enumerated()), id: \.element.id) { idx, item in
                                        let isSelected = item.id == modelId
                                        Button {
                                            Haptics.light()
                                            let prevEfforts = activeModelOption?.efforts
                                            modelId = item.id
                                            effort = EffortMapper.harmonize(
                                                previousEffort: effort,
                                                previousEfforts: prevEfforts,
                                                targetEfforts: item.efforts ?? [],
                                                targetDefault: item.defaultEffort
                                            ) ?? ""
                                            if !speed.isEmpty && !item.availableSpeeds.contains(speed) {
                                                speed = ""
                                            }
                                        } label: {
                                            HStack(spacing: 10) {
                                                VStack(alignment: .leading, spacing: 2) {
                                                    Text(item.displayName)
                                                        .font(.system(size: 14, weight: isSelected ? .semibold : .regular))
                                                        .foregroundStyle(LeverTheme.inkPrimary)
                                                    if let sub = item.subtitleText {
                                                        Text(sub)
                                                            .font(.system(size: 11))
                                                            .foregroundStyle(LeverTheme.inkTertiary)
                                                            .lineLimit(1)
                                                    }
                                                }
                                                Spacer()
                                                if isSelected {
                                                    Image(systemName: "checkmark")
                                                        .font(.system(size: 13, weight: .semibold))
                                                        .foregroundStyle(LeverTheme.inkPrimary)
                                                }
                                            }
                                            .padding(.horizontal, 14)
                                            .padding(.vertical, 11)
                                            .contentShape(Rectangle())
                                        }
                                        .buttonStyle(.plain)

                                        if idx < currentModels.count - 1 {
                                            Divider()
                                                .overlay(LeverTheme.hairline)
                                                .padding(.leading, 14)
                                        }
                                    }
                                }
                                .background(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .fill(LeverTheme.surface)
                                        .overlay(
                                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                                        )
                                )
                            }
                        }
                        .padding(.horizontal, 18)
                        .padding(.top, 12)
                        .padding(.bottom, 32)
                    }
                }
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("运行时与模型")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("完成") {
                        dismiss()
                    }
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
            .task {
                await bootstrapCatalogs()
            }
        }
        .presentationDetents([.fraction(0.76), .large])
        .presentationDragIndicator(.visible)
    }

    @MainActor
    private func bootstrapCatalogs() async {
        isLoadingProviders = true
        defer { isLoadingProviders = false }
        if let fetched = try? await store.fetchAdminProviders(deviceId: deviceId) {
            providers = fetched
            if providerId.isEmpty, let def = fetched.first(where: \.available) ?? fetched.first {
                providerId = def.id
            }
            selectedProviderCapabilities = providers.first(where: { $0.id == providerId })?.capabilities
            if !providerId.isEmpty {
                await ensureModelsLoaded(for: providerId, selectDefaultIfNeeded: modelId.isEmpty)
            }
        }
    }

    @MainActor
    private func ensureModelsLoaded(for pid: String, selectDefaultIfNeeded: Bool) async {
        if modelsByProvider[pid] == nil {
            isLoadingModels = true
            defer { isLoadingModels = false }
            let list = (try? await store.fetchAdminModels(deviceId: deviceId, providerId: pid)) ?? []
            modelsByProvider[pid] = list
        }
        let list = modelsByProvider[pid] ?? []
        if selectDefaultIfNeeded || !list.contains(where: { $0.id == modelId }) {
            if let first = list.first {
                modelId = first.id
                effort = first.defaultEffort ?? first.efforts?.last ?? ""
                speed = ""
            }
        }
    }
}

// MARK: - Admin Access Guide Sheet (When No Online Admin Host Exists)

struct AdminAccessGuideSheet: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("需要在线的管理权限设备")
                            .font(.system(size: 17, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Text("创建或修改 Agent 配置需要在桌面端 Lever 的「设置 → 远程与设备」中将访问级别设为「管理权限」，并保持设备在线。")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }

                    if !store.hostDevices.isEmpty {
                        VStack(spacing: 0) {
                            ForEach(Array(store.hostDevices.enumerated()), id: \.element.id) { idx, dev in
                                HStack(spacing: 10) {
                                    Circle()
                                        .fill(dev.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                                        .frame(width: 7, height: 7)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(dev.name)
                                            .font(.system(size: 14, weight: .medium))
                                            .foregroundStyle(LeverTheme.inkPrimary)
                                        Text(dev.online ? store.accessLevelDisplayName(dev.node?.accessLevel) : "离线")
                                            .font(.system(size: 12))
                                            .foregroundStyle(LeverTheme.inkSecondary)
                                    }
                                    Spacer()
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 11)

                                if idx < store.hostDevices.count - 1 {
                                    Divider()
                                        .overlay(LeverTheme.hairline)
                                        .padding(.leading, 31)
                                }
                            }
                        }
                        .background(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .fill(LeverTheme.surface)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                                )
                        )
                    }
                }
                .padding(.horizontal, 20)
                .padding(.top, 16)
                .padding(.bottom, 28)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("创建 Agent")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("知道了") { dismiss() }
                        .font(.system(size: 15, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
        }
        .presentationDetents([.medium])
        .presentationDragIndicator(.visible)
    }
}

// MARK: - Create Agent Sheet (Blank & Duplicate From Existing)

struct CreateAgentSheetView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore
    var initialDeviceId: String? = nil
    var initialTemplate: ArchiveRecord? = nil

    @State private var selectedDeviceId: String = ""
    @State private var creationMode: String = "blank" // "blank" | "duplicate"
    @State private var selectedTemplateId: String = ""

    @State private var avatarSpec: AvatarSpec? = AvatarSpec(kind: "lucide", value: "Bot", color: "gradient-prism")
    @State private var name: String = ""
    @State private var descriptionText: String = ""
    @State private var instructions: String = ""

    @State private var selectedProjectId: String? = nil
    @State private var selectedProjectName: String? = nil
    @State private var selectedRoots: [PeerRootInput] = []
    @State private var primaryRootId: String = "root"

    @State private var providerId: String = ""
    @State private var modelId: String = ""
    @State private var effort: String = ""
    @State private var speed: String = ""
    @State private var providerCaps: ProviderCapabilities? = nil
    @State private var permission: String = ""

    @State private var selectedSkillIds: Set<String> = []
    @State private var disabledSkillNames: Set<String> = []
    @State private var hasModifiedSkills = false

    @State private var delegationPolicy: String = ""
    @State private var delegationRules: [DelegationRuleSpec] = []
    @State private var acceptDelegations: Bool = true
    @State private var allowRemoteDelegation: Bool = true
    @State private var maxDelegationDepth: Int = 0
    @State private var delegationWaitMode: String = ""

    @State private var showMoreOptions = false
    @State private var showingAvatarPicker = false
    @State private var showingDirectoryPicker = false
    @State private var showingRuntimePicker = false
    @State private var showingInstructionsEditor = false
    @State private var showingSkillsPicker = false
    @State private var showingCollaboratorsPicker = false

    @State private var isCreating = false
    @State private var submitError: String?

    private var manageableDevices: [DeviceInfo] {
        store.adminManageableDevices
    }

    private var templatesOnDevice: [ArchiveRecord] {
        guard !selectedDeviceId.isEmpty else { return [] }
        return store.mergedIndex(for: selectedDeviceId).filter { $0.kind == "agent" }
    }

    private var canCreate: Bool {
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasScope = (selectedProjectId?.isEmpty == false) || !selectedRoots.isEmpty
        return !selectedDeviceId.isEmpty && !trimmedName.isEmpty && hasScope && !isCreating
    }

    private var scopeSummaryText: String {
        if let pName = selectedProjectName, !pName.isEmpty {
            return pName
        }
        if !selectedRoots.isEmpty {
            let labels = selectedRoots.map { $0.displayLabel.isEmpty ? ($0.directory ?? $0.path ?? $0.id) : $0.displayLabel }
            return labels.joined(separator: " · ")
        }
        return "选择项目或目录"
    }

    private var runtimeSummaryText: String {
        if !modelId.isEmpty {
            var parts = [compactModelDisplayName(modelId)]
            if !effort.isEmpty { parts.append(formatEffortLabel(effort)) }
            if speed == "ultrafast" { parts.append("极速") }
            else if speed == "fast" { parts.append("快速") }
            return parts.joined(separator: " · ")
        }
        if !providerId.isEmpty { return providerId }
        return "默认模型"
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if manageableDevices.count > 1 {
                        hostSelectorSection
                    }

                    if initialTemplate == nil && !templatesOnDevice.isEmpty {
                        MonochromeSegmentedControl(
                            options: [("blank", "空白新建"), ("duplicate", "从已有复制")],
                            selection: $creationMode
                        )
                        .onChange(of: creationMode) { _, newMode in
                            if newMode == "duplicate", let first = templatesOnDevice.first {
                                selectedTemplateId = first.id
                                applyTemplate(first)
                            }
                        }

                        if creationMode == "duplicate" {
                            templatePickerRow
                        }
                    }

                    identityCard

                    coreConfigCard

                    instructionsCard

                    moreOptionsSection

                    if let submitError, !submitError.isEmpty {
                        Text(submitError)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.unreadRed)
                            .padding(.horizontal, 4)
                    }
                }
                .padding(.horizontal, 18)
                .padding(.top, 12)
                .padding(.bottom, 36)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle(initialTemplate != nil ? "复制 Agent" : "新建 Agent")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button("取消") { dismiss() }
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button {
                        Task { await createAgent() }
                    } label: {
                        if isCreating {
                            ProgressView().controlSize(.small)
                        } else {
                            Text("创建")
                                .font(.system(size: 15, weight: .semibold))
                        }
                    }
                    .disabled(!canCreate)
                    .foregroundStyle(canCreate ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                }
            }
            .onAppear(perform: initializeState)
            .sheet(isPresented: $showingAvatarPicker) {
                AvatarPickerSheetView(
                    store: store,
                    deviceId: selectedDeviceId,
                    agentName: name,
                    avatarSpec: $avatarSpec
                )
            }
            .sheet(isPresented: $showingDirectoryPicker) {
                RemoteDirectoryPickerView(
                    store: store,
                    deviceId: selectedDeviceId,
                    selectedProjectId: $selectedProjectId,
                    selectedProjectName: $selectedProjectName,
                    selectedRoots: $selectedRoots,
                    primaryRootId: $primaryRootId
                )
            }
            .sheet(isPresented: $showingRuntimePicker) {
                AdminRuntimePickerSheetView(
                    store: store,
                    deviceId: selectedDeviceId,
                    providerId: $providerId,
                    modelId: $modelId,
                    effort: $effort,
                    speed: $speed,
                    selectedProviderCapabilities: $providerCaps
                )
            }
            .sheet(isPresented: $showingInstructionsEditor) {
                FullScreenInstructionsEditorView(
                    agentName: name,
                    instructions: $instructions
                )
            }
            .sheet(isPresented: $showingSkillsPicker) {
                AgentSkillsPickerView(
                    store: store,
                    deviceId: selectedDeviceId,
                    agentId: nil,
                    selectedSkillIds: $selectedSkillIds,
                    disabledSkillNames: $disabledSkillNames,
                    hasModifiedSkills: $hasModifiedSkills
                )
            }
            .sheet(isPresented: $showingCollaboratorsPicker) {
                CollaboratorPickerView(
                    store: store,
                    deviceId: selectedDeviceId,
                    currentAgentId: nil,
                    allowRemoteDelegation: allowRemoteDelegation,
                    rules: $delegationRules
                )
            }
        }
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
    }

    // MARK: - Subviews

    private var hostSelectorSection: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(manageableDevices) { dev in
                    let active = dev.id == selectedDeviceId
                    Button {
                        guard dev.id != selectedDeviceId else { return }
                        Haptics.light()
                        selectedDeviceId = dev.id
                        selectedProjectId = nil
                        selectedProjectName = nil
                        selectedRoots = []
                        Task { await loadDefaultRuntime(for: dev.id) }
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "desktopcomputer")
                                .font(.system(size: 12))
                            Text(dev.name)
                                .font(.system(size: 13, weight: active ? .semibold : .medium))
                        }
                        .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                        .padding(.horizontal, 12)
                        .frame(height: 32)
                        .background(
                            Capsule()
                                .fill(active ? LeverTheme.inkPrimary : LeverTheme.surface)
                                .overlay(
                                    Capsule()
                                        .strokeBorder(active ? Color.clear : LeverTheme.hairline, lineWidth: 0.5)
                                )
                        )
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private var templatePickerRow: some View {
        Menu {
            ForEach(templatesOnDevice) { tpl in
                Button {
                    selectedTemplateId = tpl.id
                    applyTemplate(tpl)
                } label: {
                    HStack {
                        Text(tpl.title ?? tpl.id)
                        if tpl.id == selectedTemplateId {
                            Image(systemName: "checkmark")
                        }
                    }
                }
            }
        } label: {
            let currentTpl = templatesOnDevice.first { $0.id == selectedTemplateId }
            HStack(spacing: 10) {
                Text("复制源")
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                Spacer()
                Text(currentTpl?.title ?? "选择 Agent")
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(LeverTheme.inkPrimary)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .padding(.horizontal, 14)
            .frame(height: 42)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )
        }
        .buttonStyle(.plain)
    }

    private var identityCard: some View {
        VStack(spacing: 14) {
            Button {
                Haptics.light()
                showingAvatarPicker = true
            } label: {
                ZStack(alignment: .bottomTrailing) {
                    AgentAvatarView(
                        name: name.isEmpty ? "AG" : name,
                        avatar: nil,
                        avatarSpec: avatarSpec,
                        deviceId: selectedDeviceId,
                        store: store,
                        seed: name.isEmpty ? "new-agent" : name,
                        size: 68
                    )
                    ZStack {
                        Circle()
                            .fill(LeverTheme.surface)
                            .frame(width: 24, height: 24)
                        Image(systemName: "pencil")
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }
                    .overlay(Circle().strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5))
                }
            }
            .buttonStyle(.plain)

            VStack(spacing: 0) {
                TextField("Agent 名称", text: $name)
                    .font(.system(size: 16, weight: .medium))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .padding(.horizontal, 14)
                    .frame(height: 44)

                Divider()
                    .overlay(LeverTheme.hairline)
                    .padding(.leading, 14)

                TextField("一句话职责简介（可选）", text: $descriptionText)
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .padding(.horizontal, 14)
                    .frame(height: 42)
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )
        }
        .frame(maxWidth: .infinity)
    }

    private var coreConfigCard: some View {
        VStack(spacing: 0) {
            Button {
                Haptics.light()
                showingDirectoryPicker = true
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "folder")
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .frame(width: 22)
                    Text("工作目录")
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Spacer(minLength: 8)
                    Text(scopeSummaryText)
                        .font(.system(size: 14))
                        .foregroundStyle((selectedProjectId == nil && selectedRoots.isEmpty) ? LeverTheme.inkTertiary : LeverTheme.inkSecondary)
                        .lineLimit(1)
                    Image(systemName: "chevron.right")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                .padding(.horizontal, 14)
                .frame(height: 46)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            Divider()
                .overlay(LeverTheme.hairline)
                .padding(.leading, 46)

            Button {
                Haptics.light()
                showingRuntimePicker = true
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "cpu")
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .frame(width: 22)
                    Text("默认模型")
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Spacer(minLength: 8)
                    Text(runtimeSummaryText)
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .lineLimit(1)
                    Image(systemName: "chevron.right")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                .padding(.horizontal, 14)
                .frame(height: 46)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(LeverTheme.surface)
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                )
        )
    }

    private var instructionsCard: some View {
        Button {
            Haptics.light()
            showingInstructionsEditor = true
        } label: {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text("系统提示词")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Spacer()
                    Image(systemName: "arrow.up.left.and.arrow.down.right")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                Text(instructions.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "点击编写职责、代码风格与协作要求…" : instructions)
                    .font(.system(size: 13))
                    .foregroundStyle(instructions.isEmpty ? LeverTheme.inkTertiary : LeverTheme.inkSecondary)
                    .lineLimit(3)
                    .multilineTextAlignment(.leading)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )
        }
        .buttonStyle(.plain)
    }

    private var moreOptionsSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button {
                Haptics.light()
                withAnimation(.easeInOut(duration: 0.18)) {
                    showMoreOptions.toggle()
                }
            } label: {
                HStack(spacing: 6) {
                    Text("权限、技能与委派协作")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                    Image(systemName: showMoreOptions ? "chevron.up" : "chevron.down")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Spacer()
                }
                .padding(.horizontal, 4)
            }
            .buttonStyle(.plain)

            if showMoreOptions {
                AgentPermissionAndDelegationSection(
                    store: store,
                    deviceId: selectedDeviceId,
                    permission: $permission,
                    delegationPolicy: $delegationPolicy,
                    delegationRules: $delegationRules,
                    acceptDelegations: $acceptDelegations,
                    allowRemoteDelegation: $allowRemoteDelegation,
                    maxDelegationDepth: $maxDelegationDepth,
                    delegationWaitMode: $delegationWaitMode,
                    selectedSkillCount: selectedSkillIds.count,
                    providerSupportsMCP: providerCaps?.mcp != false,
                    onOpenSkills: { showingSkillsPicker = true },
                    onOpenCollaborators: { showingCollaboratorsPicker = true }
                )
            }
        }
    }

    // MARK: - Actions

    private func initializeState() {
        let targetDev = initialDeviceId.flatMap { id in manageableDevices.contains(where: { $0.id == id }) ? id : nil }
            ?? manageableDevices.first?.id
            ?? ""
        selectedDeviceId = targetDev
        if let tpl = initialTemplate {
            applyTemplate(tpl, isCopy: true)
        } else if !targetDev.isEmpty {
            Task { await loadDefaultRuntime(for: targetDev) }
        }
    }

    private func applyTemplate(_ tpl: ArchiveRecord, isCopy: Bool = true) {
        let baseTitle = tpl.title ?? ""
        name = isCopy && !baseTitle.isEmpty ? "\(baseTitle) 副本" : baseTitle
        descriptionText = tpl.description ?? ""
        instructions = tpl.instructions ?? ""
        avatarSpec = tpl.avatarSpec
        providerId = tpl.provider ?? ""
        modelId = tpl.model ?? ""
        effort = tpl.effort ?? ""
        speed = tpl.resolvedSpeed
        permission = tpl.permission ?? ""
        selectedProjectId = tpl.projectId
        if let roots = tpl.workspaceRoots, !roots.isEmpty {
            // Note: existing paths on another agent cannot be submitted raw unless backed by projectId or browseRoot,
            // so only copy projectId automatically; otherwise prompt directory picker if projectId is nil.
            if tpl.projectId?.isEmpty == false {
                selectedRoots = roots.map { PeerRootInput(id: $0.id, path: $0.path, displayLabel: $0.displayName) }
                primaryRootId = tpl.primaryRootId ?? roots[0].id
            } else {
                selectedRoots = []
            }
        }
        delegationPolicy = tpl.delegationPolicy ?? ""
        delegationRules = tpl.delegations ?? []
        acceptDelegations = tpl.canAcceptDelegations
        allowRemoteDelegation = tpl.allowsRemoteDelegation
        maxDelegationDepth = tpl.maxDelegationDepth ?? 0
        delegationWaitMode = tpl.delegationWaitMode ?? ""
    }

    @MainActor
    private func loadDefaultRuntime(for devId: String) async {
        guard let provs = try? await store.fetchAdminProviders(deviceId: devId),
              let def = provs.first(where: \.available) ?? provs.first else { return }
        if providerId.isEmpty {
            providerId = def.id
            providerCaps = def.capabilities
            if let models = try? await store.fetchAdminModels(deviceId: devId, providerId: def.id),
               let first = models.first {
                modelId = first.id
                effort = first.defaultEffort ?? first.efforts?.last ?? ""
            }
        }
    }

    @MainActor
    private func createAgent() async {
        guard canCreate else { return }
        submitError = nil
        isCreating = true
        defer { isCreating = false }

        var body = PeerAgentEditBody()
        var profile = PeerAgentProfileBody()
        body.name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedAvatar = await AvatarBaker.resolve(
            spec: avatarSpec,
            agentName: body.name ?? "",
            deviceId: selectedDeviceId,
            store: store
        )
        body.avatar = resolvedAvatar ?? AvatarSpec(kind: "", value: nil, color: nil)
        profile.description = descriptionText.trimmingCharacters(in: .whitespacesAndNewlines)
        profile.instructions = instructions
        if !providerId.isEmpty { profile.provider = providerId }
        if !modelId.isEmpty { profile.model = modelId }
        profile.effort = effort
        profile.speed = speed
        profile.fast = speed == "fast"
        profile.permission = permission

        if let pid = selectedProjectId, !pid.isEmpty {
            profile.projectId = pid
        } else if !selectedRoots.isEmpty {
            profile.roots = selectedRoots
            profile.primaryRootId = primaryRootId
        }

        if hasModifiedSkills {
            profile.skills = Array(selectedSkillIds).sorted()
            profile.disabledSkills = Array(disabledSkillNames).sorted()
        }

        profile.delegationPolicy = delegationPolicy
        profile.delegations = delegationPolicy == "selected" ? delegationRules : []
        profile.acceptDelegations = acceptDelegations
        profile.allowRemoteDelegation = allowRemoteDelegation
        if maxDelegationDepth > 0 {
            profile.maxDelegationDepth = maxDelegationDepth
        }
        profile.delegationWaitMode = delegationWaitMode
        body.profile = profile

        do {
            let created = try await store.saveAgent(deviceId: selectedDeviceId, agentId: nil, body: body)
            Haptics.medium()
            dismiss()
            store.pendingNavigationRoute = ChatRoute(
                deviceId: selectedDeviceId,
                agentId: created.id,
                chatId: nil,
                isPrivate: false,
                initialTopicId: nil
            )
        } catch {
            submitError = error.localizedDescription
        }
    }
}

// MARK: - Shared Permission & Delegation Config Block

private struct AgentPermissionAndDelegationSection: View {
    let store: LeverStore
    let deviceId: String
    @Binding var permission: String
    @Binding var delegationPolicy: String
    @Binding var delegationRules: [DelegationRuleSpec]
    @Binding var acceptDelegations: Bool
    @Binding var allowRemoteDelegation: Bool
    @Binding var maxDelegationDepth: Int
    @Binding var delegationWaitMode: String
    let selectedSkillCount: Int?
    let providerSupportsMCP: Bool
    let onOpenSkills: () -> Void
    let onOpenCollaborators: () -> Void

    private var effectivePolicySelection: Binding<String> {
        let defaultPolicy = store.delegationSettingsByDevice[deviceId]?.defaultPolicy == "all" ? "all" : "none"
        return Binding(
            get: {
                if delegationPolicy == "none" || delegationPolicy == "all" || delegationPolicy == "selected" {
                    return delegationPolicy
                }
                if !delegationRules.isEmpty { return "selected" }
                return defaultPolicy
            },
            set: { delegationPolicy = $0 }
        )
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            // Permission Policy & Skills
            VStack(alignment: .leading, spacing: 10) {
                Text("执行权限")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                MonochromeSegmentedControl(
                    options: [
                        ("", "默认"),
                        ("auto", "自动"),
                        ("ask", "询问"),
                        ("full_access", "完全"),
                    ],
                    selection: $permission
                )
                Text(PermissionHelper.policyHint(
                    permission,
                    globalMode: store.effectiveGlobalPermissionMode(for: deviceId)
                ))
                .font(.system(size: 12))
                .foregroundStyle(LeverTheme.inkTertiary)
                .fixedSize(horizontal: false, vertical: true)

                Divider().overlay(LeverTheme.hairline)

                Button(action: onOpenSkills) {
                    HStack {
                        Text("技能")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        if let count = selectedSkillCount, count > 0 {
                            Text("已选 \(count) 项")
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        } else {
                            Text("配置")
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                        Image(systemName: "chevron.right")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .padding(.vertical, 4)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            .padding(14)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )

            // Delegation Collaboration
            VStack(alignment: .leading, spacing: 12) {
                Text("委派协作")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)

                MonochromeSegmentedControl(
                    options: [
                        ("none", "不委派"),
                        ("all", "全部协作"),
                        ("selected", "指定协作者"),
                    ],
                    selection: effectivePolicySelection
                )

                if !providerSupportsMCP && effectivePolicySelection.wrappedValue != "none" {
                    HStack(spacing: 6) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.approvalAmber)
                        Text("当前所选运行时不支持 MCP，主动发起委派将不可用")
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                }

                if effectivePolicySelection.wrappedValue == "selected" {
                    Button(action: onOpenCollaborators) {
                        HStack {
                            Text("协作者名单")
                                .font(.system(size: 14))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            Text(delegationRules.isEmpty ? "未选择" : "\(delegationRules.count) 个 Agent")
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Image(systemName: "chevron.right")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                        .padding(.vertical, 2)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }

                Divider().overlay(LeverTheme.hairline)

                Toggle("允许被其他 Agent 委派", isOn: $acceptDelegations)
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .tint(LeverTheme.switchTint)

                if effectivePolicySelection.wrappedValue != "none" {
                    Toggle("允许跨设备委派", isOn: $allowRemoteDelegation)
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .tint(LeverTheme.switchTint)

                    VStack(alignment: .leading, spacing: 8) {
                        Text("委派等待方式")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        MonochromeSegmentedControl(
                            options: [("", "默认"), ("async", "后台异步"), ("auto", "按需等待")],
                            selection: $delegationWaitMode
                        )
                    }

                    HStack {
                        Text("最大委派深度")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        MonochromeSegmentedControl(
                            options: [(0, "默认"), (1, "1"), (2, "2"), (3, "3")],
                            selection: $maxDelegationDepth
                        )
                        .frame(width: 176)
                    }
                }
            }
            .padding(14)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )
        }
    }
}

// MARK: - Full Agent Profile Inspector & Editor Sheet

struct AgentProfileSheetView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore
    let deviceId: String
    let agentId: String
    var onDuplicateRequested: ((ArchiveRecord) -> Void)? = nil

    @State private var baselineUpdatedAt: String = ""
    @State private var baselineSnapshot: EditableSnapshot?

    @State private var avatarSpec: AvatarSpec?
    @State private var name: String = ""
    @State private var descriptionText: String = ""
    @State private var instructions: String = ""

    @State private var selectedProjectId: String? = nil
    @State private var selectedProjectName: String? = nil
    @State private var selectedRoots: [PeerRootInput] = []
    @State private var primaryRootId: String = ""

    @State private var providerId: String = ""
    @State private var modelId: String = ""
    @State private var effort: String = ""
    @State private var speed: String = ""
    @State private var providerCaps: ProviderCapabilities? = nil
    @State private var permission: String = ""

    @State private var selectedSkillIds: Set<String> = []
    @State private var disabledSkillNames: Set<String> = []
    @State private var hasModifiedSkills = false

    @State private var delegationPolicy: String = ""
    @State private var delegationRules: [DelegationRuleSpec] = []
    @State private var acceptDelegations: Bool = true
    @State private var allowRemoteDelegation: Bool = true
    @State private var maxDelegationDepth: Int = 0
    @State private var delegationWaitMode: String = ""

    @State private var taskConcurrency: Int = 1
    @State private var taskStartIntervalMinutes: Int = 0
    @State private var taskQueuePaused: Bool = false
    @State private var memoryEnabled: Bool = true
    @State private var memoryIsolateExternal: Bool = true
    @State private var disableNativeMemory: Bool = false
    @State private var memoryPayload: AgentMemoryPayload? = nil
    @State private var memoryLoadError: String? = nil
    @State private var isLoadingMemory = false
    @State private var isMutatingMemory = false
    @State private var showingIgnoredMemory = false
    @State private var showingMemoryEditor = false
    @State private var localOnly: Bool = false

    @State private var showingAvatarPicker = false
    @State private var showingDirectoryPicker = false
    @State private var showingRuntimePicker = false
    @State private var showingInstructionsEditor = false
    @State private var showingSkillsPicker = false
    @State private var showingCollaboratorsPicker = false

    @State private var showDiscardDialog = false
    @State private var showArchiveConfirm = false
    @State private var showLocalOnlyConfirm = false
    @State private var showConflictAlert = false
    @State private var isSaving = false
    @State private var submitError: String?

    private struct EditableSnapshot: Equatable {
        var avatarSpec: AvatarSpec?
        var name: String
        var descriptionText: String
        var instructions: String
        var selectedProjectId: String?
        var selectedRoots: [PeerRootInput]
        var primaryRootId: String
        var providerId: String
        var modelId: String
        var effort: String
        var speed: String
        var permission: String
        var hasModifiedSkills: Bool
        var selectedSkillIds: Set<String>
        var disabledSkillNames: Set<String>
        var delegationPolicy: String
        var delegationRules: [DelegationRuleSpec]
        var acceptDelegations: Bool
        var allowRemoteDelegation: Bool
        var maxDelegationDepth: Int
        var delegationWaitMode: String
        var taskConcurrency: Int
        var taskStartIntervalMinutes: Int
        var taskQueuePaused: Bool
        var memoryEnabled: Bool
        var memoryIsolateExternal: Bool
        var disableNativeMemory: Bool
        var localOnly: Bool
    }

    private var currentSnapshot: EditableSnapshot {
        EditableSnapshot(
            avatarSpec: avatarSpec,
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            descriptionText: descriptionText.trimmingCharacters(in: .whitespacesAndNewlines),
            instructions: instructions,
            selectedProjectId: selectedProjectId,
            selectedRoots: selectedRoots,
            primaryRootId: primaryRootId,
            providerId: providerId,
            modelId: modelId,
            effort: effort,
            speed: speed,
            permission: permission,
            hasModifiedSkills: hasModifiedSkills,
            selectedSkillIds: selectedSkillIds,
            disabledSkillNames: disabledSkillNames,
            delegationPolicy: delegationPolicy,
            delegationRules: delegationRules,
            acceptDelegations: acceptDelegations,
            allowRemoteDelegation: allowRemoteDelegation,
            maxDelegationDepth: maxDelegationDepth,
            delegationWaitMode: delegationWaitMode,
            taskConcurrency: taskConcurrency,
            taskStartIntervalMinutes: taskStartIntervalMinutes,
            taskQueuePaused: taskQueuePaused,
            memoryEnabled: memoryEnabled,
            memoryIsolateExternal: memoryIsolateExternal,
            disableNativeMemory: disableNativeMemory,
            localOnly: localOnly
        )
    }

    private var agentRecord: ArchiveRecord? {
        store.agentRecord(deviceId: deviceId, agentId: agentId)
    }

    private var canEdit: Bool {
        store.canManageAgents(on: deviceId) && agentRecord != nil
    }

    private var canViewMemory: Bool {
        store.hostDevices.first(where: { $0.id == deviceId })?.node?.accessLevel == "admin" && agentRecord != nil
    }

    private var readOnlyReason: String? {
        store.agentManageReadOnlyReason(for: deviceId)
    }

    private var isDirty: Bool {
        guard canEdit, let baselineSnapshot else { return false }
        return currentSnapshot != baselineSnapshot
    }

    private var workspaceChanged: Bool {
        guard let baselineSnapshot else { return true }
        return selectedProjectId != baselineSnapshot.selectedProjectId
            || selectedRoots != baselineSnapshot.selectedRoots
            || primaryRootId != baselineSnapshot.primaryRootId
    }

    private var canSave: Bool {
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasScope = !workspaceChanged || (selectedProjectId?.isEmpty == false) || !selectedRoots.isEmpty
        return canEdit && isDirty && !trimmedName.isEmpty && hasScope && !isSaving
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if let reason = readOnlyReason {
                        HStack(spacing: 8) {
                            Image(systemName: "lock.fill")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                            Text(reason)
                                .font(.system(size: 12.5))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .fill(LeverTheme.surfaceInset)
                        )
                    }

                    if canEdit {
                        editableBody
                    } else {
                        readOnlyInspectorBody
                    }

                    if let submitError, !submitError.isEmpty {
                        Text(submitError)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.unreadRed)
                            .padding(.horizontal, 4)
                    }
                }
                .padding(.horizontal, 18)
                .padding(.top, 12)
                .padding(.bottom, 36)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("Agent 配置")
            .navigationBarTitleDisplayMode(.inline)
            .interactiveDismissDisabled(isDirty)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button(canEdit ? "取消" : "关闭") {
                        if isDirty {
                            showDiscardDialog = true
                        } else {
                            dismiss()
                        }
                    }
                    .font(.system(size: 15))
                    .foregroundStyle(LeverTheme.inkSecondary)
                }
                if canEdit {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button {
                            if localOnly && baselineSnapshot?.localOnly != true {
                                showLocalOnlyConfirm = true
                            } else {
                                Task { await saveChanges() }
                            }
                        } label: {
                            if isSaving {
                                ProgressView().controlSize(.small)
                            } else {
                                Text("保存")
                                    .font(.system(size: 15, weight: .semibold))
                            }
                        }
                        .disabled(!canSave)
                        .foregroundStyle(canSave ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                    }
                }
            }
            .onAppear(perform: loadFromRecord)
            .confirmationDialog("放弃未保存的修改？", isPresented: $showDiscardDialog, titleVisibility: .visible) {
                Button("放弃修改", role: .destructive) { dismiss() }
                Button("继续编辑", role: .cancel) {}
            }
            .confirmationDialog("开启「仅限本机」后，此 Agent 将立即从移动端列表中隐藏，仅可在桌面端恢复。", isPresented: $showLocalOnlyConfirm, titleVisibility: .visible) {
                Button("确认开启并保存", role: .destructive) {
                    Task { await saveChanges() }
                }
                Button("取消", role: .cancel) {
                    localOnly = false
                }
            }
            .confirmationDialog("归档「\(name)」？归档后将从列表隐藏，历史对话完整保留，可在设置中恢复。", isPresented: $showArchiveConfirm, titleVisibility: .visible) {
                Button("归档 Agent", role: .destructive) {
                    Task { await archiveAgent() }
                }
                Button("取消", role: .cancel) {}
            }
            .alert("配置已在其他设备更新", isPresented: $showConflictAlert) {
                Button("重新加载最新配置") {
                    Task {
                        await store.refreshAll(silent: true)
                        loadFromRecord()
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("桌面端或其他设备刚刚修改了该 Agent，请重新加载最新配置后再编辑。")
            }
            .sheet(isPresented: $showingAvatarPicker) {
                AvatarPickerSheetView(
                    store: store,
                    deviceId: deviceId,
                    agentName: name,
                    avatarSpec: $avatarSpec
                )
            }
            .sheet(isPresented: $showingDirectoryPicker) {
                RemoteDirectoryPickerView(
                    store: store,
                    deviceId: deviceId,
                    selectedProjectId: $selectedProjectId,
                    selectedProjectName: $selectedProjectName,
                    selectedRoots: $selectedRoots,
                    primaryRootId: $primaryRootId
                )
            }
            .sheet(isPresented: $showingRuntimePicker) {
                AdminRuntimePickerSheetView(
                    store: store,
                    deviceId: deviceId,
                    providerId: $providerId,
                    modelId: $modelId,
                    effort: $effort,
                    speed: $speed,
                    selectedProviderCapabilities: $providerCaps
                )
            }
            .sheet(isPresented: $showingInstructionsEditor) {
                FullScreenInstructionsEditorView(
                    agentName: name,
                    instructions: $instructions,
                    readOnly: !canEdit
                )
            }
            .sheet(isPresented: $showingMemoryEditor) {
                AgentMemoryEditorSheet(
                    initialContent: memoryPayload?.content ?? "",
                    maxBytes: memoryPayload?.maxBytes ?? 8192,
                    readOnly: !canEdit,
                    onSave: { newContent in
                        let saved = try await store.saveAgentMemory(deviceId: deviceId, agentId: agentId, content: newContent)
                        memoryPayload = saved
                        memoryLoadError = nil
                    }
                )
            }
            .sheet(isPresented: $showingSkillsPicker) {
                AgentSkillsPickerView(
                    store: store,
                    deviceId: deviceId,
                    agentId: agentId,
                    selectedSkillIds: $selectedSkillIds,
                    disabledSkillNames: $disabledSkillNames,
                    hasModifiedSkills: $hasModifiedSkills
                )
            }
            .sheet(isPresented: $showingCollaboratorsPicker) {
                CollaboratorPickerView(
                    store: store,
                    deviceId: deviceId,
                    currentAgentId: agentId,
                    allowRemoteDelegation: allowRemoteDelegation,
                    rules: $delegationRules
                )
            }
        }
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
    }

    // MARK: - Editable Form

    private var editableBody: some View {
        VStack(alignment: .leading, spacing: 18) {
            // Identity
            VStack(spacing: 14) {
                Button {
                    Haptics.light()
                    showingAvatarPicker = true
                } label: {
                    ZStack(alignment: .bottomTrailing) {
                        AgentAvatarView(
                            name: name.isEmpty ? "AG" : name,
                            avatar: agentRecord?.avatar,
                            avatarSpec: avatarSpec,
                            deviceId: deviceId,
                            store: store,
                            seed: agentId,
                            size: 68
                        )
                        ZStack {
                            Circle()
                                .fill(LeverTheme.surface)
                                .frame(width: 24, height: 24)
                            Image(systemName: "pencil")
                                .font(.system(size: 11, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkPrimary)
                        }
                        .overlay(Circle().strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5))
                    }
                }
                .buttonStyle(.plain)

                VStack(spacing: 0) {
                    TextField("Agent 名称", text: $name)
                        .font(.system(size: 16, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .padding(.horizontal, 14)
                        .frame(height: 44)

                    Divider()
                        .overlay(LeverTheme.hairline)
                        .padding(.leading, 14)

                    TextField("一句话职责简介（可选）", text: $descriptionText)
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .padding(.horizontal, 14)
                        .frame(height: 42)
                }
                .background(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(LeverTheme.surface)
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                        )
                )
            }
            .frame(maxWidth: .infinity)

            // Workspace & Runtime
            VStack(spacing: 0) {
                Button {
                    Haptics.light()
                    showingDirectoryPicker = true
                } label: {
                    let rootText: String = {
                        if let pName = selectedProjectName, !pName.isEmpty { return pName }
                        if !selectedRoots.isEmpty {
                            return selectedRoots.map { $0.displayLabel.isEmpty ? ($0.directory ?? $0.path ?? $0.id) : $0.displayLabel }.joined(separator: " · ")
                        }
                        return "未配置"
                    }()
                    HStack(spacing: 10) {
                        Image(systemName: "folder")
                            .font(.system(size: 15))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .frame(width: 22)
                        Text("工作目录")
                            .font(.system(size: 15))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer(minLength: 8)
                        Text(rootText)
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(1)
                        Image(systemName: "chevron.right")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .padding(.horizontal, 14)
                    .frame(height: 46)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)

                Divider()
                    .overlay(LeverTheme.hairline)
                    .padding(.leading, 46)

                Button {
                    Haptics.light()
                    showingRuntimePicker = true
                } label: {
                    let modelSummary: String = {
                        var parts: [String] = []
                        if !modelId.isEmpty { parts.append(compactModelDisplayName(modelId)) }
                        else if !providerId.isEmpty { parts.append(providerId) }
                        if !effort.isEmpty { parts.append(formatEffortLabel(effort)) }
                        if speed == "ultrafast" { parts.append("极速") }
                        else if speed == "fast" { parts.append("快速") }
                        return parts.isEmpty ? "默认" : parts.joined(separator: " · ")
                    }()
                    HStack(spacing: 10) {
                        Image(systemName: "cpu")
                            .font(.system(size: 15))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .frame(width: 22)
                        Text("默认模型")
                            .font(.system(size: 15))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer(minLength: 8)
                        Text(modelSummary)
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(1)
                        Image(systemName: "chevron.right")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .padding(.horizontal, 14)
                    .frame(height: 46)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )

            // Instructions
            Button {
                Haptics.light()
                showingInstructionsEditor = true
            } label: {
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("系统提示词")
                            .font(.system(size: 14, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        Image(systemName: "arrow.up.left.and.arrow.down.right")
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    Text(instructions.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "未配置系统提示词，点击编辑…" : instructions)
                        .font(.system(size: 13))
                        .foregroundStyle(instructions.isEmpty ? LeverTheme.inkTertiary : LeverTheme.inkSecondary)
                        .lineLimit(3)
                        .multilineTextAlignment(.leading)
                }
                .padding(14)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(LeverTheme.surface)
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                        )
                )
            }
            .buttonStyle(.plain)

            if canViewMemory {
                memorySectionCard
            }

            // Permission, Skills & Delegation
            AgentPermissionAndDelegationSection(
                store: store,
                deviceId: deviceId,
                permission: $permission,
                delegationPolicy: $delegationPolicy,
                delegationRules: $delegationRules,
                acceptDelegations: $acceptDelegations,
                allowRemoteDelegation: $allowRemoteDelegation,
                maxDelegationDepth: $maxDelegationDepth,
                delegationWaitMode: $delegationWaitMode,
                selectedSkillCount: hasModifiedSkills ? selectedSkillIds.count : (agentRecord?.skills?.count ?? nil),
                providerSupportsMCP: providerCaps?.mcp != false,
                onOpenSkills: { showingSkillsPicker = true },
                onOpenCollaborators: { showingCollaboratorsPicker = true }
            )

            // Task Queue & Visibility
            VStack(alignment: .leading, spacing: 12) {
                Text("任务队列与可见性")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)

                Stepper(value: $taskConcurrency, in: 1...8) {
                    HStack {
                        Text("并发任务上限")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        Text("\(taskConcurrency)")
                            .font(.system(size: 14, weight: .medium, design: .monospaced))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                }

                Toggle("暂停自动派发队列", isOn: $taskQueuePaused)
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .tint(LeverTheme.switchTint)

                Divider().overlay(LeverTheme.hairline)

                Toggle("仅限本机访问", isOn: $localOnly)
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .tint(LeverTheme.switchTint)
            }
            .padding(14)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )

            // Secondary Actions (Duplicate & Archive)
            VStack(spacing: 10) {
                if let rec = agentRecord, let onDuplicateRequested {
                    Button {
                        Haptics.light()
                        dismiss()
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) {
                            onDuplicateRequested(rec)
                        }
                    } label: {
                        HStack(spacing: 8) {
                            Image(systemName: "doc.on.doc")
                                .font(.system(size: 14))
                            Text("复制为新 Agent…")
                                .font(.system(size: 14, weight: .medium))
                        }
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .frame(maxWidth: .infinity)
                        .frame(height: 42)
                        .background(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .fill(LeverTheme.surface)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                                )
                        )
                    }
                    .buttonStyle(.plain)
                }

                Button {
                    Haptics.light()
                    showArchiveConfirm = true
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "archivebox")
                            .font(.system(size: 14))
                        Text("归档此 Agent")
                            .font(.system(size: 14, weight: .medium))
                    }
                    .foregroundStyle(LeverTheme.unreadRed)
                    .frame(maxWidth: .infinity)
                    .frame(height: 42)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(LeverTheme.surface)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                            )
                    )
                }
                .buttonStyle(.plain)
            }
        }
    }

    // MARK: - Read-Only Inspector

    private var readOnlyInspectorBody: some View {
        let rec = agentRecord
        let defaults = store.delegationSettingsByDevice[deviceId]
        let effPolicy = rec?.effectiveDelegationPolicy(defaults: defaults) ?? "none"
        let policyLabel: String = {
            switch effPolicy {
            case "all": return "全部可协作 Agent"
            case "selected": return "指定协作者（\(rec?.delegations?.count ?? 0) 个）"
            default: return "不主动委派"
            }
        }()
        let permLabel = PermissionHelper.policyLabel(
            rec?.permission,
            globalMode: store.effectiveGlobalPermissionMode(for: deviceId)
        )

        return VStack(alignment: .leading, spacing: 16) {
            VStack(spacing: 10) {
                AgentAvatarView(
                    name: name.isEmpty ? "Agent" : name,
                    avatar: rec?.avatar,
                    avatarSpec: avatarSpec,
                    deviceId: deviceId,
                    store: store,
                    seed: agentId,
                    size: 68
                )
                Text(name.isEmpty ? "Agent" : name)
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                if !descriptionText.isEmpty {
                    Text(descriptionText)
                        .font(.system(size: 13.5))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .multilineTextAlignment(.center)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 6)

            VStack(spacing: 0) {
                inspectorRow(label: "所属设备", value: store.hostDevices.first { $0.id == deviceId }?.name ?? deviceId)
                Divider().overlay(LeverTheme.hairline).padding(.leading, 14)
                inspectorRow(label: "默认模型", value: [providerId, modelId.isEmpty ? nil : compactModelDisplayName(modelId), effort.isEmpty ? nil : formatEffortLabel(effort)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                Divider().overlay(LeverTheme.hairline).padding(.leading, 14)
                inspectorRow(label: "执行权限", value: permLabel)
                if !selectedRoots.isEmpty {
                    Divider().overlay(LeverTheme.hairline).padding(.leading, 14)
                    inspectorRow(label: "工作目录", value: selectedRoots.map(\.displayLabel).joined(separator: " · "))
                }
                Divider().overlay(LeverTheme.hairline).padding(.leading, 14)
                inspectorRow(label: "委派策略", value: policyLabel)
                if effPolicy != "none" {
                    Divider().overlay(LeverTheme.hairline).padding(.leading, 14)
                    inspectorRow(
                        label: "等待方式",
                        value: (rec?.effectiveDelegationWaitMode(defaults: defaults) ?? "async") == "auto" ? "按需等待" : "后台异步"
                    )
                }
                Divider().overlay(LeverTheme.hairline).padding(.leading, 14)
                inspectorRow(label: "接收委派", value: acceptDelegations ? "允许" : "不允许")
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )

            Button {
                Haptics.light()
                dismiss()
                store.pendingNavigationRoute = ChatRoute(
                    deviceId: deviceId,
                    agentId: agentId,
                    chatId: nil,
                    isPrivate: false,
                    initialTopicId: nil
                )
            } label: {
                Text("发起新对话")
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(LeverTheme.canvas)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(LeverTheme.inkPrimary)
                    )
            }
            .buttonStyle(.plain)
        }
    }

    private func inspectorRow(label: String, value: String) -> some View {
        HStack(spacing: 12) {
            Text(label)
                .font(.system(size: 14))
                .foregroundStyle(LeverTheme.inkSecondary)
            Spacer()
            Text(value.isEmpty ? "默认" : value)
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(LeverTheme.inkPrimary)
                .lineLimit(1)
        }
        .padding(.horizontal, 14)
        .frame(height: 44)
    }

    // MARK: - Load & Save

    private var memorySectionCard: some View {
        let used = memoryPayload?.bytes ?? 0
        let limit = memoryPayload?.maxBytes ?? 8192
        let ratio = min(1.0, limit > 0 ? Double(used) / Double(limit) : 0)
        return VStack(alignment: .leading, spacing: 10) {
            Toggle(isOn: $memoryEnabled) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("持久记忆")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Text("跨话题与跨运行时共享 MEMORY.md，仅在首轮或 /compact 后冻结注入。")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
            }
            .disabled(!canEdit)

            Divider().overlay(LeverTheme.hairline)

            HStack {
                Text("MEMORY.md")
                    .font(.system(size: 13, weight: .medium, design: .monospaced))
                    .foregroundStyle(LeverTheme.inkPrimary)
                Text(isLoadingMemory ? "…" : (used == 0 ? "空（0 注入）" : "\(formatMemoryBytes(used)) / \(formatMemoryBytes(limit))"))
                    .font(.system(size: 12).monospacedDigit())
                    .foregroundStyle(used > limit ? Color.red : LeverTheme.inkTertiary)
                Spacer()
                Button(canEdit ? "编辑" : "查看") {
                    Haptics.light()
                    showingMemoryEditor = true
                }
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(LeverTheme.inkPrimary)
                .disabled(isLoadingMemory)
            }

            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(LeverTheme.surfaceInset)
                    Capsule()
                        .fill(used > limit ? Color.red : (ratio >= 0.85 ? Color.orange : LeverTheme.inkSecondary.opacity(0.6)))
                        .frame(width: max(0, geo.size.width * ratio))
                }
            }
            .frame(height: 4)

            if let memoryLoadError {
                Text(canEdit ? "加载失败：\(memoryLoadError)" : "设备离线，暂无缓存的 MEMORY.md")
                    .font(.system(size: 12))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }

            if let pending = memoryPayload?.pending, !pending.isEmpty {
                Divider().overlay(LeverTheme.hairline)
                VStack(alignment: .leading, spacing: 6) {
                    Text("待审建议（\(pending.count)）")
                        .font(.system(size: 12.5, weight: .medium).monospacedDigit())
                        .foregroundStyle(LeverTheme.inkPrimary)
                    ForEach(pending) { sug in
                        let isRemoval = sug.action == "replace" && sug.text.isEmpty
                        let sign = sug.action == "replace" ? (isRemoval ? "−" : "~") : "+"
                        VStack(alignment: .leading, spacing: 4) {
                            if sug.action == "replace", let oldText = sug.oldText, !oldText.isEmpty {
                                Text(oldText)
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .strikethrough()
                            }
                            HStack(alignment: .top, spacing: 6) {
                                Text(sign)
                                    .font(.system(size: 12, design: .monospaced))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                Text(isRemoval ? "建议移除" : sug.text)
                                    .font(.system(size: 12.5))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            if let reason = sug.reason, !reason.isEmpty {
                                Text(reason)
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                            if canEdit {
                                HStack(spacing: 12) {
                                    Spacer()
                                    Button("忽略") {
                                        Haptics.light()
                                        Task { await performMemoryMutation { try await store.resolveAgentMemorySuggestion(deviceId: deviceId, agentId: agentId, suggestionId: sug.id, action: "dismiss") } }
                                    }
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .disabled(isMutatingMemory)
                                    Button("应用") {
                                        Haptics.light()
                                        Task { await performMemoryMutation { try await store.resolveAgentMemorySuggestion(deviceId: deviceId, agentId: agentId, suggestionId: sug.id, action: "accept") } }
                                    }
                                    .font(.system(size: 12, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                    .disabled(isMutatingMemory || !memoryEnabled)
                                }
                            }
                        }
                        .padding(8)
                        .background(LeverTheme.surfaceInset.opacity(0.6), in: RoundedRectangle(cornerRadius: 8))
                    }
                }
            }

            if let autoUpdate = memoryPayload?.lastAutoUpdate {
                let added = autoUpdate.addedLines ?? []
                let removed = autoUpdate.removedLines ?? []
                Divider().overlay(LeverTheme.hairline)
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("上次自动更新")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Text("+\(added.count) / -\(removed.count)")
                            .font(.system(size: 11.5, design: .monospaced).monospacedDigit())
                            .foregroundStyle(LeverTheme.inkTertiary)
                        Spacer()
                        if canEdit {
                            Button("撤回") {
                                Haptics.light()
                                Task { await performMemoryMutation { try await store.actOnAgentMemoryAutoUpdate(deviceId: deviceId, agentId: agentId, action: "undo") } }
                            }
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .disabled(isMutatingMemory)
                            Button("知道了") {
                                Haptics.light()
                                Task { await performMemoryMutation { try await store.actOnAgentMemoryAutoUpdate(deviceId: deviceId, agentId: agentId, action: "dismiss") } }
                            }
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkTertiary)
                            .disabled(isMutatingMemory)
                        }
                    }
                    ForEach(added, id: \.self) { line in
                        HStack(alignment: .top, spacing: 6) {
                            Text("+ \(line)")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkPrimary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            if canEdit {
                                Button("移除并屏蔽") {
                                    Haptics.light()
                                    Task { await performMemoryMutation { try await store.actOnAgentMemoryAutoUpdate(deviceId: deviceId, agentId: agentId, action: "remove_line", line: line, ignore: true) } }
                                }
                                .font(.system(size: 11.5))
                                .foregroundStyle(LeverTheme.inkSecondary)
                                .disabled(isMutatingMemory)
                            }
                        }
                    }
                    ForEach(removed, id: \.self) { line in
                        Text("− \(line)")
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkTertiary)
                            .strikethrough()
                    }
                }
            }

            if let ignored = memoryPayload?.ignored, !ignored.isEmpty {
                Divider().overlay(LeverTheme.hairline)
                VStack(alignment: .leading, spacing: 6) {
                    Button {
                        showingIgnoredMemory.toggle()
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: showingIgnoredMemory ? "chevron.down" : "chevron.right")
                                .font(.system(size: 10, weight: .semibold))
                            Text("已忽略建议（\(ignored.count)）")
                                .font(.system(size: 12.5, weight: .medium).monospacedDigit())
                            Spacer()
                        }
                        .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .buttonStyle(.plain)
                    if showingIgnoredMemory {
                        ForEach(ignored, id: \.self) { item in
                            HStack(spacing: 8) {
                                Text(item)
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                if canEdit {
                                    Button("解除") {
                                        Haptics.light()
                                        Task { await performMemoryMutation { try await store.removeAgentMemoryIgnored(deviceId: deviceId, agentId: agentId, text: item) } }
                                    }
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .disabled(isMutatingMemory)
                                }
                            }
                        }
                    }
                }
            }

            Divider().overlay(LeverTheme.hairline)

            Toggle(isOn: $memoryIsolateExternal) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("外部消息渠道隔离")
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Text("外部渠道、远程委托与团队共享会话不读写记忆。")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
            }
            .disabled(!canEdit || !memoryEnabled)

            Divider().overlay(LeverTheme.hairline)

            Toggle(isOn: $disableNativeMemory) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("关闭运行时自带自动记忆")
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Text("在 Claude Code / Codex 中禁用原生自动记忆，避免双份冲突。")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
            }
            .disabled(!canEdit)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(LeverTheme.surface)
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                )
        )
    }

    @MainActor
    private func performMemoryMutation(_ action: () async throws -> AgentMemoryPayload) async {
        isMutatingMemory = true
        defer { isMutatingMemory = false }
        do {
            memoryPayload = try await action()
            memoryLoadError = nil
        } catch {
            memoryLoadError = error.localizedDescription
        }
    }

    private func formatMemoryBytes(_ n: Int) -> String {
        if n < 1024 { return "\(n) B" }
        let kb = Double(n) / 1024.0
        return n % 1024 == 0 ? String(format: "%.0f KB", kb) : String(format: "%.1f KB", kb)
    }

    private func loadFromRecord() {
        guard let rec = agentRecord else { return }
        baselineUpdatedAt = rec.updatedAt ?? ""
        avatarSpec = rec.avatarSpec
        name = rec.title ?? ""
        descriptionText = rec.description ?? ""
        instructions = rec.instructions ?? ""
        selectedProjectId = (rec.projectId?.isEmpty == false) ? rec.projectId : nil
        selectedRoots = (rec.workspaceRoots ?? []).map {
            PeerRootInput(id: $0.id, path: $0.path, displayLabel: $0.displayName)
        }
        primaryRootId = rec.primaryRootId ?? selectedRoots.first?.id ?? "root"
        providerId = rec.provider ?? ""
        modelId = rec.model ?? ""
        effort = rec.effort ?? ""
        speed = rec.resolvedSpeed
        permission = rec.permission ?? ""
        disabledSkillNames = Set(rec.disabledSkills ?? [])
        hasModifiedSkills = false
        delegationPolicy = rec.delegationPolicy ?? ""
        delegationRules = rec.delegations ?? []
        acceptDelegations = rec.canAcceptDelegations
        allowRemoteDelegation = rec.allowsRemoteDelegation
        maxDelegationDepth = rec.maxDelegationDepth ?? 0
        delegationWaitMode = rec.delegationWaitMode ?? ""
        taskConcurrency = max(1, rec.taskConcurrency ?? 1)
        taskStartIntervalMinutes = max(0, rec.taskStartIntervalMinutes ?? 0)
        taskQueuePaused = rec.taskQueuePaused == true
        memoryEnabled = rec.effectiveMemoryEnabled
        memoryIsolateExternal = rec.effectiveMemoryIsolateExternal
        disableNativeMemory = rec.disableNativeMemory == true
        localOnly = rec.localOnly == true
        baselineSnapshot = currentSnapshot

        if canViewMemory {
            isLoadingMemory = true
            memoryLoadError = nil
            Task {
                defer { isLoadingMemory = false }
                do {
                    memoryPayload = try await store.fetchAgentMemory(deviceId: deviceId, agentId: agentId)
                } catch {
                    memoryLoadError = error.localizedDescription
                }
            }
        }

        if canEdit {
            Task {
                if let provs = try? await store.fetchAdminProviders(deviceId: deviceId) {
                    providerCaps = provs.first(where: { $0.id == providerId })?.capabilities
                }
                if let pid = selectedProjectId,
                   let projs = try? await store.fetchAdminProjects(deviceId: deviceId),
                   let matched = projs.first(where: { $0.id == pid }) {
                    selectedProjectName = matched.name
                }
            }
        }
    }

    @MainActor
    private func saveChanges() async {
        guard canSave else { return }
        submitError = nil
        isSaving = true
        defer { isSaving = false }

        var body = PeerAgentEditBody()
        var profile = PeerAgentProfileBody()
        body.updatedAt = baselineUpdatedAt
        body.name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedAvatar = await AvatarBaker.resolve(
            spec: avatarSpec,
            agentName: body.name ?? "",
            previousName: baselineSnapshot?.name,
            deviceId: deviceId,
            store: store
        )
        body.avatar = resolvedAvatar ?? AvatarSpec(kind: "", value: nil, color: nil)
        body.localOnly = localOnly
        profile.description = descriptionText.trimmingCharacters(in: .whitespacesAndNewlines)
        profile.instructions = instructions
        profile.memoryEnabled = memoryEnabled
        profile.memoryIsolateExternal = memoryIsolateExternal
        profile.disableNativeMemory = disableNativeMemory
        profile.provider = providerId
        profile.model = modelId
        profile.effort = effort
        profile.speed = speed
        profile.fast = speed == "fast"
        profile.permission = permission

        if workspaceChanged {
            if let pid = selectedProjectId, !pid.isEmpty {
                profile.projectId = pid
            } else {
                profile.projectId = ""
                if !selectedRoots.isEmpty {
                    profile.roots = selectedRoots
                    profile.primaryRootId = primaryRootId
                }
            }
        }

        if hasModifiedSkills {
            profile.skills = Array(selectedSkillIds).sorted()
            profile.disabledSkills = Array(disabledSkillNames).sorted()
        }

        profile.delegationPolicy = delegationPolicy
        profile.delegations = delegationPolicy == "selected" ? delegationRules : []
        profile.acceptDelegations = acceptDelegations
        profile.allowRemoteDelegation = allowRemoteDelegation
        profile.maxDelegationDepth = maxDelegationDepth
        profile.delegationWaitMode = delegationWaitMode
        profile.taskConcurrency = taskConcurrency
        profile.taskStartIntervalMinutes = taskStartIntervalMinutes
        profile.taskQueuePaused = taskQueuePaused
        body.profile = profile

        do {
            _ = try await store.saveAgent(deviceId: deviceId, agentId: agentId, body: body)
            Haptics.medium()
            store.showBanner("已保存 Agent 配置")
            dismiss()
        } catch let LeverCoreError.http(code, _) where code == 409 {
            showConflictAlert = true
        } catch {
            submitError = error.localizedDescription
        }
    }

    @MainActor
    private func archiveAgent() async {
        submitError = nil
        isSaving = true
        defer { isSaving = false }
        var body = PeerAgentEditBody()
        body.updatedAt = baselineUpdatedAt
        body.archived = true
        do {
            _ = try await store.saveAgent(deviceId: deviceId, agentId: agentId, body: body)
            Haptics.medium()
            store.showBanner("已归档「\(name)」")
            dismiss()
        } catch let LeverCoreError.http(code, _) where code == 409 {
            showConflictAlert = true
        } catch {
            submitError = error.localizedDescription
        }
    }
}

// MARK: - Archived Agents Management View (Linked From Settings)

struct ArchivedAgentsView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore

    @State private var archivedByDevice: [String: [ArchiveRecord]] = [:]
    @State private var isLoading = true
    @State private var restoringKey: String?
    @State private var errorMessage: String?

    private var adminDevices: [DeviceInfo] {
        store.adminManageableDevices
    }

    var body: some View {
        Group {
            if isLoading {
                ProgressView()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if adminDevices.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "archivebox")
                        .font(.system(size: 26))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Text("当前没有在线的管理权限设备")
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                let totalCount = archivedByDevice.values.reduce(0) { $0 + $1.count }
                if totalCount == 0 {
                    VStack(spacing: 8) {
                        Image(systemName: "archivebox")
                            .font(.system(size: 26))
                            .foregroundStyle(LeverTheme.inkTertiary)
                        Text("没有已归档的 Agent")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    List {
                        if let errorMessage, !errorMessage.isEmpty {
                            Section {
                                Text(errorMessage)
                                    .font(.system(size: 13))
                                    .foregroundStyle(LeverTheme.unreadRed)
                            }
                        }
                        ForEach(adminDevices) { dev in
                            let items = archivedByDevice[dev.id] ?? []
                            if !items.isEmpty {
                                Section(adminDevices.count > 1 ? dev.name : "已归档") {
                                    ForEach(items) { agent in
                                        let key = "\(dev.id):\(agent.id)"
                                        HStack(spacing: 12) {
                                            AgentAvatarView(
                                                name: agent.title ?? agent.id,
                                                avatar: agent.avatar,
                                                avatarSpec: agent.avatarSpec,
                                                deviceId: dev.id,
                                                store: store,
                                                seed: agent.id,
                                                size: 36
                                            )
                                            VStack(alignment: .leading, spacing: 2) {
                                                Text(agent.title ?? agent.id)
                                                    .font(.system(size: 15, weight: .medium))
                                                    .foregroundStyle(LeverTheme.inkPrimary)
                                                if let desc = agent.description, !desc.isEmpty {
                                                    Text(desc)
                                                        .font(.system(size: 12))
                                                        .foregroundStyle(LeverTheme.inkSecondary)
                                                        .lineLimit(1)
                                                }
                                            }
                                            Spacer()
                                            Button {
                                                Task { await restore(deviceId: dev.id, agent: agent) }
                                            } label: {
                                                if restoringKey == key {
                                                    ProgressView().controlSize(.small)
                                                } else {
                                                    Text("恢复")
                                                        .font(.system(size: 13, weight: .semibold))
                                                        .foregroundStyle(LeverTheme.inkPrimary)
                                                        .padding(.horizontal, 12)
                                                        .padding(.vertical, 6)
                                                        .background(
                                                            Capsule()
                                                                .fill(LeverTheme.surfaceInset)
                                                        )
                                                }
                                            }
                                            .buttonStyle(.plain)
                                            .disabled(restoringKey != nil)
                                        }
                                        .listRowBackground(LeverTheme.surface)
                                    }
                                }
                            }
                        }
                    }
                    .listStyle(.insetGrouped)
                    .scrollContentBackground(.hidden)
                }
            }
        }
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(title: "已归档 Agent", onBack: { dismiss() }) {
                EmptyView()
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .task {
            await reloadAll()
        }
    }

    @MainActor
    private func reloadAll() async {
        isLoading = true
        errorMessage = nil
        defer { isLoading = false }
        var map: [String: [ArchiveRecord]] = [:]
        for dev in adminDevices {
            if let list = try? await store.fetchArchivedAgents(deviceId: dev.id) {
                map[dev.id] = list
            }
        }
        archivedByDevice = map
    }

    @MainActor
    private func restore(deviceId: String, agent: ArchiveRecord) async {
        let key = "\(deviceId):\(agent.id)"
        restoringKey = key
        errorMessage = nil
        defer { restoringKey = nil }
        do {
            _ = try await store.restoreArchivedAgent(deviceId: deviceId, agent: agent)
            Haptics.medium()
            archivedByDevice[deviceId]?.removeAll { $0.id == agent.id }
            store.showBanner("已恢复「\(agent.title ?? "Agent")」")
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}

private struct AgentMemoryEditorSheet: View {
    @Environment(\.dismiss) private var dismiss
    let initialContent: String
    let maxBytes: Int
    let readOnly: Bool
    let onSave: (String) async throws -> Void

    @State private var draft: String
    @State private var saving = false
    @State private var errorMessage: String?

    init(
        initialContent: String,
        maxBytes: Int,
        readOnly: Bool,
        onSave: @escaping (String) async throws -> Void
    ) {
        self.initialContent = initialContent
        self.maxBytes = maxBytes
        self.readOnly = readOnly
        self.onSave = onSave
        _draft = State(initialValue: initialContent)
    }

    private var draftBytes: Int { draft.utf8.count }
    private var overLimit: Bool { draftBytes > maxBytes }
    private var dirty: Bool { draft != initialContent }

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text("代码结构以仓库为准，仅记录偏好、决策与环境踩坑。")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Spacer()
                    Text("\(draftBytes) / \(maxBytes) B")
                        .font(.system(size: 12).monospacedDigit())
                        .foregroundStyle(overLimit ? Color.red : LeverTheme.inkTertiary)
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)

                if readOnly {
                    Text("设备离线或无管理权限，当前仅支持只读查看。")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                        .padding(.horizontal, 16)
                }
                if let errorMessage {
                    Text(errorMessage)
                        .font(.system(size: 12))
                        .foregroundStyle(Color.red)
                        .padding(.horizontal, 16)
                }

                TextEditor(text: $draft)
                    .font(.system(size: 13.5, design: .monospaced))
                    .disabled(readOnly)
                    .scrollContentBackground(.hidden)
                    .padding(10)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(LeverTheme.surface)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                            )
                    )
                    .padding(.horizontal, 16)
                    .padding(.bottom, 16)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("MEMORY.md")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                if !readOnly {
                    ToolbarItem(placement: .confirmationAction) {
                        Button(saving ? "保存中…" : "保存") {
                            Task {
                                saving = true
                                errorMessage = nil
                                defer { saving = false }
                                do {
                                    try await onSave(draft)
                                    dismiss()
                                } catch {
                                    errorMessage = error.localizedDescription
                                }
                            }
                        }
                        .disabled(!dirty || overLimit || saving)
                    }
                }
            }
        }
    }
}
