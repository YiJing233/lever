import SwiftUI
import UIKit

private enum AutomationWorkbenchTab: String, CaseIterable, Identifiable {
    case inbox = "产物"
    case attention = "需处理"
    case plans = "计划"
    var id: String { rawValue }
}

struct PlanRoute: Hashable {
    let deviceId: String
    let planId: String
}

struct RunRoute: Hashable {
    let deviceId: String
    let runId: String
}

private struct NewPlanTarget: Identifiable {
    let deviceId: String
    var id: String { deviceId }
}

/// Desktop-aligned Automation Workbench across every paired device:
/// - Deliverable Inbox (auto-collapses silent healthy runs, grouped by day)
/// - Attention Center (failed runs, pending approvals, unaccepted work items, and plan warnings)
/// - Plans Monitor (KPI summary + grouped plan cards with Agent avatars, 7-dot pulse bar, and 1-tap Liquid Glass run trigger)
struct AutomationsView: View {
    @Bindable var works: WorksStore
    var searchPresentation: SearchPresentationState
    let onOpenPlan: (PlanRoute) -> Void
    let onOpenRun: (RunRoute) -> Void

    @State private var chromeState = WorkbenchTabChromeState(initial: AutomationWorkbenchTab.inbox)
    @State private var tabStripHeight: CGFloat = 40
    @State private var deviceFilter: String?
    @State private var showSilentInInbox = false
    @State private var creating: NewPlanTarget?
    @State private var showAdminGuide = false
    @State private var dispatchingTask: BoardTask?
    @State private var runningPlanIds: Set<String> = []
    @State private var fixingPlanIds: Set<String> = []

    private var devices: [DeviceInfo] { works.devices }
    private var adminOnlineDevices: [DeviceInfo] {
        devices.filter { works.isAdmin($0.id) && works.isOnline($0.id) }
    }
    private func inScope(_ device: String) -> Bool {
        deviceFilter == nil || deviceFilter == device
    }

    private var scopedPlans: [(device: String, plan: Automation)] {
        works.plans.filter { inScope($0.device) }
    }

    private var scopedRuns: [(device: String, run: AutomationRun)] {
        works.runs.filter { inScope($0.device) }
    }

