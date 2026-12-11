import SwiftUI
import UIKit

/// A starting point based on the devices and agents this phone can actually see.
struct MobileGettingStartedView: View {
    @Bindable var store: LeverStore
    var onStart: () -> Void = {}
    @Environment(\.dismiss) private var dismiss
    @AppStorage("lever.mobile.onboarding.v1.finished") private var finished = false
    @AppStorage("lever.mobile.onboarding.v1.pending") private var pending = false
    @AppStorage("lever.mobile.onboarding.v1.firstTaskPhase") private var firstTaskPhase = 0
    @State private var copiedExample = false

    private let example = "请介绍一下你能帮我做什么，不要修改文件。"

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 24) {
                    introduction
                    connectionCard
                    agentsSection
                    exampleCard
                    Button { finish() } label: {
                        Text("去对话列表")
                            .font(.headline)
                            .frame(maxWidth: .infinity, minHeight: 48)
                            .background(LeverTheme.inkPrimary, in: RoundedRectangle(cornerRadius: 12))
                            .foregroundStyle(LeverTheme.surface)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    Text("随时可以在「设置 → 新手引导」再次打开。")
                        .font(.footnote)
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .frame(maxWidth: .infinity, alignment: .center)
                }
                .padding(20)
                .frame(maxWidth: 600, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            .background(LeverTheme.canvas)
            .navigationTitle("开始使用 Lever")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("稍后再说") { dismissGuide() }
                }
            }
        }
        .interactiveDismissDisabled()
    }

    private var introduction: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("让智能体帮你完成第一件事")
                .font(.title2.weight(.semibold))
                .foregroundStyle(LeverTheme.inkPrimary)
            Text("手机连接电脑上的 Lever；AI 运行环境、工作目录和权限由电脑端配置。")
                .font(.subheadline)
                .foregroundStyle(LeverTheme.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var connectionCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            Label("工作电脑", systemImage: "desktopcomputer")
                .font(.headline)
                .foregroundStyle(LeverTheme.inkPrimary)
            if store.hostDevices.isEmpty {
                Text(store.isSyncing ? "正在同步电脑状态…" : "暂未获取到电脑状态")
                    .font(.subheadline)
                    .foregroundStyle(LeverTheme.inkSecondary)
            } else {
                ForEach(store.hostDevices) { host in
                    HStack(spacing: 8) {
                        Circle()
                            .fill(host.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                            .frame(width: 8, height: 8)
                            .accessibilityHidden(true)
                        Text(host.name)
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer(minLength: 8)
                        Text(host.online ? "在线" : "离线")
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .font(.subheadline)
                    .accessibilityElement(children: .combine)
                }
            }
            Text("保持电脑和网络在线，手机才能连接并执行任务。")
                .font(.footnote)
                .foregroundStyle(LeverTheme.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(16)
        .background(LeverTheme.surface, in: RoundedRectangle(cornerRadius: 16))
    }

    private var agentsSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline) {
                Text("选择一个智能体")
                    .font(.headline)
                    .foregroundStyle(LeverTheme.inkPrimary)
                Spacer()
                Button(store.isSyncing ? "刷新中…" : "刷新") {
                    Task { await store.refreshAll(silent: false, forceReconnect: true) }
                }
                .font(.subheadline)
                .frame(minHeight: 44)
                .disabled(store.isSyncing)
            }
            if store.cachedFeedRows.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text(store.isSyncing ? "正在同步智能体…" : "暂时没有可显示的智能体")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Text("请检查电脑是否在线。在电脑端「设置 → 运行时」连接 AI，创建智能体后，在「设置 → 远程与设备」将其开放给手机，然后点刷新。")
                        .font(.footnote)
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(16)
                .background(LeverTheme.surface, in: RoundedRectangle(cornerRadius: 16))
            } else {
                Text("选择一个智能体，直接进入对话。")
                    .font(.subheadline)
                    .foregroundStyle(LeverTheme.inkSecondary)
                VStack(spacing: 0) {
                    ForEach(store.cachedFeedRows) { row in
                        Button { openAgent(row) } label: {
                            HStack(spacing: 12) {
                                Image(systemName: "person.crop.square")
                                    .font(.title3)
                                    .frame(width: 40, height: 40)
                                    .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 10))
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(row.name)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                    Text("\(row.device.name) · \(row.device.online ? "在线" : "离线")")
                                        .font(.footnote)
                                        .foregroundStyle(LeverTheme.inkSecondary)
                                }
                                Spacer(minLength: 8)
                                Image(systemName: "chevron.right")
                                    .font(.footnote.weight(.semibold))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .accessibilityHidden(true)
                            }
                            .padding(14)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityHint("打开对话")
                        if row.id != store.cachedFeedRows.last?.id {
                            Divider().padding(.leading, 66)
                        }
                    }
                }
                .background(LeverTheme.surface, in: RoundedRectangle(cornerRadius: 16))
            }
        }
    }

    private var exampleCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label("不知道说什么？", systemImage: "text.bubble")
                .font(.headline)
                .foregroundStyle(LeverTheme.inkPrimary)
            Text(example)
                .font(.subheadline)
                .foregroundStyle(LeverTheme.inkPrimary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 10))
                .textSelection(.enabled)
            Button(copiedExample ? "已复制示例" : "复制示例") {
                UIPasteboard.general.string = example
                copiedExample = true
            }
            .font(.subheadline.weight(.medium))
            .frame(minHeight: 44)
            Text("打开对话后粘贴或自己输入；检查目录和权限，再由你发送。")
                .font(.footnote)
                .foregroundStyle(LeverTheme.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(16)
        .background(LeverTheme.surface, in: RoundedRectangle(cornerRadius: 16))
    }

    private func dismissGuide() {
        finished = true
        pending = false
        dismiss()
    }

    private func finish() {
        firstTaskPhase = 1
        finished = true
        pending = false
        dismiss()
        onStart()
    }

    private func openAgent(_ row: AgentFeedRow) {
        let allTopics = store.shouldDefaultToAllTopics(deviceId: row.device.id, agentId: row.agentId)
        let route = ChatRoute(
            deviceId: row.device.id,
            agentId: row.agentId,
            chatId: allTopics ? nil : row.latestChat?.id,
            isPrivate: allTopics ? false : row.isPrivate,
            initialTopicId: nil,
            scope: allTopics ? .allTopics : nil
        )
        finish()
        store.pendingNavigationRoute = route
    }
}

struct MobileFirstTaskHint: View {
    enum Location: Equatable { case feed, chat }
    let location: Location
    @AppStorage("lever.mobile.onboarding.v1.firstTaskPhase") private var phase = 0

    var body: some View {
        if phase > 0 && (location == .chat || phase == 1) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: "lightbulb")
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .accessibilityHidden(true)
                Text(message)
                    .font(.system(size: 13))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button("关闭") { phase = 0 }
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .accessibilityLabel("关闭新手任务提示")
            }
            .padding(12)
            .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 12))
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .accessibilityElement(children: .contain)
        }
    }

    private var message: String {
        if location == .feed { return "选择一个智能体，开始你的第一个任务。" }
        if phase == 1 { return "在下方输入任务，检查工作目录和权限后发送。" }
        return "任务已提交。请在对应话题中查看进度、确认请求和结果。"
    }
}
