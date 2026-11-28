import SwiftUI
import UIKit

struct SwipeActionItem: Identifiable {
    let id: String
    let title: String
    let systemImage: String
    let background: Color
    let foreground: Color
    let labelColor: Color
    let action: () -> Void

    init(
        id: String,
        title: String,
        systemImage: String,
        background: Color,
        foreground: Color,
        labelColor: Color = LeverTheme.inkSecondary,
        action: @escaping () -> Void
    ) {
        self.id = id
        self.title = title
        self.systemImage = systemImage
        self.background = background
        self.foreground = foreground
        self.labelColor = labelColor
        self.action = action
    }
}

/// Telegram-inspired bidirectional swipe row for FeedView's `ScrollView + LazyVStack`:
/// - Right swipe reveals leading circular actions (Read, Pin)
/// - Left swipe reveals trailing circular actions (Clear Completed, Fold/Unfold Topics)
/// - Uses a horizontal-intent UIKit `UIPanGestureRecognizer` scoped to the row bounds so
///   vertical scrolling, pull-to-refresh, taps, and `.contextMenu` long-press remain 120fps native.
struct SwipeableAgentRow<Content: View>: View {
    let rowId: String
    @Binding var openRowId: String?
    let leadingActions: [SwipeActionItem]
    let trailingActions: [SwipeActionItem]
    @ViewBuilder let content: () -> Content

    @State private var offset: CGFloat = 0
    @State private var dragStartOffset: CGFloat = 0
    @State private var isDragging = false
    @State private var crossedThreshold = false

    private let actionSlotWidth: CGFloat = 68
    private let horizontalPadding: CGFloat = 10

    private var leadingRevealWidth: CGFloat {
        guard !leadingActions.isEmpty else { return 0 }
        return CGFloat(leadingActions.count) * actionSlotWidth + horizontalPadding * 2
    }

    private var trailingRevealWidth: CGFloat {
        guard !trailingActions.isEmpty else { return 0 }
        return CGFloat(trailingActions.count) * actionSlotWidth + horizontalPadding * 2
    }

    private var isOpen: Bool {
        abs(offset) > 1
    }

    private var leadingProgress: CGFloat {
        guard leadingRevealWidth > 0, offset > 0 else { return 0 }
        return min(1, offset / leadingRevealWidth)
    }

    private var trailingProgress: CGFloat {
        guard trailingRevealWidth > 0, offset < 0 else { return 0 }
        return min(1, -offset / trailingRevealWidth)
    }

    private var exposedCornerRadius: CGFloat {
        let p = max(leadingProgress, trailingProgress)
        return min(14, p * 14)
    }