    var body: some View {
        let plans = scopedPlans
        let runs = scopedRuns
        let nonSilent = runs.filter { !works.isSilentOutcome($0.run, plan: works.plan($0.device, $0.run.automationId)) }
        let hiddenSilent = max(0, runs.count - nonSilent.count)
        let attnRuns = runs.filter { works.runNeedsAttention($0.device, $0.run) }
        let attnPlans = plans.filter { works.planHasAttentionAlert($0.device, $0.plan) }
        let attnCount = attnRuns.count + attnPlans.count
        let activeCount = plans.filter(\.plan.enabled).count
        let tabItems: [SegmentedOptionItem<AutomationWorkbenchTab>] = [
            SegmentedOptionItem(
                value: AutomationWorkbenchTab.inbox,
                title: "产物",
                badge: nonSilent.count,
                badgeTone: .neutral
            ),
            SegmentedOptionItem(
                value: AutomationWorkbenchTab.attention,
                title: "需处理",
                badge: attnCount,
                badgeTone: .attention
            ),
            SegmentedOptionItem(
                value: AutomationWorkbenchTab.plans,
                title: "计划",
                badge: plans.count,
                badgeTone: .neutral
            ),
        ]

        ZStack(alignment: .top) {
            HorizontalTabPager(chromeState: chromeState) {
                inboxFeedView(
                    plans: plans,
                    runs: runs,
                    nonSilent: nonSilent,
                    hiddenSilentCount: hiddenSilent
                )
                .containerRelativeFrame(.horizontal)
                .id(AutomationWorkbenchTab.inbox)

                attentionFeedView(
                    attentionPlans: attnPlans,
                    attentionRuns: attnRuns
                )
                .containerRelativeFrame(.horizontal)
                .id(AutomationWorkbenchTab.attention)

                plansOverviewView(
                    plans: plans,
                    activePlanCount: activeCount,
                    totalAttentionBadge: attnCount
                )
                .containerRelativeFrame(.horizontal)
                .id(AutomationWorkbenchTab.plans)
            }

            WorkbenchFloatingTabStrip(chromeState: chromeState) { measured in
                tabStripHeight = measured
            } content: {
                AutomationsFloatingTabBar(
                    chromeState: chromeState,
                    items: tabItems,
                    devices: devices,
                    deviceFilter: $deviceFilter,
                    works: works
                )
            }
        }
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            AutomationsTopRowHeader(
                chromeState: chromeState,
                tabItems: tabItems,
                attnCount: attnCount,
                activeCount: activeCount,
                onOpenSearch: {
                    searchPresentation.open(initialDeviceId: deviceFilter, origin: .headerButton)
                },
                createButton: { createHeaderButton }
            )
        }
        .modifier(SoftBottomScrollEdgeModifier())
        .sheet(item: $creating) { item in
            AutomationEditor(works: works, deviceId: item.deviceId, plan: nil) { created in
                onOpenPlan(created)
            }
        }
        .sheet(isPresented: $showAdminGuide) {
            AdminAccessGuideSheet(store: works.store)
        }
        .sheet(item: $dispatchingTask) { task in
            DispatchSheet(works: works, task: task)
        }
    }

    // MARK: - Create Automation Header Button

    @ViewBuilder
    private var createHeaderButton: some View {
        if let dev = deviceFilter {
            LiquidGlassIconButton(
                systemImage: "plus",
                accessibilityLabel: "新建自动化",
                size: 36
            ) {
                if works.isAdmin(dev) && works.isOnline(dev) {
                    creating = NewPlanTarget(deviceId: dev)
                } else {
                    showAdminGuide = true
                }
            }
        } else if adminOnlineDevices.count == 1, let dev = adminOnlineDevices.first {
            LiquidGlassIconButton(
                systemImage: "plus",
                accessibilityLabel: "新建自动化",
                size: 36
            ) {
                creating = NewPlanTarget(deviceId: dev.id)
            }
        } else if adminOnlineDevices.count > 1 {
            let plusGlyph = Image(systemName: "plus")
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(LeverTheme.inkPrimary)
                .frame(width: 36, height: 36)
                .contentShape(Circle())

            Menu {
                ForEach(adminOnlineDevices) { dev in
                    Button(dev.name) { creating = NewPlanTarget(deviceId: dev.id) }
                }
            } label: {
                if #available(iOS 26.0, *) {
                    plusGlyph.glassEffect(.regular.interactive(), in: Circle())
                } else {
                    plusGlyph
                        .background(LeverTheme.surfaceInset, in: Circle())
                        .overlay(Circle().strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
                }
            }
            .accessibilityLabel("选择设备新建自动化")
        } else {
            LiquidGlassIconButton(
                systemImage: "plus",
                accessibilityLabel: "新建自动化",
                size: 36
            ) {
                showAdminGuide = true
            }
        }
    }

    // MARK: - View 1: Deliverable Runs Inbox (Day-Grouped + Silent Filter)

    private func inboxFeedView(
        plans: [(device: String, plan: Automation)],
        runs: [(device: String, run: AutomationRun)],
        nonSilent: [(device: String, run: AutomationRun)],
        hiddenSilentCount: Int
    ) -> some View {
        let shownRuns = showSilentInInbox ? runs : nonSilent
        let dayGroups = groupRunsByDay(shownRuns)

        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 14) {
                if hiddenSilentCount > 0 {
                    HStack {
                        HStack(spacing: 6) {
                            Image(systemName: "bell.slash")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                            Text(showSilentInInbox ? "正在显示全部记录（含 \(hiddenSilentCount) 次静默守护）" : "已自动折叠 \(hiddenSilentCount) 次无异常静默运行")
                                .font(.system(size: 12.5))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                        Spacer()
                        LiquidGlassCapsuleButton(title: showSilentInInbox ? "隐藏静默" : "显示", size: .xs) {
                            withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
                                showSilentInInbox.toggle()
                            }
                        }
                    }
                    .padding(.horizontal, 18)
                }

                if dayGroups.isEmpty {
                    emptyInboxState(hasPlans: !plans.isEmpty)
                        .padding(.top, 44)
                        .padding(.horizontal, 20)
                } else {
                    ForEach(dayGroups, id: \.dayLabel) { group in
                        VStack(alignment: .leading, spacing: 8) {
                            WorkbenchSectionHeader(
                                title: group.dayLabel,
                                subtitle: "\(group.entries.count) 次运行"
                            )
                            .padding(.horizontal, 16)

                            ForEach(group.entries, id: \.run.id) { entry in
                                AutomationRunCardView(
                                    works: works,
                                    deviceId: entry.device,
                                    run: entry.run,
                                    plan: works.plan(entry.device, entry.run.automationId),
                                    showDevice: devices.count > 1 && deviceFilter == nil,
                                    onOpen: { onOpenRun(RunRoute(deviceId: entry.device, runId: entry.run.id)) },
                                    onDispatchWorkItem: { itemTask in dispatchingTask = itemTask }
                                )
                                .padding(.horizontal, 16)
                            }
                        }
                    }
                }
            }
            .padding(.top, tabStripHeight + 2)
            .padding(.bottom, 28)
        }
        .scrollDismissesKeyboard(.interactively)
        .onScrollGeometryChange(for: CGFloat.self) { geo in
            let scrollY = geo.contentOffset.y + geo.contentInsets.top
            if scrollY < 0 {
                return max(-120, scrollY)
            }
            guard geo.contentSize.height > geo.containerSize.height + 12 else { return 0 }
            return min(tabStripHeight + 12, scrollY)
        } action: { _, clampedY in
            chromeState.updateScrollY(clampedY, for: .inbox)
        }
        .refreshable { await works.refresh(forceReconnect: true) }
    }

    private func emptyInboxState(hasPlans: Bool) -> some View {
        VStack(spacing: 12) {
            Image(systemName: "sparkles")
                .font(.system(size: 32, weight: .light))
                .foregroundStyle(LeverTheme.inkTertiary)

            Text("暂无待消费的运行产物")
                .font(.system(size: 16, weight: .semibold))
                .foregroundStyle(LeverTheme.inkPrimary)

            Text(!hasPlans
                 ? "创建定时或事件驱动的自动化，让 Agent 定期执行巡检、汇报或提议待办。"
                 : "主动交付与重要运行产物会按天汇总在这里。")
                .font(.system(size: 13))
                .foregroundStyle(LeverTheme.inkSecondary)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 12)

            HStack(spacing: 10) {
                if hasPlans {
                    LiquidGlassCapsuleButton(title: "查看自动化计划", systemImage: "list.bullet", size: .sm) {
                        chromeState.select(.plans, animated: true)
                    }
                }
                LiquidGlassProminentButton(title: "新建自动化", systemImage: "plus", size: .sm) {
                    triggerCreateAutomation()
                }
            }
            .padding(.top, 4)
        }
        .frame(maxWidth: .infinity)
    }

    // MARK: - View 2: Attention Center (Failed / Pending Approval / Config Alerts)

    private func attentionFeedView(
        attentionPlans: [(device: String, plan: Automation)],
        attentionRuns: [(device: String, run: AutomationRun)]
    ) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 16) {
                if attentionPlans.isEmpty && attentionRuns.isEmpty {
                    VStack(spacing: 12) {
                        Image(systemName: "checkmark.shield")
                            .font(.system(size: 34, weight: .light))
                            .foregroundStyle(LeverTheme.runningEmerald)
                        Text("全部自动化运行健康")
                            .font(.system(size: 16, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Text("当前没有失败冒泡、等待确认的权限审批或配置异常。")
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .multilineTextAlignment(.center)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.top, 48)
                    .padding(.horizontal, 24)
                } else {
                    if !attentionPlans.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            WorkbenchSectionHeader(title: "配置与权限需关注", count: attentionPlans.count)
                                .padding(.horizontal, 16)

                            ForEach(attentionPlans, id: \.plan.id) { entry in
                                AutomationPlanCardView(
                                    works: works,
                                    deviceId: entry.device,
                                    plan: entry.plan,
                                    showDevice: devices.count > 1 && deviceFilter == nil,
                                    isTriggering: runningPlanIds.contains(entry.plan.id),
                                    isFixingPermission: fixingPlanIds.contains(entry.plan.id),
                                    onOpen: { onOpenPlan(PlanRoute(deviceId: entry.device, planId: entry.plan.id)) },
                                    onRunNow: { triggerPlanNow(entry.device, entry.plan) },
                                    onFixAskPermission: { fixAskPermissionNow(entry.device, entry.plan) }
                                )
                                .padding(.horizontal, 16)
                            }
                        }
                    }

                    if !attentionRuns.isEmpty {
                        let dismissibleRuns = attentionRuns.filter {
                            works.canEditWorks($0.device) && works.isAutomationRunDismissible($0.device, $0.run)
                        }
                        VStack(alignment: .leading, spacing: 8) {
                            HStack(alignment: .center, spacing: 8) {
                                WorkbenchSectionHeader(title: "运行需处理", count: attentionRuns.count)
                                if dismissibleRuns.count > 1 {
                                    LiquidGlassCapsuleButton(
                                        title: dismissibleRuns.count == attentionRuns.count
                                            ? "全部标为已处理"
                                            : "失败项标为已处理 (\(dismissibleRuns.count))",
                                        systemImage: "checkmark",
                                        size: .xs
                                    ) {
                                        markAllHandled(dismissibleRuns)
                                    }
                                    .fixedSize()
                                }
                            }
                            .padding(.horizontal, 16)

                            ForEach(attentionRuns, id: \.run.id) { entry in
                                AutomationRunCardView(
                                    works: works,
                                    deviceId: entry.device,
                                    run: entry.run,
                                    plan: works.plan(entry.device, entry.run.automationId),
                                    showDevice: devices.count > 1 && deviceFilter == nil,
                                    isAttentionFeed: true,
                                    onOpen: { onOpenRun(RunRoute(deviceId: entry.device, runId: entry.run.id)) },
                                    onDispatchWorkItem: { itemTask in dispatchingTask = itemTask }
                                )
                                .padding(.horizontal, 16)
                            }
                        }
                    }
                }
            }
            .padding(.top, tabStripHeight + 2)
            .padding(.bottom, 28)
        }
        .scrollDismissesKeyboard(.interactively)
        .onScrollGeometryChange(for: CGFloat.self) { geo in
            let scrollY = geo.contentOffset.y + geo.contentInsets.top
            if scrollY < 0 {
                return max(-120, scrollY)
            }
            guard geo.contentSize.height > geo.containerSize.height + 12 else { return 0 }
            return min(tabStripHeight + 12, scrollY)
        } action: { _, clampedY in
            chromeState.updateScrollY(clampedY, for: .attention)
        }
        .refreshable { await works.refresh(forceReconnect: true) }
    }

    // MARK: - View 3: Plans Monitor & Grouped List

    private func plansOverviewView(
        plans: [(device: String, plan: Automation)],
        activePlanCount: Int,
        totalAttentionBadge: Int
    ) -> some View {
        let deliveryPlans = plans.filter { $0.plan.enabled && works.notifyPolicy(of: $0.plan) != "silent" }
        let silentPlans = plans.filter { $0.plan.enabled && works.notifyPolicy(of: $0.plan) == "silent" }
        let pausedPlans = plans.filter { !$0.plan.enabled }

        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 16) {
                if !plans.isEmpty {
                    kpiStrip(
                        active: activePlanCount,
                        total: plans.count,
                        silent: silentPlans.count,
                        attention: totalAttentionBadge
                    )
                    .padding(.horizontal, 16)
                }

                if plans.isEmpty {
                    VStack(spacing: 12) {
                        Image(systemName: "infinity")
                            .font(.system(size: 32, weight: .light))
                            .foregroundStyle(LeverTheme.inkTertiary)
                        Text("还没有自动化计划")
                            .font(.system(size: 16, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Text("支持按天/周/月/固定间隔或 Webhook 事件自动驱动一个或多个 Agent 执行任务。")
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal, 16)
                        LiquidGlassProminentButton(title: "新建第一个自动化", systemImage: "plus", size: .sm) {
                            triggerCreateAutomation()
                        }
                        .padding(.top, 4)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.top, 44)
                    .padding(.horizontal, 20)
                } else {
                    planGroupSection(title: "主动推送 / 交付", items: deliveryPlans)
                    planGroupSection(title: "静默守护", items: silentPlans)
                    planGroupSection(title: "已暂停", items: pausedPlans)
                }
            }
            .padding(.top, tabStripHeight + 2)
            .padding(.bottom, 28)
        }
        .scrollDismissesKeyboard(.interactively)
        .onScrollGeometryChange(for: CGFloat.self) { geo in
            let scrollY = geo.contentOffset.y + geo.contentInsets.top
            if scrollY < 0 {
                return max(-120, scrollY)
            }
            guard geo.contentSize.height > geo.containerSize.height + 12 else { return 0 }
            return min(tabStripHeight + 12, scrollY)
        } action: { _, clampedY in
            chromeState.updateScrollY(clampedY, for: .plans)
        }
        .refreshable { await works.refresh(forceReconnect: true) }
    }

    private func kpiStrip(active: Int, total: Int, silent: Int, attention: Int) -> some View {
        HStack(spacing: 8) {
            kpiCell(label: "启用计划", value: "\(active)", sub: "共 \(total) 条", tone: .neutral)
            kpiCell(label: "静默守护", value: "\(silent)", sub: "零打扰巡检", tone: .neutral)
            kpiCell(
                label: "需处理",
                value: "\(attention)",
                sub: attention == 0 ? "全部健康" : "异常或待审",
                tone: attention > 0 ? .attention : .running
            )
        }
    }

    private func kpiCell(label: String, value: String, sub: String, tone: StatusPillTone) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label)
                .font(.system(size: 11.5, weight: .medium))
                .foregroundStyle(LeverTheme.inkSecondary)
            Text(value)
                .font(.system(size: 20, weight: .bold).monospacedDigit())
                .foregroundStyle(
                    tone == .attention ? LeverTheme.approvalAmber
                        : tone == .running ? LeverTheme.runningEmerald
                        : LeverTheme.inkPrimary
                )
            Text(sub)
                .font(.system(size: 11))
                .foregroundStyle(LeverTheme.inkTertiary)
                .lineLimit(1)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            RoundedRectangle(cornerRadius: 13, style: .continuous)
                .fill(LeverTheme.surface)
                .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
        )
    }

    @ViewBuilder
    private func planGroupSection(title: String, items: [(device: String, plan: Automation)]) -> some View {
        if !items.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                WorkbenchSectionHeader(title: title, count: items.count)
                    .padding(.horizontal, 16)

                ForEach(items, id: \.plan.id) { entry in
                    AutomationPlanCardView(
                        works: works,
                        deviceId: entry.device,
                        plan: entry.plan,
                        showDevice: devices.count > 1 && deviceFilter == nil,
                        isTriggering: runningPlanIds.contains(entry.plan.id),
                        onOpen: { onOpenPlan(PlanRoute(deviceId: entry.device, planId: entry.plan.id)) },
                        onRunNow: { triggerPlanNow(entry.device, entry.plan) }
                    )
                    .padding(.horizontal, 16)
                }
            }
        }
    }

    // MARK: - Actions & Grouping Helpers

    private func triggerCreateAutomation() {
        if let dev = deviceFilter {
            if works.isAdmin(dev) && works.isOnline(dev) {
                creating = NewPlanTarget(deviceId: dev)
            } else {
                showAdminGuide = true
            }
        } else if let first = adminOnlineDevices.first {
            creating = NewPlanTarget(deviceId: first.id)
        } else {
            showAdminGuide = true
        }
    }

    private func triggerPlanNow(_ deviceId: String, _ plan: Automation) {
        guard !runningPlanIds.contains(plan.id) else { return }
        runningPlanIds.insert(plan.id)
        Task {
            do {
                try await works.runNow(deviceId, plan)
                works.store.showBanner("已触发「\(plan.name)」立即运行")
            } catch {
                works.store.showBanner("运行失败：\(error.localizedDescription)")
            }
            runningPlanIds.remove(plan.id)
        }
    }

    private func fixAskPermissionNow(_ deviceId: String, _ plan: Automation) {
        guard !fixingPlanIds.contains(plan.id) else { return }
        fixingPlanIds.insert(plan.id)
        Task {
            do {
                _ = try await works.switchPlanToAutoPermission(deviceId, plan)
                works.store.showBanner("已将「\(plan.name)」切为自动权限")
            } catch {
                works.store.showBanner("修改失败：\(error.localizedDescription)")
            }
            fixingPlanIds.remove(plan.id)
        }
    }

    private func markAllHandled(_ entries: [(device: String, run: AutomationRun)]) {
        guard !entries.isEmpty else { return }
        Haptics.success()
        withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
            works.setAutomationRunsDone(entries, done: true)
        }
        works.store.showBanner(
            "已将 \(entries.count) 条运行标为已处理",
            actionLabel: "撤销"
        ) {
            withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
                works.setAutomationRunsDone(entries, done: false)
            }
            works.store.showBanner("已恢复到需处理")
        }
    }

    private func groupRunsByDay(_ list: [(device: String, run: AutomationRun)]) -> [(dayLabel: String, entries: [(device: String, run: AutomationRun)])] {
        var groups: [(dayLabel: String, entries: [(device: String, run: AutomationRun)])] = []
        var indexByLabel: [String: Int] = [:]
        for entry in list {
            let label = formatAutomationDayLabel(entry.run.createdAt)
            if let idx = indexByLabel[label] {
                groups[idx].entries.append(entry)
            } else {
                indexByLabel[label] = groups.count
                groups.append((label, [entry]))
            }
        }
        return groups
    }
}

/// Isolated top bar row for `AutomationsView` so tab-collapse and active-tab switches never
/// invalidate `AutomationsView` or its three paged list views.
private struct AutomationsTopRowHeader<CreateButton: View>: View {
    var chromeState: WorkbenchTabChromeState<AutomationWorkbenchTab>
    let tabItems: [SegmentedOptionItem<AutomationWorkbenchTab>]
    let attnCount: Int
    let activeCount: Int
    let onOpenSearch: () -> Void
    @ViewBuilder let createButton: () -> CreateButton

