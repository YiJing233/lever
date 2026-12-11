import SwiftUI

/// The phone controls an already-configured host; it does not configure a local provider.
struct MobileGettingStartedView: View {
    var onStart: () -> Void = {}
    @Environment(\.dismiss) private var dismiss
    @AppStorage("lever.mobile.onboarding.v1.finished") private var finished = false
    @AppStorage("lever.mobile.onboarding.v1.pending") private var pending = false
    @AppStorage("lever.mobile.onboarding.v1.firstTaskPhase") private var firstTaskPhase = 0
    @State private var step = 0

    private let titles = ["连接你的工作电脑", "选择一个智能体", "发送第一个任务"]
    private let details = [
        "AI 运行环境在工作电脑上。请先在电脑端连接并登录 Codex 等运行环境，再将需要的智能体开放给手机。",
        "在「对话」中选择一个已开放的智能体。工作目录和执行权限由电脑端的配置与当前授权决定。",
        "描述你想完成的事情，检查后手动发送。任务可能需要你的确认；在话题中查看进度与结果。",
    ]
    private let symbols = ["desktopcomputer", "person.crop.square", "paperplane"]

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 20) {
                Text("\(step + 1) / \(titles.count)")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                Image(systemName: symbols[step])
                    .font(.system(size: 30, weight: .medium))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .accessibilityHidden(true)
                Text(titles[step])
                    .font(.system(size: 24, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                Text(details[step])
                    .font(.system(size: 15))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 16)
                if step == titles.count - 1 {
                    Text("例如：请介绍一下你能帮我做什么，不要修改文件。")
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(14)
                        .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 12))
                    Text("示例不会自动发送；请在输入框中自行编辑和确认。")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                HStack {
                    if step > 0 {
                        Button("上一步") { step -= 1 }
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }
                    Spacer()
                    Button(step == titles.count - 1 ? "去选择智能体" : "继续") {
                        if step < titles.count - 1 {
                            step += 1
                        } else {
                            firstTaskPhase = 1
                            finished = true
                            pending = false
                            dismiss()
                            onStart()
                        }
                    }
                    .font(.system(size: 15, weight: .semibold))
                    .padding(.horizontal, 18)
                    .padding(.vertical, 10)
                    .background(LeverTheme.inkPrimary, in: Capsule())
                    .foregroundStyle(LeverTheme.surface)
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(LeverTheme.canvas)
            .navigationTitle("开始使用 Lever")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("跳过") {
                        firstTaskPhase = 0
                        finished = true
                        pending = false
                        dismiss()
                    }
                }
            }
        }
        .interactiveDismissDisabled()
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