    var body: some View {
        content()
            .clipShape(
                UnevenRoundedRectangle(
                    topLeadingRadius: offset > 0 ? exposedCornerRadius : 0,
                    bottomLeadingRadius: offset > 0 ? exposedCornerRadius : 0,
                    bottomTrailingRadius: offset < 0 ? exposedCornerRadius : 0,
                    topTrailingRadius: offset < 0 ? exposedCornerRadius : 0,
                    style: .continuous
                )
            )
            .offset(x: offset)
            .overlay {
                if isOpen && !isDragging {
                    Color.clear
                        .contentShape(Rectangle())
                        .offset(x: offset)
                        .onTapGesture {
                            close()
                        }
                }
            }
            .background {
                ZStack {
                    LeverTheme.canvas
                    if offset > 0.5 && !leadingActions.isEmpty {
                        HStack(spacing: 0) {
                            HStack(spacing: 4) {
                                ForEach(leadingActions) { item in
                                    circularActionButton(item, progress: leadingProgress)
                                }
                            }
                            .padding(.horizontal, horizontalPadding)
                            Spacer(minLength: 0)
                        }
                    } else if offset < -0.5 && !trailingActions.isEmpty {
                        HStack(spacing: 0) {
                            Spacer(minLength: 0)
                            HStack(spacing: 4) {
                                ForEach(trailingActions) { item in
                                    circularActionButton(item, progress: trailingProgress)
                                }
                            }
                            .padding(.horizontal, horizontalPadding)
                        }
                    }
                }
            }
            .background(
                RowHorizontalPanInstaller(
                    canSwipeRight: leadingRevealWidth > 0 || offset < -1,
                    canSwipeLeft: trailingRevealWidth > 0 || offset > 1,
                    onBegin: handlePanBegan,
                    onChange: handlePanChanged,
                    onEnd: handlePanEnded
                )
            )
            .clipped()
        .onChange(of: openRowId) { _, newValue in
            if newValue != rowId && abs(offset) > 0.5 && !isDragging {
                withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                    offset = 0
                }
            }
        }
        .onChange(of: leadingActions.count) { _, _ in
            if offset > leadingRevealWidth && !isDragging {
                withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
                    offset = leadingRevealWidth
                    if offset == 0 && openRowId == rowId { openRowId = nil }
                }
            }
        }
        .onChange(of: trailingActions.count) { _, _ in
            if -offset > trailingRevealWidth && !isDragging {
                withAnimation(.spring(response: 0.26, dampingFraction: 0.88)) {
                    offset = -trailingRevealWidth
                    if offset == 0 && openRowId == rowId { openRowId = nil }
                }
            }
        }
    }

    private func circularActionButton(_ item: SwipeActionItem, progress: CGFloat) -> some View {
        let scale = 0.72 + 0.28 * progress
        let opacity = min(1, Double(progress) * 1.35)
        return Button {
            Haptics.light()
            close()
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.08) {
                item.action()
            }
        } label: {
            VStack(spacing: 5) {
                Image(systemName: item.systemImage)
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(item.foreground)
                    .frame(width: 46, height: 46)
                    .background(item.background, in: Circle())
                    .overlay(
                        Circle()
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )

                Text(item.title)
                    .font(.system(size: 11, weight: .medium))
                    .foregroundStyle(item.labelColor)
                    .lineLimit(1)
            }
            .frame(width: actionSlotWidth - 4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .scaleEffect(scale)
        .opacity(opacity)
        .accessibilityLabel(item.title)
    }

    private func handlePanBegan() {
        isDragging = true
        dragStartOffset = offset
        crossedThreshold = abs(offset) > 1
        if openRowId != rowId {
            openRowId = rowId
        }
    }

    private func handlePanChanged(_ translationX: CGFloat) {
        let raw = dragStartOffset + translationX
        let clamped: CGFloat
        if raw > 0 {
            if leadingRevealWidth <= 0 {
                clamped = rubberBand(raw, limit: 24)
            } else if raw > leadingRevealWidth {
                clamped = leadingRevealWidth + rubberBand(raw - leadingRevealWidth, limit: 42)
            } else {
                clamped = raw
            }
        } else if raw < 0 {
            if trailingRevealWidth <= 0 {
                clamped = -rubberBand(-raw, limit: 24)
            } else if -raw > trailingRevealWidth {
                clamped = -(trailingRevealWidth + rubberBand(-raw - trailingRevealWidth, limit: 42))
            } else {
                clamped = raw
            }
        } else {
            clamped = 0
        }

        let openThreshold: CGFloat = raw > 0
            ? max(36, leadingRevealWidth * 0.45)
            : max(36, trailingRevealWidth * 0.45)
        let nowCrossed = abs(clamped) >= openThreshold && ((raw > 0 && leadingRevealWidth > 0) || (raw < 0 && trailingRevealWidth > 0))
        if nowCrossed != crossedThreshold {
            crossedThreshold = nowCrossed
            if nowCrossed {
                Haptics.light()
            }
        }

        var tx = Transaction()
        tx.disablesAnimations = true
        withTransaction(tx) {
            offset = clamped
        }
    }

    private func handlePanEnded(_ translationX: CGFloat, _ velocityX: CGFloat) {
        isDragging = false
        let current = offset
        let target: CGFloat

        if current > 0 && leadingRevealWidth > 0 {
            if velocityX > 360 {
                target = leadingRevealWidth
            } else if velocityX < -360 {
                target = 0
            } else {
                target = current >= leadingRevealWidth * 0.45 ? leadingRevealWidth : 0
            }
        } else if current < 0 && trailingRevealWidth > 0 {
            if velocityX < -360 {
                target = -trailingRevealWidth
            } else if velocityX > 360 {
                target = 0
            } else {
                target = -current >= trailingRevealWidth * 0.45 ? -trailingRevealWidth : 0
            }
        } else {
            target = 0
        }

        withAnimation(.spring(response: 0.28, dampingFraction: 0.84)) {
            offset = target
        }
        if target == 0 {
            if openRowId == rowId { openRowId = nil }
        } else {
            openRowId = rowId
        }
    }

    private func close() {
        withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
            offset = 0
        }
        if openRowId == rowId {
            openRowId = nil
        }
    }

    private func rubberBand(_ excess: CGFloat, limit: CGFloat) -> CGFloat {
        guard excess > 0, limit > 0 else { return 0 }
        return (1.0 - (1.0 / ((excess * 0.55 / limit) + 1.0))) * limit
    }
}

// MARK: - Scoped Horizontal-Only UIPanGestureRecognizer (Zero ScrollView Conflict)

private struct RowHorizontalPanInstaller: UIViewRepresentable {
    let canSwipeRight: Bool
    let canSwipeLeft: Bool
    let onBegin: () -> Void
    let onChange: (CGFloat) -> Void
    let onEnd: (CGFloat, CGFloat) -> Void