    var body: some View {
        HStack(alignment: .center, spacing: 8) {
            Text("自动化")
                .font(.system(size: 27, weight: .bold))
                .foregroundStyle(LeverTheme.inkPrimary)
                .fixedSize()

            WorkbenchCollapsedTabMenu(items: tabItems, chromeState: chromeState)

            if !chromeState.isTabBarCollapsed {
                if attnCount > 0 {
                    WorkbenchStatusPill(
                        text: "\(attnCount) 需处理",
                        showDot: true,
                        tone: .attention
                    )
                } else if activeCount > 0 {
                    WorkbenchStatusPill(
                        text: "\(activeCount) 运行中",
                        showDot: true,
                        tone: .running
                    )
                }
            }

            Spacer(minLength: 4)

            LiquidGlassGroup(spacing: 8) {
                HStack(spacing: 8) {
                    LiquidGlassIconButton(
                        systemImage: "magnifyingglass",
                        accessibilityLabel: "搜索自动化",
                        size: 36,
                        action: onOpenSearch
                    )

                    createButton()
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 8)
    }
}

/// Isolated compact Liquid Glass tab strip for `AutomationsView` that scrolls away smoothly on scroll.
private struct AutomationsFloatingTabBar: View {
    var chromeState: WorkbenchTabChromeState<AutomationWorkbenchTab>
    let items: [SegmentedOptionItem<AutomationWorkbenchTab>]
    let devices: [DeviceInfo]
    @Binding var deviceFilter: String?
    let works: WorksStore

    var body: some View {
        VStack(spacing: 8) {
            LiquidGlassSegmentedBar(
                items: items,
                selection: Binding(
                    get: { chromeState.selection },
                    set: { chromeState.select($0, animated: true) }
                )
            )

            if devices.count > 1 {
                DeviceFilterStrip(
                    hosts: devices,
                    selectedDeviceId: $deviceFilter,
                    unreadCount: { devId in
                        let devRuns = (works.automations[devId]?.runs ?? []).filter { works.runNeedsAttention(devId, $0) }.count
                        let devPlans = (works.automations[devId]?.automations ?? []).filter {
                            works.planHasAttentionAlert(devId, $0)
                        }.count
                        return devRuns + devPlans
                    }
                )
            }
        }
        .padding(.horizontal, 16)
        .padding(.bottom, 8)
    }
}

// MARK: - Rich Automation Plan Card (Avatars + Next Countdown + 7-Dot Pulse + Liquid Glass Quick Run)

private struct AutomationPlanCardView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let plan: Automation
    let showDevice: Bool
    let isTriggering: Bool
    var isFixingPermission: Bool = false
    let onOpen: () -> Void
    let onRunNow: () -> Void
    var onFixAskPermission: (() -> Void)? = nil

    private var adminOnline: Bool {
        works.isAdmin(deviceId) && works.isOnline(deviceId)
    }
    private var hasAskWarning: Bool {
        plan.enabled && works.planHasAskPermission(deviceId, plan)
    }
    private var warningText: String? {
        if let err = plan.error, !err.isEmpty { return err }
        if let sErr = plan.sourceError, !sErr.isEmpty { return sErr }
        if plan.sourceDisabled == true { return "事件插件已停用" }
        if hasAskWarning { return "当前为询问权限，无人值守运行遇操作会暂停" }
        return nil
    }

    var body: some View {
        HStack(alignment: .center, spacing: 11) {
            Button(action: onOpen) {
                HStack(alignment: .center, spacing: 11) {
                    AgentAvatarStack(
                        store: works.store,
                        deviceId: deviceId,
                        agentIds: plan.effectiveTargets.map(\.agentId),
                        size: 32
                    )

                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text(plan.name)
                                .font(.system(size: 15.5, weight: .semibold))
                                .foregroundStyle(plan.enabled ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                                .lineLimit(1)

                            if works.notifyPolicy(of: plan) == "silent" {
                                Image(systemName: "bell.slash.fill")
                                    .font(.system(size: 10.5))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                        }

                        HStack(spacing: 5) {
                            Image(systemName: triggerSymbol(plan.trigger))
                                .font(.system(size: 10.5, weight: .medium))
                            Text(scheduleSummary(plan.trigger))
                            Text("·")
                            Text(nextRunSummary(plan))
                            if showDevice, let devName = works.device(deviceId)?.name {
                                Text("· \(devName)")
                            }
                        }
                        .font(.system(size: 12).monospacedDigit())
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .lineLimit(1)

                        if let warningText {
                            HStack(spacing: 4) {
                                Image(systemName: "exclamationmark.triangle.fill")
                                    .font(.system(size: 10.5))
                                Text(warningText)
                                    .lineLimit(1)
                            }
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(LeverTheme.approvalAmber)
                        }
                    }

                    Spacer(minLength: 4)

                    if let recent = plan.recentRuns, !recent.isEmpty {
                        AutomationPulseDots(runs: recent)
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if adminOnline {
                if hasAskWarning, let onFixAskPermission {
                    LiquidGlassCapsuleButton(
                        title: "切为自动",
                        size: .xs,
                        isLoading: isFixingPermission,
                        action: onFixAskPermission
                    )
                    .fixedSize()
                } else {
                    LiquidGlassIconButton(
                        systemImage: "play.fill",
                        accessibilityLabel: "立即运行 \(plan.name)",
                        size: 34,
                        iconSize: 12,
                        isLoading: isTriggering,
                        action: onRunNow
                    )
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .background(
            RoundedRectangle(cornerRadius: 15, style: .continuous)
                .fill(LeverTheme.surface)
                .overlay(
                    RoundedRectangle(cornerRadius: 15, style: .continuous)
                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                )
        )
        .contextMenu {
            Button(action: onOpen) {
                Label("查看计划详情", systemImage: "doc.text.magnifyingglass")
            }
            if adminOnline {
                if hasAskWarning, let onFixAskPermission {
                    Button(action: onFixAskPermission) {
                        Label("切为自动权限", systemImage: "bolt.shield")
                    }
                }
                Button(action: onRunNow) {
                    Label("立即运行", systemImage: "play.fill")
                }
                Button {
                    Task { try? await works.setPlanEnabled(deviceId, plan, !plan.enabled) }
                } label: {
                    Label(plan.enabled ? "暂停计划" : "启用计划", systemImage: plan.enabled ? "pause.circle" : "play.circle")
                }
            }
        }
    }
}

// MARK: - Rich Automation Run Card (Agent Avatar + Diff + Linked WorkItems Quick Triage)

struct AutomationRunCardView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let run: AutomationRun
    let plan: Automation?
    let showDevice: Bool
    var isAttentionFeed: Bool = false
    let onOpen: () -> Void
    var onDispatchWorkItem: ((BoardTask) -> Void)? = nil

    @State private var activeControl: AutomationRunControlAction?
    @State private var isAnsweringRequest = false

    private var agentRec: ArchiveRecord? {
        works.resolveRunAgentRecord(deviceId, run: run, plan: plan)
    }
    private var silent: Bool {
        works.isSilentOutcome(run, plan: plan)
    }
    private var handled: Bool {
        run.status == "failed" && works.isAutomationRunDone(deviceId, run)
    }
    private var dismissible: Bool {
        works.isAutomationRunDismissible(deviceId, run)
    }
    private var reopenable: Bool {
        works.canReopenAutomationRun(deviceId, run)
    }
    private var pendingReq: ArchiveRecord? {
        works.pendingRequest(deviceId: deviceId, runId: run.execution?.runId)
    }
    private var isSilentBubble: Bool {
        guard let plan, works.notifyPolicy(of: plan) == "silent" else { return false }
        return (run.status == "failed" && !handled) || run.status == "waiting_user" || pendingReq != nil
    }
    private var linkedItems: [WorkItem] {
        (run.workItemIds ?? []).compactMap { works.workItem(deviceId, $0) }
    }
    private var pendingLinkedItems: [WorkItem] {
        linkedItems.filter { item in
            guard !item.done else { return false }
            let wf = works.workflow(deviceId, item.id)
            let ex = works.execution(deviceId, item.id)
            return wf?.accepted != true && wf?.closed != true && wf?.queue == nil && ex == nil
        }
    }
    private var canControlActiveRun: Bool {
        guard run.execution != nil, works.isOnline(deviceId) else { return false }
        return ["queued", "starting", "running", "waiting_user", "cancelling", "paused"].contains(run.status)
    }
    private var canRetryFailedRun: Bool {
        run.status == "failed" && run.execution != nil && works.isOnline(deviceId)
    }
    private var needsChatFallbackForWaiting: Bool {
        run.status == "waiting_user" && pendingReq == nil && run.execution != nil
    }
    private var hasDirectRunActions: Bool {
        (dismissible && works.canEditWorks(deviceId))
            || canRetryFailedRun
            || canControlActiveRun
            || needsChatFallbackForWaiting
    }
    private var maxInlineWorkItems: Int { isAttentionFeed ? 3 : 2 }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button(action: onOpen) {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        if let rec = agentRec {
                            AgentAvatarView(
                                name: rec.title ?? "AG",
                                avatar: rec.avatar,
                                avatarSpec: rec.avatarSpec,
                                deviceId: deviceId,
                                store: works.store,
                                seed: rec.id,
                                size: 24
                            )
                        }

                        Text(run.name)
                            .font(.system(size: 15, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .lineLimit(1)

                        Spacer(minLength: 4)

                        let statusInfo = runStatusMeta(run.status, silent: silent)
                        WorkbenchStatusPill(
                            text: statusInfo.label,
                            showDot: true,
                            tone: statusInfo.tone
                        )
                    }

                    if handled || (pendingReq != nil && run.status != "waiting_user") || isSilentBubble {
                        HStack(spacing: 6) {
                            if handled {
                                WorkbenchStatusPill(text: "已处理", systemImage: "checkmark", tone: .neutral)
                            }
                            if pendingReq != nil && run.status != "waiting_user" {
                                WorkbenchStatusPill(text: "需审批", showDot: true, tone: .attention)
                            }
                            if isSilentBubble {
                                WorkbenchStatusPill(text: "静默冒泡", systemImage: "bell.slash", tone: .danger)
                            }
                            Spacer(minLength: 0)
                        }
                    }

                    if let rawText = run.error ?? run.summary {
                        let cleaned = cleanRunPreview(rawText)
                        if !cleaned.isEmpty {
                            Text(cleaned)
                                .font(.system(size: 13.5))
                                .foregroundStyle(run.error != nil ? LeverTheme.approvalAmber : LeverTheme.inkSecondary)
                                .lineLimit(2)
                                .multilineTextAlignment(.leading)
                        }
                    }

                    HStack(spacing: 7) {
                        Text(formatCompactRunTime(run.createdAt))
                            .monospacedDigit()

                        if let dur = formatRunDuration(start: run.createdAt, end: run.finishedAt) {
                            Text("· \(dur)")
                                .monospacedDigit()
                        }

                        if let changes = run.changeSummary, changes.files > 0 {
                            HStack(spacing: 3) {
                                Text("+\(changes.additions)")
                                    .foregroundStyle(LeverTheme.runningEmerald)
                                Text("-\(changes.deletions)")
                                    .foregroundStyle(LeverTheme.unreadRed)
                            }
                            .font(.system(size: 11.5, weight: .medium).monospacedDigit())
                        }

                        if let prs = run.pullRequests, let firstPR = prs.first {
                            Text("PR #\(firstPR.number)")
                                .font(.system(size: 11.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }

                        if let findings = run.reportItems, !findings.isEmpty {
                            Text("\(findings.count) 条发现")
                        }

                        if showDevice, let devName = works.device(deviceId)?.name {
                            Text(devName)
                        }
                    }
                    .font(.system(size: 11.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
                    .lineLimit(1)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if let pendingReq, works.isOnline(deviceId) {
                inlinePendingRequestBox(pendingReq)
            }

            if !pendingLinkedItems.isEmpty && works.canEditWorks(deviceId) {
                VStack(alignment: .leading, spacing: 9) {
                    Divider().overlay(LeverTheme.hairline)

                    ForEach(pendingLinkedItems.prefix(maxInlineWorkItems)) { item in
                        VStack(alignment: .leading, spacing: 7) {
                            HStack(alignment: .top, spacing: 6) {
                                Image(systemName: "sparkles")
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(LeverTheme.approvalAmber)
                                    .padding(.top, 2)
                                Text(item.title)
                                    .font(.system(size: 13, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.leading)
                            }

                            LiquidGlassGroup(spacing: 6) {
                                HStack(spacing: 6) {
                                    LiquidGlassProminentButton(title: "采纳", systemImage: "checkmark", size: .xs) {
                                        let bTask = BoardTask(deviceId: deviceId, taskId: item.id, record: "workItem", title: item.title, status: .unconfirmed)
                                        withAnimation(.spring(response: 0.25, dampingFraction: 0.88)) {
                                            works.workflow(bTask, "accept")
                                        }
                                        works.store.showBanner("已采纳进看板")
                                    }
                                    if let onDispatchWorkItem, works.isOnline(deviceId) {
                                        LiquidGlassCapsuleButton(title: "派发", systemImage: "paperplane", size: .xs) {
                                            let bTask = BoardTask(
                                                deviceId: deviceId,
                                                taskId: item.id,
                                                record: "workItem",
                                                title: item.title,
                                                status: .unconfirmed,
                                                agentId: item.assigneeAgentId,
                                                project: item.project ?? "",
                                                priority: item.priority ?? "",
                                                body: item.body ?? ""
                                            )
                                            onDispatchWorkItem(bTask)
                                        }
                                    }
                                    LiquidGlassCapsuleButton(title: "忽略", size: .xs) {
                                        let bTask = BoardTask(deviceId: deviceId, taskId: item.id, record: "workItem", title: item.title, status: .unconfirmed)
                                        withAnimation(.spring(response: 0.25, dampingFraction: 0.88)) {
                                            works.workflow(bTask, "close")
                                        }
                                        works.store.showBanner("已忽略工作项")
                                    }
                                    Spacer(minLength: 0)
                                }
                            }
                        }
                    }

                    if pendingLinkedItems.count > maxInlineWorkItems {
                        Button(action: onOpen) {
                            Text("还有 \(pendingLinkedItems.count - maxInlineWorkItems) 项待确认，点开查看全部")
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            if hasDirectRunActions {
                VStack(alignment: .leading, spacing: 8) {
                    Divider().overlay(LeverTheme.hairline)

                    LiquidGlassGroup(spacing: 7) {
                        HStack(spacing: 7) {
                            if dismissible && works.canEditWorks(deviceId) {
                                LiquidGlassCapsuleButton(title: "标为已处理", systemImage: "checkmark", size: .xs) {
                                    setRunDone(true)
                                }
                            }

                            if canRetryFailedRun {
                                LiquidGlassCapsuleButton(
                                    title: "重试",
                                    systemImage: "arrow.clockwise",
                                    size: .xs,
                                    isLoading: activeControl == .retry
                                ) {
                                    performControl(.retry)
                                }
                                .disabled(activeControl != nil)
                            }

                            if canControlActiveRun {
                                runControlButtons
                            }

                            if needsChatFallbackForWaiting, let ex = run.execution {
                                LiquidGlassCapsuleButton(title: "前往处理", systemImage: "arrow.up.right", size: .xs) {
                                    openExecutionChat(ex)
                                }
                            }

                            Spacer(minLength: 0)
                        }
                    }
                }
            }
        }
        .padding(14)
        .background(
            RoundedRectangle(cornerRadius: 15, style: .continuous)
                .fill(LeverTheme.surface)
                .overlay(
                    RoundedRectangle(cornerRadius: 15, style: .continuous)
                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                )
        )
        .contextMenu {
            Button(action: onOpen) {
                Label("查看运行详情", systemImage: "doc.text.magnifyingglass")
            }
            if works.canEditWorks(deviceId) {
                if dismissible {
                    Button {
                        setRunDone(true)
                    } label: {
                        Label("标为已处理", systemImage: "checkmark.circle")
                    }
                } else if reopenable {
                    Button {
                        setRunDone(false)
                    } label: {
                        Label("恢复待处理", systemImage: "arrow.uturn.backward")
                    }
                }
            }
            if canRetryFailedRun {
                Button {
                    performControl(.retry)
                } label: {
                    Label("重试运行", systemImage: "arrow.clockwise")
                }
            }
            if let ex = run.execution {
                Button {
                    openExecutionChat(ex)
                } label: {
                    Label("打开执行对话", systemImage: "bubble.left.and.bubble.right")
                }
            }
        }
        .task(id: "\(deviceId)|\(run.execution?.runId ?? "")|\(run.status)") {
            guard run.status == "waiting_user",
                  pendingReq == nil,
                  let rid = run.execution?.runId, !rid.isEmpty,
                  works.isOnline(deviceId) else { return }
            await works.loadRunRequests(deviceId: deviceId, runId: rid)
        }
    }

    @ViewBuilder
    private func inlinePendingRequestBox(_ req: ArchiveRecord) -> some View {
        let isQuestion = req.type == "question"
        let promptTitle: String = {
            if let title = req.title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
                return title
            }
            if let text = req.text?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty {
                return text
            }
            return isQuestion ? "Agent 正在等待你回答问题" : "Agent 正在等待你确认权限"
        }()
        let detailSnippet: String? = {
            guard let text = req.text?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !text.isEmpty, text != promptTitle else { return nil }
            return text
        }()

        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 6) {
                Image(systemName: isQuestion ? "questionmark.circle.fill" : "hand.raised.fill")
                    .font(.system(size: 12.5))
                    .foregroundStyle(LeverTheme.approvalAmber)
                    .padding(.top, 1.5)
                VStack(alignment: .leading, spacing: 2) {
                    Text(promptTitle)
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .lineLimit(2)
                    if let detailSnippet {
                        Text(detailSnippet)
                            .font(.system(size: 11.5, design: .monospaced))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(2)
                    }
                }
            }

            if isQuestion {
                HStack(spacing: 7) {
                    LiquidGlassProminentButton(title: "去回答", systemImage: "text.bubble", size: .xs) {
                        onOpen()
                    }
                    if let ex = run.execution {
                        LiquidGlassCapsuleButton(title: "打开对话", systemImage: "arrow.up.right", size: .xs) {
                            openExecutionChat(ex)
                        }
                    }
                    Spacer(minLength: 0)
                }
            } else if let opts = req.options, !opts.isEmpty {
                let hasAllowOption = opts.contains { $0.allow == true }
                VStack(alignment: .leading, spacing: 6) {
                    LiquidGlassGroup(spacing: 6) {
                        HStack(spacing: 6) {
                            ForEach(opts.prefix(3)) { opt in
                                if opt.allow == true {
                                    LiquidGlassProminentButton(
                                        title: opt.name,
                                        size: .xs,
                                        isLoading: isAnsweringRequest
                                    ) {
                                        submitRequest(req, answer: RequestAnswer(allow: true, optionId: opt.id, answers: nil), allowRun: false)
                                    }
                                    .disabled(isAnsweringRequest)
                                } else {
                                    LiquidGlassCapsuleButton(
                                        title: opt.name,
                                        size: .xs,
                                        isLoading: isAnsweringRequest
                                    ) {
                                        submitRequest(req, answer: RequestAnswer(allow: opt.allow ?? false, optionId: opt.id, answers: nil), allowRun: false)
                                    }
                                    .disabled(isAnsweringRequest)
                                }
                            }
                            if hasAllowOption && opts.count <= 2 {
                                LiquidGlassCapsuleButton(title: "本轮允许", size: .xs) {
                                    submitRequest(req, answer: nil, allowRun: true)
                                }
                                .disabled(isAnsweringRequest)
                            }
                            Spacer(minLength: 0)
                        }
                    }
                    if hasAllowOption && opts.count > 2 {
                        LiquidGlassCapsuleButton(title: "本轮全部允许", size: .xs) {
                            submitRequest(req, answer: nil, allowRun: true)
                        }
                        .disabled(isAnsweringRequest)
                    }
                }
            } else {
                LiquidGlassGroup(spacing: 6) {
                    HStack(spacing: 6) {
                        LiquidGlassProminentButton(
                            title: "允许一次",
                            size: .xs,
                            isLoading: isAnsweringRequest
                        ) {
                            submitRequest(req, answer: req.allowOnce ?? RequestAnswer(allow: true, optionId: nil, answers: nil), allowRun: false)
                        }
                        .disabled(isAnsweringRequest)

                        LiquidGlassCapsuleButton(title: "本轮允许", size: .xs) {
                            submitRequest(req, answer: nil, allowRun: true)
                        }
                        .disabled(isAnsweringRequest)

                        LiquidGlassCapsuleButton(title: "拒绝", size: .xs) {
                            submitRequest(req, answer: RequestAnswer(allow: false, optionId: nil, answers: nil), allowRun: false)
                        }
                        .disabled(isAnsweringRequest)

                        Spacer(minLength: 0)
                    }
                }
            }
        }
        .padding(10)
        .background(LeverTheme.approvalAmberSoft, in: RoundedRectangle(cornerRadius: 11, style: .continuous))
    }

    @ViewBuilder
    private var runControlButtons: some View {
        let busy = activeControl != nil || run.status == "cancelling"
        if run.status == "queued" {
            LiquidGlassCapsuleButton(
                title: "取消排队",
                systemImage: "xmark",
                size: .xs,
                isLoading: activeControl == .cancelQueued
            ) {
                performControl(.cancelQueued)
            }
            .disabled(busy)
        } else if run.status == "paused" {
            LiquidGlassProminentButton(
                title: "继续",
                systemImage: "play.fill",
                size: .xs,
                isLoading: activeControl == .resume
            ) {
                performControl(.resume)
            }
            .disabled(busy)

            LiquidGlassCapsuleButton(
                title: "停止",
                systemImage: "stop.fill",
                size: .xs,
                isLoading: activeControl == .stop
            ) {
                performControl(.stop)
            }
            .disabled(busy)
        } else {
            if run.canPause == true && (run.status == "running" || run.status == "waiting_user") {
                LiquidGlassCapsuleButton(
                    title: "暂停",
                    systemImage: "pause.fill",
                    size: .xs,
                    isLoading: activeControl == .pause
                ) {
                    performControl(.pause)
                }
                .disabled(busy)
            }
            LiquidGlassCapsuleButton(
                title: "停止",
                systemImage: "stop.fill",
                size: .xs,
                isLoading: activeControl == .stop
            ) {
                performControl(.stop)
            }
            .disabled(busy)
        }
    }

    private func setRunDone(_ done: Bool) {
        if done {
            Haptics.success()
        } else {
            Haptics.light()
        }
        withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
            works.setAutomationRunDone(deviceId, run, done: done)
        }
        if done {
            works.store.showBanner("已标为已处理", actionLabel: "撤销") {
                withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
                    works.setAutomationRunDone(deviceId, run, done: false)
                }
                works.store.showBanner("已恢复到需处理")
            }
        } else {
            works.store.showBanner("已恢复到需处理")
        }
    }

    private func submitRequest(_ req: ArchiveRecord, answer: RequestAnswer?, allowRun: Bool) {
        guard !isAnsweringRequest else { return }
        isAnsweringRequest = true
        Task {
            do {
                try await works.answerAutomationRequest(
                    deviceId: deviceId,
                    run: run,
                    request: req,
                    answer: answer,
                    allowRun: allowRun
                )
                works.store.showBanner(allowRun ? "本轮已允许自动审批" : (answer?.allow == false ? "已拒绝操作" : "已批准操作"))
            } catch {
                works.store.showBanner("审批失败：\(error.localizedDescription)")
            }
            isAnsweringRequest = false
        }
    }

    private func performControl(_ action: AutomationRunControlAction) {
        guard activeControl == nil else { return }
        activeControl = action
        Task {
            do {
                try await works.controlAutomationRun(deviceId: deviceId, run: run, action: action)
                let label: String = switch action {
                case .pause: "已请求暂停"
                case .resume: "已恢复运行"
                case .stop: "已请求停止"
                case .cancelQueued: "已取消排队"
                case .retry: "已重新发起运行"
                }
                works.store.showBanner(label)
            } catch {
                works.store.showBanner("操作失败：\(error.localizedDescription)")
            }
            activeControl = nil
        }
    }

    private func openExecutionChat(_ execution: TaskExecution) {
        works.store.pendingNavigationRoute = ChatRoute(
            deviceId: deviceId,
            agentId: execution.agentId,
            chatId: execution.chatId,
            isPrivate: false,
            initialTopicId: execution.topic == true ? execution.sessionId : nil
        )
    }
}

// MARK: - Plan Detail View (Desktop `AutomationSummaryStrip` + Runs/Config Dual Mode + Liquid Glass)

struct PlanDetailView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let planId: String
    let onOpenRun: (RunRoute) -> Void

    private enum PlanSubTab: String, Hashable {
        case runs = "运行记录"
        case config = "规则配置"
    }

    @Environment(\.dismiss) private var dismiss
    @State private var subTab: PlanSubTab = .runs
    @State private var scopeFilter: String = "all"
    @State private var configForm = AutomationFormModel()
    @State private var loadedConfigPlanVersion: String = ""
    @State private var pendingJumpSection: AutomationConfigSectionID? = nil
    @State private var savingConfig = false
    @State private var isRunningNow = false
    @State private var isFixingPermission = false
    @State private var confirmArchive = false
    @State private var dispatchingTask: BoardTask?
    @State private var error: String?

    private var plan: Automation? { works.plan(deviceId, planId) }
    private var allPlanRuns: [AutomationRun] { works.runsForPlan(deviceId, planId) }
    private var adminOnline: Bool { works.isAdmin(deviceId) && works.isOnline(deviceId) }
    private var eventTypes: [AutomationEventType] { works.automations[deviceId]?.eventTypes ?? [] }

    private var filteredRuns: [AutomationRun] {
        guard let plan, scopeFilter != "all", plan.effectiveTargets.count > 1 else { return allPlanRuns }
        return allPlanRuns.filter { run in
            if let tid = run.targetId { return tid == scopeFilter }
            if let target = plan.effectiveTargets.first(where: { $0.id == scopeFilter }) {
                return run.agentId == target.agentId
            }
            return false
        }
    }

    private var isConfigDirty: Bool {
        guard let plan else { return false }
        return configForm.buildInput(eventTypes: eventTypes) != plan.input
    }

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                if let plan {
                    VStack(alignment: .leading, spacing: 14) {
                        summaryHeroCard(plan, proxy: proxy)

                        alertsAndWebhookStack(plan)

                        LiquidGlassSegmentedBar(
                            items: [
                                SegmentedOptionItem(value: PlanSubTab.runs, title: "运行记录", badge: allPlanRuns.count),
                                SegmentedOptionItem(value: PlanSubTab.config, title: "规则配置"),
                            ],
                            selection: $subTab
                        )

                        if let error {
                            Text(error)
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.unreadRed)
                                .padding(.horizontal, 4)
                        }

                        switch subTab {
                        case .runs:
                            planRunsContent(plan)
                        case .config:
                            if adminOnline {
                                AutomationConfigSectionsView(works: works, form: configForm)
                            } else {
                                readOnlyConfigSummary(plan)
                            }
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .padding(.bottom, 36)
                } else {
                    VStack(spacing: 12) {
                        Image(systemName: "infinity")
                            .font(.system(size: 30, weight: .light))
                            .foregroundStyle(LeverTheme.inkTertiary)
                        Text("该自动化计划已归档或不存在")
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.top, 72)
                }
            }
            .scrollDismissesKeyboard(.interactively)
            .onChange(of: subTab) { _, nextTab in
                if nextTab == .config, let section = pendingJumpSection {
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.08) {
                        withAnimation(.easeInOut(duration: 0.25)) {
                            proxy.scrollTo(section, anchor: .top)
                        }
                        pendingJumpSection = nil
                    }
                }
            }
        }
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(
                title: plan?.name ?? "自动化计划",
                subtitle: plan.map { $0.enabled ? "已启用" : "已暂停" },
                onBack: { dismiss() }
            ) {
                if let plan, adminOnline {
                    HStack(spacing: 8) {
                        LiquidGlassIconButton(
                            systemImage: "play.fill",
                            accessibilityLabel: "立即运行",
                            size: 38,
                            iconSize: 13.5,
                            isLoading: isRunningNow
                        ) {
                            runPlan(plan, targetId: nil)
                        }

                        planOverflowMenu(plan)
                    }
                }
            }
        }
        .floatingBottomBar {
            if let plan, adminOnline {
                bottomBar(for: plan)
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .confirmationDialog("归档此自动化计划？", isPresented: $confirmArchive, titleVisibility: .visible) {
            if let plan {
                Button("归档计划", role: .destructive) {
                    Task {
                        do {
                            try await works.archivePlan(deviceId, plan)
                            works.store.showBanner("已归档「\(plan.name)」")
                            dismiss()
                        } catch {
                            self.error = error.localizedDescription
                        }
                    }
                }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("归档后不再定时或响应事件触发，已生成的历史运行与对话将保留。")
        }
        .sheet(item: $dispatchingTask) { task in
            DispatchSheet(works: works, task: task)
        }
        .task(id: "\(deviceId)|\(planId)") {
            syncConfigFormIfNeeded(force: true)
            await works.loadPlanHistory(deviceId, planId)
        }
        .onChange(of: plan) { _, _ in
            if !isConfigDirty {
                syncConfigFormIfNeeded(force: true)
            }
        }
    }

    private func syncConfigFormIfNeeded(force: Bool) {
        guard let plan else { return }
        let sig = "\(plan.id):\(plan.name):\(plan.enabled)"
        if force || loadedConfigPlanVersion != sig {
            configForm.load(deviceId: deviceId, plan: plan, works: works)
            loadedConfigPlanVersion = sig
        }
    }

    private func jumpToConfig(_ section: AutomationConfigSectionID, proxy: ScrollViewProxy) {
        Haptics.light()
        if subTab == .config {
            withAnimation(.easeInOut(duration: 0.25)) {
                proxy.scrollTo(section, anchor: .top)
            }
        } else {
            pendingJumpSection = section
            withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                subTab = .config
            }
        }
    }

    // MARK: - Summary Strip Card

    private func summaryHeroCard(_ plan: Automation, proxy: ScrollViewProxy) -> some View {
        let targets = plan.effectiveTargets
        let delivery = deliveryLabel(works.deliveryMode(of: plan))
        let notify = notifyLabel(works.notifyPolicy(of: plan))

        return WorkbenchCard {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .center, spacing: 10) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(plan.name)
                            .font(.system(size: 19, weight: .bold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Text(plan.prompt)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(2)
                    }
                    Spacer()
                    Toggle("", isOn: Binding(
                        get: { plan.enabled },
                        set: { on in
                            Task {
                                do {
                                    try await works.setPlanEnabled(deviceId, plan, on)
                                    error = nil
                                } catch {
                                    self.error = error.localizedDescription
                                }
                            }
                        }
                    ))
                    .labelsHidden()
                    .tint(LeverTheme.switchTint)
                    .disabled(!adminOnline)
                }

                // Tappable Summary Chips matching Desktop `AutomationSummaryStrip`
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 7) {
                        summaryChip(icon: triggerSymbol(plan.trigger), text: "\(scheduleSummary(plan.trigger)) · \(nextRunSummary(plan))") {
                            jumpToConfig(.trigger, proxy: proxy)
                        }

                        Button {
                            jumpToConfig(.targets, proxy: proxy)
                        } label: {
                            HStack(spacing: 6) {
                                AgentAvatarStack(
                                    store: works.store,
                                    deviceId: deviceId,
                                    agentIds: targets.map(\.agentId),
                                    size: 18
                                )
                                Text(targets.count > 1 ? "\(targets.count) 个范围" : (works.agentName(deviceId, targets.first?.agentId) ?? "未分配"))
                                    .font(.system(size: 12, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                            }
                            .padding(.horizontal, 10)
                            .frame(height: 29)
                            .background(LeverTheme.surfaceInset, in: Capsule())
                        }
                        .buttonStyle(.plain)

                        summaryChip(
                            icon: works.notifyPolicy(of: plan) == "silent" ? "bell.slash" : "tray.and.arrow.down",
                            text: "\(delivery) · \(notify)"
                        ) {
                            jumpToConfig(.output, proxy: proxy)
                        }
                    }
                }
            }
        }
    }

    private func summaryChip(icon: String, text: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Image(systemName: icon)
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkSecondary)
                Text(text)
                    .font(.system(size: 12, weight: .medium).monospacedDigit())
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .lineLimit(1)
            }
            .padding(.horizontal, 10)
            .frame(height: 29)
            .background(LeverTheme.surfaceInset, in: Capsule())
        }
        .buttonStyle(.plain)
    }

    // MARK: - Smart Alerts & Webhook Card

    @ViewBuilder
    private func alertsAndWebhookStack(_ plan: Automation) -> some View {
        if works.planHasAskPermission(deviceId, plan) {
            WorkbenchCard(padding: 12) {
                HStack(alignment: .center, spacing: 10) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.approvalAmber)

                    VStack(alignment: .leading, spacing: 2) {
                        Text("执行权限为「询问确认」")
                            .font(.system(size: 13.5, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Text("无人值守运行遇到操作时会暂停等待审批，建议切换为自动权限。")
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }

                    Spacer(minLength: 4)

                    if adminOnline {
                        LiquidGlassProminentButton(
                            title: "切为自动",
                            size: .xs,
                            isLoading: isFixingPermission
                        ) {
                            fixAskPermission(plan)
                        }
                    }
                }
            }
        }

        if let errText = plan.error ?? plan.sourceError, !errText.isEmpty {
            WorkbenchCard(padding: 12) {
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.circle.fill")
                        .foregroundStyle(LeverTheme.unreadRed)
                    Text(errText)
                        .font(.system(size: 12.5))
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
        }

        if plan.trigger.kind == "event", plan.trigger.source == nil,
           let eventUrl = plan.eventUrl, !eventUrl.isEmpty,
           let eventToken = plan.eventToken, !eventToken.isEmpty {
            WorkbenchCard(padding: 13) {
                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Label("Webhook 事件接入", systemImage: "link")
                            .font(.system(size: 13, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkSecondary)
                        Spacer()
                        if plan.pendingEvents > 0 {
                            WorkbenchStatusPill(text: "待消费 \(plan.pendingEvents)", tone: .attention)
                        }
                    }

                    Text("POST \(eventUrl)")
                        .font(.system(size: 12, design: .monospaced))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .lineLimit(2)
                        .textSelection(.enabled)
                        .padding(9)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 9, style: .continuous))

                    LiquidGlassGroup(spacing: 8) {
                        HStack(spacing: 8) {
                            LiquidGlassCapsuleButton(title: "复制 URL", systemImage: "doc.on.doc", size: .xs) {
                                copyText(eventUrl, toast: "已复制 Webhook URL")
                            }
                            LiquidGlassCapsuleButton(title: "复制 Token", systemImage: "key", size: .xs) {
                                copyText(eventToken, toast: "已复制 Bearer Token")
                            }
                            LiquidGlassCapsuleButton(title: "复制 cURL", systemImage: "terminal", size: .xs) {
                                let cmd = "curl -X POST \"\(eventUrl)\" -H \"Authorization: Bearer \(eventToken)\" -H \"Content-Type: application/json\" -d '{\"type\":\"example\"}'"
                                copyText(cmd, toast: "已复制 cURL 命令")
                            }
                        }
                    }
                }
            }
        }
    }