    func makeUIView(context: Context) -> RowHorizontalPanAnchorView {
        let view = RowHorizontalPanAnchorView()
        apply(to: view)
        return view
    }

    func updateUIView(_ uiView: RowHorizontalPanAnchorView, context: Context) {
        apply(to: uiView)
        uiView.installIfNeeded()
    }

    static func dismantleUIView(_ uiView: RowHorizontalPanAnchorView, coordinator: ()) {
        uiView.uninstall()
    }

    private func apply(to view: RowHorizontalPanAnchorView) {
        view.canSwipeRight = canSwipeRight
        view.canSwipeLeft = canSwipeLeft
        view.onBegin = onBegin
        view.onChange = onChange
        view.onEnd = onEnd
    }
}

private final class RowHorizontalPanAnchorView: UIView, UIGestureRecognizerDelegate {
    var canSwipeRight = false
    var canSwipeLeft = false
    var onBegin: () -> Void = {}
    var onChange: (CGFloat) -> Void = { _ in }
    var onEnd: (CGFloat, CGFloat) -> Void = { _, _ in }

    private weak var hostView: UIView?
    private weak var enclosingScrollView: UIScrollView?
    private var didBegin = false
    private var isTrackingTouch = false

    private lazy var pan: UIPanGestureRecognizer = {
        let g = UIPanGestureRecognizer(target: self, action: #selector(handlePan(_:)))
        g.delegate = self
        g.maximumNumberOfTouches = 1
        g.cancelsTouchesInView = true
        g.delaysTouchesBegan = false
        g.delaysTouchesEnded = false
        return g
    }()

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        isUserInteractionEnabled = false
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window == nil {
            uninstall()
        } else {
            installIfNeeded()
        }
    }

    deinit {
        uninstall()
    }

    func installIfNeeded() {
        guard window != nil else { return }
        let scroll = findEnclosingScrollView()
        guard let target = scroll ?? superview else { return }
        if hostView === target { return }
        uninstall()
        target.addGestureRecognizer(pan)
        hostView = target
        enclosingScrollView = scroll
    }

    func uninstall() {
        hostView?.removeGestureRecognizer(pan)
        hostView = nil
        enclosingScrollView = nil
    }

    private func findEnclosingScrollView() -> UIScrollView? {
        var cur = superview
        while let v = cur {
            if let sv = v as? UIScrollView {
                return sv
            }
            cur = v.superview
        }
        return nil
    }

    @objc private func handlePan(_ recognizer: UIPanGestureRecognizer) {
        guard let host = hostView else { return }
        switch recognizer.state {
        case .began:
            didBegin = true
            onBegin()
            onChange(recognizer.translation(in: host).x)
        case .changed:
            guard didBegin else { return }
            onChange(recognizer.translation(in: host).x)
        case .ended, .cancelled, .failed:
            isTrackingTouch = false
            guard didBegin else { return }
            didBegin = false
            onEnd(recognizer.translation(in: host).x, recognizer.velocity(in: host).x)
        default:
            break
        }
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        guard gestureRecognizer === pan, window != nil, !isHidden, bounds.width > 0, bounds.height > 0 else {
            isTrackingTouch = false
            return false
        }
        let point = touch.location(in: self)
        guard bounds.contains(point) else {
            isTrackingTouch = false
            return false
        }
        if let sv = enclosingScrollView, sv.isDecelerating {
            isTrackingTouch = false
            return false
        }
        let allowed = canSwipeLeft || canSwipeRight
        isTrackingTouch = allowed
        return allowed
    }

    override func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        guard gestureRecognizer === pan, let host = hostView else { return true }
        let vel = pan.velocity(in: host)
        let trans = pan.translation(in: host)
        let dx = abs(vel.x) > 1 ? vel.x : trans.x
        let dy = abs(vel.y) > 1 ? vel.y : trans.y
        guard abs(dx) > abs(dy) * 1.25 else {
            isTrackingTouch = false
            return false
        }
        if dx > 0 && !canSwipeRight {
            isTrackingTouch = false
            return false
        }
        if dx < 0 && !canSwipeLeft {
            isTrackingTouch = false
            return false
        }
        if let sv = enclosingScrollView, sv.isDecelerating {
            isTrackingTouch = false
            return false
        }
        return true
    }

    func gestureRecognizer(
        _ gestureRecognizer: UIGestureRecognizer,
        shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer
    ) -> Bool {
        guard gestureRecognizer === pan, isTrackingTouch else { return false }
        if let sv = enclosingScrollView, otherGestureRecognizer === sv.panGestureRecognizer {
            return !sv.isDecelerating
        }
        return false
    }
}