    // MARK: - Runs Tab Content

    @ViewBuilder
    private func planRunsContent(_ plan: Automation) -> some View {
        let targets = plan.effectiveTargets
        if targets.count > 1 {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 7) {
                    scopeFilterPill(id: "all", label: "全部 (\(allPlanRuns.count))", agentId: nil)
                    ForEach(targets) { t in
                        let name = works.agentName(deviceId, t.agentId) ?? "Agent"
                        scopeFilterPill(id: t.id, label: name, agentId: t.agentId)
                    }
                }
            }
        }

        if filteredRuns.isEmpty {
            WorkbenchCard {
                VStack(spacing: 10) {
                    Image(systemName: "sparkles")
                        .font(.system(size: 26, weight: .light))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Text("还没有运行记录")
                        .font(.system(size: 14.5, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                    if adminOnline {
                        LiquidGlassProminentButton(title: "立即试跑一次", systemImage: "play.fill", size: .xs, isLoading: isRunningNow) {
                            runPlan(plan, targetId: scopeFilter == "all" ? nil : scopeFilter)
                        }
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 14)
            }
        } else {
            let grouped = groupPlanRunsByDay(filteredRuns)
            ForEach(grouped, id: \.dayLabel) { group in
                VStack(alignment: .leading, spacing: 8) {
                    WorkbenchSectionHeader(title: group.dayLabel, subtitle: "\(group.runs.count) 次运行")

                    ForEach(group.runs) { run in
                        AutomationRunCardView(
                            works: works,
                            deviceId: deviceId,
                            run: run,
                            plan: plan,
                            showDevice: false,
                            onOpen: { onOpenRun(RunRoute(deviceId: deviceId, runId: run.id)) },
                            onDispatchWorkItem: { itemTask in dispatchingTask = itemTask }
                        )
                    }
                }
            }
        }
    }

    private func scopeFilterPill(id: String, label: String, agentId: String?) -> some View {
        let active = scopeFilter == id
        let rec = works.agentRecord(deviceId, agentId)
        return Button {
            Haptics.light()
            scopeFilter = id
        } label: {
            HStack(spacing: 6) {
                if let rec {
                    AgentAvatarView(
                        name: rec.title ?? "AG",
                        avatar: rec.avatar,
                        avatarSpec: rec.avatarSpec,
                        deviceId: deviceId,
                        store: works.store,
                        seed: rec.id,
                        size: 18
                    )
                }
                Text(label)
                    .font(.system(size: 12.5, weight: active ? .semibold : .medium))
            }
            .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
            .padding(.horizontal, 11)
            .frame(height: 30)
            .background(
                Capsule()
                    .fill(active ? LeverTheme.inkPrimary : LeverTheme.surface)
                    .overlay(Capsule().strokeBorder(active ? Color.clear : LeverTheme.hairline, lineWidth: 0.5))
            )
        }
        .buttonStyle(.plain)
    }

    private func readOnlyConfigSummary(_ plan: Automation) -> some View {
        WorkbenchCard {
            VStack(alignment: .leading, spacing: 10) {
                Text("当前设备未开启管理权限或处于离线状态，仅供查看配置。")
                    .font(.system(size: 12.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Divider().overlay(LeverTheme.hairline)
                Text("执行指令")
                    .font(.system(size: 12.5, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkSecondary)
                Text(plan.prompt)
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .textSelection(.enabled)
            }
        }
    }

    // MARK: - Bottom Bar & Overflow Menu

    @ViewBuilder
    private func bottomBar(for plan: Automation) -> some View {
        if subTab == .config {
            if isConfigDirty {
                LiquidGlassGroup(spacing: 10) {
                    HStack(spacing: 10) {
                        LiquidGlassCapsuleButton(title: "撤销", size: .md) {
                            configForm.load(deviceId: deviceId, plan: plan, works: works)
                        }
                        LiquidGlassProminentButton(
                            title: "保存规则更改",
                            systemImage: "checkmark",
                            size: .md,
                            isLoading: savingConfig,
                            fullWidth: true
                        ) {
                            saveInlineConfig(plan)
                        }
                        .disabled(!configForm.canSave(eventTypes: eventTypes) || savingConfig)
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .padding(.bottom, 10)
                }
            }
        } else {
            LiquidGlassGroup(spacing: 10) {
                HStack(spacing: 10) {
                    let targets = plan.effectiveTargets.filter { $0.enabled != false }
                    if targets.count > 1 {
                        Menu {
                            Button {
                                runPlan(plan, targetId: nil)
                            } label: {
                                Label("运行全部 \(targets.count) 个目标", systemImage: "play.fill")
                            }
                            Divider()
                            ForEach(targets) { t in
                                let name = works.agentName(deviceId, t.agentId) ?? t.agentId
                                Button("单跑：\(name)") {
                                    runPlan(plan, targetId: t.id)
                                }
                            }
                        } label: {
                            let menuLabel = HStack(spacing: 6) {
                                if isRunningNow {
                                    ProgressView().controlSize(.mini).tint(LeverTheme.canvas)
                                } else {
                                    Image(systemName: "play.fill").font(.system(size: 13.5, weight: .semibold))
                                }
                                Text("立即运行")
                                    .font(.system(size: 14.5, weight: .semibold))
                                Image(systemName: "chevron.up")
                                    .font(.system(size: 10.5, weight: .bold))
                            }
                            .foregroundStyle(LeverTheme.canvas)
                            .frame(maxWidth: .infinity)
                            .frame(height: 42)
                            .contentShape(Capsule())

                            if #available(iOS 26.0, *) {
                                menuLabel.glassEffect(.regular.tint(LeverTheme.inkPrimary).interactive(), in: Capsule())
                            } else {
                                menuLabel.background(LeverTheme.inkPrimary, in: Capsule())
                            }
                        }
                    } else {
                        LiquidGlassProminentButton(
                            title: "立即运行",
                            systemImage: "play.fill",
                            size: .md,
                            isLoading: isRunningNow,
                            fullWidth: true
                        ) {
                            runPlan(plan, targetId: nil)
                        }
                    }

                    LiquidGlassCapsuleButton(title: "规则配置", systemImage: "slider.horizontal.3", size: .md) {
                        withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                            subTab = .config
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
                .padding(.bottom, 10)
            }
        }
    }

    private func planOverflowMenu(_ plan: Automation) -> some View {
        let icon = Image(systemName: "ellipsis")
            .font(.system(size: 15, weight: .semibold))
            .foregroundStyle(LeverTheme.inkPrimary)
            .frame(width: 38, height: 38)
            .contentShape(Circle())

        return Menu {
            Button {
                withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                    subTab = (subTab == .runs) ? .config : .runs
                }
            } label: {
                Label(subTab == .runs ? "切换到规则配置" : "切换到运行记录", systemImage: "slider.horizontal.3")
            }

            Button {
                Task { try? await works.setPlanEnabled(deviceId, plan, !plan.enabled) }
            } label: {
                Label(plan.enabled ? "暂停计划" : "启用计划", systemImage: plan.enabled ? "pause.circle" : "play.circle")
            }

            Divider()

            Button(role: .destructive) {
                confirmArchive = true
            } label: {
                Label("归档自动化…", systemImage: "archivebox")
            }
        } label: {
            if #available(iOS 26.0, *) {
                icon.glassEffect(.regular.interactive(), in: Circle())
            } else {
                icon
                    .background(LeverTheme.surfaceInset, in: Circle())
                    .overlay(Circle().strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
            }
        }
        .accessibilityLabel("更多计划操作")
    }

    // MARK: - Actions

    private func runPlan(_ plan: Automation, targetId: String?) {
        guard !isRunningNow else { return }
        isRunningNow = true
        Task {
            do {
                try await works.runNow(deviceId, plan, target: targetId)
                error = nil
                works.store.showBanner("已触发运行")
                if subTab != .runs {
                    withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) { subTab = .runs }
                }
                await works.loadPlanHistory(deviceId, planId)
            } catch {
                self.error = error.localizedDescription
            }
            isRunningNow = false
        }
    }

    private func saveInlineConfig(_ plan: Automation) {
        let input = configForm.buildInput(eventTypes: eventTypes)
        savingConfig = true
        Task {
            do {
                let saved = try await works.savePlan(deviceId, id: plan.id, input)
                configForm.load(deviceId: deviceId, plan: saved, works: works)
                error = nil
                works.store.showBanner("已保存规则更改")
            } catch {
                self.error = error.localizedDescription
            }
            savingConfig = false
        }
    }

    private func fixAskPermission(_ plan: Automation) {
        isFixingPermission = true
        Task {
            do {
                let saved = try await works.switchPlanToAutoPermission(deviceId, plan)
                configForm.load(deviceId: deviceId, plan: saved, works: works)
                works.store.showBanner("已切换为自动执行权限")
            } catch {
                self.error = error.localizedDescription
            }
            isFixingPermission = false
        }
    }

    private func copyText(_ value: String, toast: String) {
        UIPasteboard.general.string = value
        works.store.showBanner(toast)
    }

    private func groupPlanRunsByDay(_ list: [AutomationRun]) -> [(dayLabel: String, runs: [AutomationRun])] {
        var groups: [(dayLabel: String, runs: [AutomationRun])] = []
        var idxMap: [String: Int] = [:]
        for run in list {
            let label = formatAutomationDayLabel(run.createdAt)
            if let idx = idxMap[label] {
                groups[idx].runs.append(run)
            } else {
                idxMap[label] = groups.count
                groups.append((label, [run]))
            }
        }
        return groups
    }
}

// MARK: - Run Detail Reader (`AutomationRunReader` Parity + Linked WorkItems + Follow-Up)

struct RunDetailView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let runId: String
    @Environment(\.dismiss) private var dismiss

    @State private var dispatchingTask: BoardTask?
    @State private var followUpText = ""
    @State private var isSendingFollowUp = false
    @State private var followUpError: String?
    @State private var isAnsweringRequest = false
    @State private var isLoadingRequest = false
    @State private var activeControl: AutomationRunControlAction?

    private var run: AutomationRun? {
        if let match = works.automations[deviceId]?.runs.first(where: { $0.id == runId }) {
            return match
        }
        for (_, hist) in works.planHistory {
            if let match = hist.first(where: { $0.id == runId }) { return match }
        }
        return nil
    }
    private var plan: Automation? {
        guard let run else { return nil }
        return works.plan(deviceId, run.automationId)
    }
    private var agentRec: ArchiveRecord? {
        guard let run else { return nil }
        return works.resolveRunAgentRecord(deviceId, run: run, plan: plan)
    }
    private var linkedWorkItems: [WorkItem] {
        guard let run else { return [] }
        return (run.workItemIds ?? []).compactMap { works.workItem(deviceId, $0) }
    }
    private var pendingReq: ArchiveRecord? {
        guard let run else { return nil }
        return works.pendingRequest(deviceId: deviceId, runId: run.execution?.runId)
    }

    var body: some View {
        ScrollView {
            if let run {
                let trimmedError = run.error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                let trimmedSummary = run.summary?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                VStack(alignment: .leading, spacing: 14) {
                    runHeroCard(run)

                    if let pendingReq, works.isOnline(deviceId) {
                        RequestActionCard(
                            request: pendingReq,
                            disabled: isAnsweringRequest,
                            sourceLabel: "来自自动化运行",
                            onSubmit: { ans, allowRun in
                                submitRequest(run: run, req: pendingReq, answer: ans, allowRun: allowRun)
                            },
                            onCancelTimeout: {
                                Task {
                                    await works.cancelAutomationRequestTimeout(deviceId: deviceId, run: run, requestId: pendingReq.id)
                                }
                            }
                        )
                    } else if run.status == "waiting_user", let ex = run.execution {
                        waitingFallbackCard(execution: ex)
                    }

                    if !trimmedError.isEmpty {
                        summaryCard(title: "执行异常", text: trimmedError, isError: true)
                    }

                    if !trimmedSummary.isEmpty && trimmedSummary != trimmedError {
                        summaryCard(title: "运行报告摘要", text: trimmedSummary, isError: false)
                    }

                    if !linkedWorkItems.isEmpty {
                        linkedWorkItemsCard(linkedWorkItems)
                    }

                    if let findings = run.reportItems, !findings.isEmpty {
                        findingsCard(findings)
                    }

                    if let prs = run.pullRequests, !prs.isEmpty {
                        pullRequestsCard(prs)
                    }

                    if let ex = run.execution, works.isOnline(deviceId) {
                        followUpCard(execution: ex)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
                .padding(.bottom, 36)
            } else {
                ProgressView()
                    .frame(maxWidth: .infinity)
                    .padding(.top, 72)
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(
                title: run?.name ?? "运行详情",
                subtitle: run.map { formatCompactRunTime($0.createdAt) },
                onBack: { dismiss() }
            ) {
                EmptyView()
            }
        }
        .floatingBottomBar {
            if let run {
                let editable = works.canEditWorks(deviceId)
                let dismissible = editable && works.isAutomationRunDismissible(deviceId, run)
                let reopenable = editable && works.canReopenAutomationRun(deviceId, run)
                if run.execution != nil || dismissible || reopenable {
                    LiquidGlassGroup(spacing: 10) {
                        HStack(spacing: 10) {
                            if let execution = run.execution {
                                LiquidGlassProminentButton(
                                    title: "打开执行对话",
                                    systemImage: "bubble.left.and.bubble.right.fill",
                                    size: .md,
                                    fullWidth: true
                                ) {
                                    openExecutionChat(execution)
                                }
                            }

                            if dismissible {
                                if run.execution == nil {
                                    LiquidGlassProminentButton(
                                        title: "标为已处理",
                                        systemImage: "checkmark",
                                        size: .md,
                                        fullWidth: true
                                    ) {
                                        setRunDone(run, done: true)
                                    }
                                } else {
                                    LiquidGlassCapsuleButton(title: "标为已处理", systemImage: "checkmark", size: .md) {
                                        setRunDone(run, done: true)
                                    }
                                }
                            } else if reopenable {
                                LiquidGlassCapsuleButton(
                                    title: "恢复待处理",
                                    systemImage: "arrow.uturn.backward",
                                    size: .md,
                                    fullWidth: run.execution == nil
                                ) {
                                    setRunDone(run, done: false)
                                }
                            }
                        }
                        .padding(.horizontal, 16)
                        .padding(.top, 8)
                        .padding(.bottom, 10)
                    }
                }
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .sheet(item: $dispatchingTask) { task in
            DispatchSheet(works: works, task: task)
        }
        .task(id: "\(deviceId)|\(runId)|\(run?.status ?? "")") {
            guard let run,
                  let rid = run.execution?.runId, !rid.isEmpty,
                  works.isOnline(deviceId),
                  ["waiting_user", "running", "starting"].contains(run.status) else { return }
            isLoadingRequest = pendingReq == nil
            await works.loadRunRequests(deviceId: deviceId, runId: rid, force: true)
            isLoadingRequest = false
        }
    }

    // MARK: - Cards

    private func runHeroCard(_ run: AutomationRun) -> some View {
        let silent = works.isSilentOutcome(run, plan: plan)
        let statusInfo = runStatusMeta(run.status, silent: silent)
        let handled = run.status == "failed" && works.isAutomationRunDone(deviceId, run)
        let canControl = run.execution != nil && works.isOnline(deviceId)
        let showControls = canControl && (
            ["queued", "starting", "running", "waiting_user", "cancelling", "paused", "failed", "interrupted"].contains(run.status)
        )

        return WorkbenchCard {
            VStack(alignment: .leading, spacing: 11) {
                HStack(spacing: 8) {
                    WorkbenchStatusPill(text: statusInfo.label, showDot: true, tone: statusInfo.tone)

                    if handled {
                        WorkbenchStatusPill(text: "已处理", systemImage: "checkmark", tone: .neutral)
                    }

                    WorkbenchStatusPill(text: runTriggerLabel(run.trigger), tone: .neutral)

                    if let dur = formatRunDuration(start: run.createdAt, end: run.finishedAt) {
                        Text(dur)
                            .font(.system(size: 12, weight: .medium).monospacedDigit())
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }

                    Spacer()
                }

                HStack(spacing: 10) {
                    if let rec = agentRec {
                        AgentAvatarView(
                            name: rec.title ?? "AG",
                            avatar: rec.avatar,
                            avatarSpec: rec.avatarSpec,
                            deviceId: deviceId,
                            store: works.store,
                            seed: rec.id,
                            size: 32
                        )
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        Text(agentRec?.title ?? run.name)
                            .font(.system(size: 15, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        if let scope = run.scopePath, !scope.isEmpty {
                            Text(scope)
                                .font(.system(size: 11.5, design: .monospaced))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        } else {
                            Text(run.createdAt.prefix(16).replacingOccurrences(of: "T", with: " "))
                                .font(.system(size: 12).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    Spacer()

                    if let changes = run.changeSummary, changes.files > 0 {
                        HStack(spacing: 5) {
                            Text("\(changes.files) 文件")
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Text("+\(changes.additions)")
                                .foregroundStyle(LeverTheme.runningEmerald)
                            Text("-\(changes.deletions)")
                                .foregroundStyle(LeverTheme.unreadRed)
                        }
                        .font(.system(size: 12, weight: .semibold).monospacedDigit())
                        .padding(.horizontal, 9)
                        .padding(.vertical, 5)
                        .background(LeverTheme.surfaceInset, in: Capsule())
                    }
                }

                if showControls {
                    Divider().overlay(LeverTheme.hairline)
                    detailRunControls(run)
                }
            }
        }
    }

    @ViewBuilder
    private func detailRunControls(_ run: AutomationRun) -> some View {
        let busy = activeControl != nil || run.status == "cancelling"
        LiquidGlassGroup(spacing: 8) {
            HStack(spacing: 8) {
                if run.status == "queued" {
                    LiquidGlassCapsuleButton(
                        title: "取消排队",
                        systemImage: "xmark",
                        size: .xs,
                        isLoading: activeControl == .cancelQueued
                    ) {
                        performControl(run, action: .cancelQueued)
                    }
                    .disabled(busy)
                } else if run.status == "paused" {
                    LiquidGlassProminentButton(
                        title: "继续运行",
                        systemImage: "play.fill",
                        size: .xs,
                        isLoading: activeControl == .resume
                    ) {
                        performControl(run, action: .resume)
                    }
                    .disabled(busy)
                    LiquidGlassCapsuleButton(
                        title: "停止",
                        systemImage: "stop.fill",
                        size: .xs,
                        isLoading: activeControl == .stop
                    ) {
                        performControl(run, action: .stop)
                    }
                    .disabled(busy)
                } else if run.status == "failed" || run.status == "interrupted" {
                    LiquidGlassCapsuleButton(
                        title: "重试运行",
                        systemImage: "arrow.clockwise",
                        size: .xs,
                        isLoading: activeControl == .retry
                    ) {
                        performControl(run, action: .retry)
                    }
                    .disabled(busy)
                } else {
                    if run.canPause == true && (run.status == "running" || run.status == "waiting_user") {
                        LiquidGlassCapsuleButton(
                            title: "暂停",
                            systemImage: "pause.fill",
                            size: .xs,
                            isLoading: activeControl == .pause
                        ) {
                            performControl(run, action: .pause)
                        }
                        .disabled(busy)
                    }
                    LiquidGlassCapsuleButton(
                        title: "停止运行",
                        systemImage: "stop.fill",
                        size: .xs,
                        isLoading: activeControl == .stop
                    ) {
                        performControl(run, action: .stop)
                    }
                    .disabled(busy)
                }
                Spacer(minLength: 0)
            }
        }
    }

    private func waitingFallbackCard(execution: TaskExecution) -> some View {
        WorkbenchCard(padding: 12) {
            HStack(spacing: 10) {
                if isLoadingRequest {
                    ProgressView()
                        .controlSize(.small)
                } else {
                    Image(systemName: "hand.raised.fill")
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.approvalAmber)
                }
                Text(isLoadingRequest ? "正在加载待确认内容…" : "Agent 正在等待确认，请前往对话查看详情。")
                    .font(.system(size: 13))
                    .foregroundStyle(LeverTheme.inkPrimary)
                Spacer(minLength: 4)
                LiquidGlassCapsuleButton(title: "前往处理", systemImage: "arrow.up.right", size: .xs) {
                    openExecutionChat(execution)
                }
            }
        }
    }

    private func summaryCard(title: String, text: String, isError: Bool) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            WorkbenchSectionHeader(title: title)
            WorkbenchCard {
                MarkdownContentView(
                    text: text,
                    foreground: isError ? LeverTheme.approvalAmber : LeverTheme.inkPrimary
                )
            }
        }
    }

    private func setRunDone(_ run: AutomationRun, done: Bool) {
        if done {
            Haptics.success()
        } else {
            Haptics.light()
        }
        withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
            works.setAutomationRunDone(deviceId, run, done: done)
        }
        if done {
            works.store.showBanner("已标为已处理", actionLabel: "撤销") {
                withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
                    works.setAutomationRunDone(deviceId, run, done: false)
                }
                works.store.showBanner("已恢复到需处理")
            }
        } else {
            works.store.showBanner("已恢复到需处理")
        }
    }

    private func submitRequest(run: AutomationRun, req: ArchiveRecord, answer: RequestAnswer?, allowRun: Bool) {
        guard !isAnsweringRequest else { return }
        isAnsweringRequest = true
        Task {
            do {
                try await works.answerAutomationRequest(
                    deviceId: deviceId,
                    run: run,
                    request: req,
                    answer: answer,
                    allowRun: allowRun
                )
                works.store.showBanner(
                    allowRun
                        ? "本轮已允许自动审批"
                        : (req.type == "question" ? (answer?.allow == false ? "已忽略问题" : "已提交回答") : (answer?.allow == false ? "已拒绝操作" : "已批准操作"))
                )
            } catch {
                works.store.showBanner("操作失败：\(error.localizedDescription)")
            }
            isAnsweringRequest = false
        }
    }

    private func performControl(_ run: AutomationRun, action: AutomationRunControlAction) {
        guard activeControl == nil else { return }
        activeControl = action
        Task {
            do {
                try await works.controlAutomationRun(deviceId: deviceId, run: run, action: action)
                let label: String = switch action {
                case .pause: "已请求暂停"
                case .resume: "已恢复运行"
                case .stop: "已请求停止"
                case .cancelQueued: "已取消排队"
                case .retry: "已重新发起运行"
                }
                works.store.showBanner(label)
            } catch {
                works.store.showBanner("操作失败：\(error.localizedDescription)")
            }
            activeControl = nil
        }
    }

    private func openExecutionChat(_ execution: TaskExecution) {
        works.store.pendingNavigationRoute = ChatRoute(
            deviceId: deviceId,
            agentId: execution.agentId,
            chatId: execution.chatId,
            isPrivate: false,
            initialTopicId: execution.topic == true ? execution.sessionId : nil
        )
    }

    private func linkedWorkItemsCard(_ items: [WorkItem]) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            WorkbenchSectionHeader(title: "关联工作项", count: items.count)
            WorkbenchCard(padding: 0) {
                VStack(spacing: 0) {
                    ForEach(Array(items.enumerated()), id: \.element.id) { idx, item in
                        let wf = works.workflow(deviceId, item.id)
                        let ex = works.execution(deviceId, item.id)
                        let isPending = !item.done && wf?.accepted != true && wf?.closed != true && wf?.queue == nil && ex == nil

                        VStack(alignment: .leading, spacing: 8) {
                            HStack(alignment: .top, spacing: 8) {
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(item.title)
                                        .font(.system(size: 14.5, weight: .semibold))
                                        .foregroundStyle(item.done || wf?.closed == true ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                                        .strikethrough(item.done)
                                    if let body = item.body, !body.isEmpty {
                                        Text(body)
                                            .font(.system(size: 12.5))
                                            .foregroundStyle(LeverTheme.inkSecondary)
                                            .lineLimit(2)
                                    }
                                }
                                Spacer(minLength: 4)
                                if !isPending {
                                    WorkbenchStatusPill(
                                        text: item.done ? "已完成" : (wf?.closed == true ? "已忽略" : (ex != nil || wf?.queue != nil ? "已派发" : "已在看板")),
                                        tone: item.done ? .running : .neutral
                                    )
                                }
                            }

                            if isPending && works.canEditWorks(deviceId) {
                                LiquidGlassGroup(spacing: 8) {
                                    HStack(spacing: 8) {
                                        LiquidGlassProminentButton(title: "采纳进看板", systemImage: "checkmark", size: .xs) {
                                            let bTask = BoardTask(deviceId: deviceId, taskId: item.id, record: "workItem", title: item.title, status: .unconfirmed)
                                            works.workflow(bTask, "accept")
                                            works.store.showBanner("已采纳进看板")
                                        }
                                        if works.isOnline(deviceId) {
                                            LiquidGlassCapsuleButton(title: "派发", systemImage: "paperplane", size: .xs) {
                                                dispatchingTask = BoardTask(
                                                    deviceId: deviceId,
                                                    taskId: item.id,
                                                    record: "workItem",
                                                    title: item.title,
                                                    status: .unconfirmed,
                                                    agentId: item.assigneeAgentId,
                                                    project: item.project ?? "",
                                                    priority: item.priority ?? "",
                                                    body: item.body ?? ""
                                                )
                                            }
                                        }
                                        LiquidGlassCapsuleButton(title: "忽略", size: .xs) {
                                            let bTask = BoardTask(deviceId: deviceId, taskId: item.id, record: "workItem", title: item.title, status: .unconfirmed)
                                            works.workflow(bTask, "close")
                                        }
                                    }
                                }
                            }
                        }
                        .padding(13)

                        if idx < items.count - 1 {
                            Divider().overlay(LeverTheme.hairline).padding(.leading, 13)
                        }
                    }
                }
            }
        }
    }

    private func findingsCard(_ findings: [String]) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            WorkbenchSectionHeader(title: "发现项", count: findings.count)
            WorkbenchCard(padding: 0) {
                VStack(spacing: 0) {
                    ForEach(Array(findings.enumerated()), id: \.offset) { idx, item in
                        VStack(alignment: .leading, spacing: 8) {
                            Text(item)
                                .font(.system(size: 14))
                                .foregroundStyle(LeverTheme.inkPrimary)
                                .textSelection(.enabled)

                            if works.canEditWorks(deviceId) {
                                LiquidGlassGroup(spacing: 8) {
                                    HStack(spacing: 8) {
                                        LiquidGlassCapsuleButton(title: "转为待办", systemImage: "plus.circle", size: .xs) {
                                            works.saveWorkItem(deviceId, id: nil, title: String(item.prefix(80)), body: item, project: "", priority: "", assignee: nil)
                                            works.store.showBanner("已转入工作看板")
                                        }
                                        if works.isOnline(deviceId) {
                                            LiquidGlassCapsuleButton(title: "直接派发", systemImage: "paperplane", size: .xs) {
                                                let created = works.createWorkItem(
                                                    deviceId,
                                                    title: String(item.prefix(80)),
                                                    body: item,
                                                    project: "",
                                                    priority: "",
                                                    assignee: agentRec?.id
                                                )
                                                dispatchingTask = BoardTask(
                                                    deviceId: deviceId,
                                                    taskId: created.id,
                                                    record: "workItem",
                                                    title: created.title,
                                                    status: .todo,
                                                    agentId: agentRec?.id,
                                                    body: item
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        .padding(13)

                        if idx < findings.count - 1 {
                            Divider().overlay(LeverTheme.hairline).padding(.leading, 13)
                        }
                    }
                }
            }
        }
    }

    private func pullRequestsCard(_ prs: [AutomationPullRequest]) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            WorkbenchSectionHeader(title: "Pull Requests", count: prs.count)
            WorkbenchCard(padding: 0) {
                VStack(spacing: 0) {
                    ForEach(Array(prs.enumerated()), id: \.offset) { idx, pr in
                        let url = URL(string: "https://github.com/\(pr.repository)/pull/\(pr.number)")
                        HStack(spacing: 10) {
                            Image(systemName: "arrow.triangle.pull")
                                .font(.system(size: 14, weight: .semibold))
                                .foregroundStyle(LeverTheme.runningEmerald)
                            VStack(alignment: .leading, spacing: 2) {
                                Text("\(pr.repository) #\(pr.number)")
                                    .font(.system(size: 14, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                if let label = pr.label, !label.isEmpty {
                                    Text(label)
                                        .font(.system(size: 12))
                                        .foregroundStyle(LeverTheme.inkSecondary)
                                }
                            }
                            Spacer()
                            if let url {
                                Link(destination: url) {
                                    Image(systemName: "arrow.up.right.circle.fill")
                                        .font(.system(size: 20))
                                        .foregroundStyle(LeverTheme.inkSecondary)
                                }
                            }
                        }
                        .padding(13)

                        if idx < prs.count - 1 {
                            Divider().overlay(LeverTheme.hairline).padding(.leading, 13)
                        }
                    }
                }
            }
        }
    }

    private func followUpCard(execution: TaskExecution) -> some View {
        WorkbenchCard(padding: 12) {
            VStack(alignment: .leading, spacing: 8) {
                Text("原地继续追问")
                    .font(.system(size: 12.5, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkSecondary)

                HStack(spacing: 8) {
                    TextField("针对本次运行继续追问或补充指令…", text: $followUpText, axis: .vertical)
                        .font(.system(size: 13.5))
                        .lineLimit(1...4)
                        .padding(.horizontal, 11)
                        .padding(.vertical, 8)
                        .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 12, style: .continuous))

                    LiquidGlassIconButton(
                        systemImage: "arrow.up",
                        accessibilityLabel: "发送追问",
                        size: 34,
                        activeTint: followUpText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : LeverTheme.inkPrimary,
                        isLoading: isSendingFollowUp
                    ) {
                        sendRunFollowUp(execution)
                    }
                    .disabled(followUpText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || isSendingFollowUp)
                }

                if let followUpError {
                    Text(followUpError)
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.unreadRed)
                }
            }
        }
    }

    private func sendRunFollowUp(_ execution: TaskExecution) {
        let text = followUpText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        isSendingFollowUp = true
        followUpError = nil
        Task {
            do {
                try await works.sendFollowUp(deviceId: deviceId, execution: execution, text: text)
                followUpText = ""
                works.store.showBanner("已发送追问")
            } catch {
                followUpError = error.localizedDescription
            }
            isSendingFollowUp = false
        }
    }
}

// MARK: - Formatting & Display Helpers

private let weekdayShortNames = ["日", "一", "二", "三", "四", "五", "六"]

func triggerSymbol(_ trigger: AutomationTrigger) -> String {
    if trigger.kind == "schedule" { return "clock" }
    return trigger.source == nil ? "link" : "bolt.horizontal"
}

func scheduleSummary(_ trigger: AutomationTrigger) -> String {
    guard trigger.kind == "schedule", let s = trigger.schedule else {
        if let src = trigger.source { return "事件 · \(src.contributionId)" }
        return "Webhook 事件"
    }
    if let minutes = s.intervalMinutes, minutes > 0 {
        return minutes % 60 == 0 ? "每 \(minutes / 60) 小时" : "每 \(minutes) 分钟"
    }
    let time = s.time ?? ""
    let tzSuffix = (s.timezone != nil && s.timezone != TimeZone.current.identifier) ? " (\(s.timezone!))" : ""
    if let date = s.date, !date.isEmpty { return "\(date) \(time)\(tzSuffix)" }
    if let day = s.dayOfMonth, day > 0 { return "每月 \(day) 日 \(time)\(tzSuffix)" }
    if let days = s.weekdays, !days.isEmpty {
        if Set(days) == [1, 2, 3, 4, 5] { return "工作日 \(time)\(tzSuffix)" }
        let ordered = [1, 2, 3, 4, 5, 6, 0].filter { days.contains($0) }.map { weekdayShortNames[$0] }
        return "每周\(ordered.joined(separator: "、")) \(time)\(tzSuffix)"
    }
    return "每天 \(time)\(tzSuffix)"
}

func nextRunSummary(_ plan: Automation) -> String {
    if !plan.enabled { return "已暂停" }
    if plan.sourceDisabled == true { return "插件已停用" }
    if plan.sourceError != nil { return "来源异常" }
    if plan.trigger.kind == "event" {
        return plan.pendingEvents > 0 ? "待处理 \(plan.pendingEvents) 条" : "监听中"
    }
    guard let nextAt = plan.nextAt, nextAt > 0 else { return "已结束" }
    let delta = Double(nextAt) - Date().timeIntervalSince1970
    if delta < 60 { return "即将运行" }
    let mins = Int(ceil(delta / 60))
    if mins < 60 { return "\(mins) 分钟后" }
    let hours = mins / 60
    if hours < 24 { return "\(hours) 小时后" }
    return "\(hours / 24) 天后"
}

func runStatusMeta(_ status: String, silent: Bool) -> (label: String, tone: StatusPillTone) {
    if silent && status == "completed" { return ("静默完成", .neutral) }
    switch status {
    case "completed": return ("已完成", .running)
    case "failed": return ("失败", .danger)
    case "running", "starting": return ("运行中", .running)
    case "queued": return ("排队中", .running)
    case "waiting_user": return ("待确认", .attention)
    case "skipped": return ("已跳过", .neutral)
    case "cancelled", "interrupted": return ("已停止", .neutral)
    default: return (status, .neutral)
    }
}

private func runTriggerLabel(_ trigger: String) -> String {
    switch trigger {
    case "schedule": "定时触发"
    case "event": "事件触发"
    case "manual": "手动运行"
    default: trigger
    }
}

private func deliveryLabel(_ mode: String) -> String {
    switch mode {
    case "audit": "审计汇报"
    case "propose": "提议工作项"
    case "curate": "整理工作"
    default: "直接交付"
    }
}

private func notifyLabel(_ policy: String) -> String {
    switch policy {
    case "actionable": "仅重要产物"
    case "silent": "静默守护"
    default: "始终进收件箱"
    }
}

@MainActor
private func cleanRunPreview(_ text: String) -> String {
    WorksDateFormatting.cleanPreview(text)
}

@MainActor
private func parseISODate(_ raw: String?) -> Date? {
    WorksDateFormatting.parseISO(raw)
}

@MainActor
private func formatRunDuration(start: String?, end: String?) -> String? {
    WorksDateFormatting.formatDuration(start: start, end: end)
}

@MainActor
private func formatCompactRunTime(_ iso: String) -> String {
    WorksDateFormatting.formatCompactRunTime(iso)
}

@MainActor
private func formatAutomationDayLabel(_ iso: String) -> String {
    WorksDateFormatting.formatDayLabel(iso)
}
