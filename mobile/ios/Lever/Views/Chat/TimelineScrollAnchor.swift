import SwiftUI

/// Keeps a chat or topic timeline anchored at the bottom until the user scrolls away,
/// preserves reading position when older turns prepend at the top, and avoids fighting
/// user gestures or re-evaluating views during 120Hz scroll frames.
struct TimelineScrollAnchor: ViewModifier {
    let firstID: String?
    var latestToken: String? = nil
    let followRequest: Int

    @State private var position = ScrollPosition(edge: .bottom)
    @State private var following = true
    @State private var farFromBottom = false
    @State private var unseen = false
    @State private var tracker = ScrollTracker()

    private struct Metrics: Equatable {
        let scrollY: CGFloat
        let contentHeight: CGFloat
        let viewportHeight: CGFloat

        init(_ geometry: ScrollGeometry) {
            scrollY = geometry.contentOffset.y + geometry.contentInsets.top
            contentHeight = geometry.contentSize.height
            viewportHeight = geometry.containerSize.height
        }

        var maxScrollY: CGFloat { max(0, contentHeight - viewportHeight) }
        var distanceFromBottom: CGFloat { max(0, maxScrollY - scrollY) }
        var isNearBottom: Bool { distanceFromBottom <= 32 }
        var isFarFromBottom: Bool { distanceFromBottom > 240 }
    }

    @MainActor
    private final class ScrollTracker {
        var scrolling = false
        var followTask: Task<Void, Never>?
        var lastMetrics: Metrics?
        var lastFirstID: String?
        var lastFollowRequest: Int?
        var prependBottomDistance: CGFloat?
        var prependDeadline: ContinuousClock.Instant?
    }

    func body(content: Content) -> some View {
        content
            .scrollPosition($position)
            .onScrollPhaseChange { _, phase, context in
                let isActivePhase = phase == .interacting || phase == .decelerating || phase == .tracking
                let wasScrolling = tracker.scrolling
                tracker.scrolling = isActivePhase
                let m = Metrics(context.geometry)
                tracker.lastMetrics = m

                if isActivePhase {
                    tracker.prependBottomDistance = nil
                    tracker.prependDeadline = nil
                    tracker.followTask?.cancel()
                    tracker.followTask = nil
                    if !m.isNearBottom && following {
                        following = false
                    }
                } else if wasScrolling {
                    let atBottom = m.distanceFromBottom <= 24
                    if following != atBottom { following = atBottom }
                    if atBottom && unseen { unseen = false }
                }
                if farFromBottom != m.isFarFromBottom { farFromBottom = m.isFarFromBottom }
            }
            .onScrollGeometryChange(for: Metrics.self, of: Metrics.init) { _, new in
                let prev = tracker.lastMetrics
                tracker.lastMetrics = new
                if farFromBottom != new.isFarFromBottom { farFromBottom = new.isFarFromBottom }

                if tracker.scrolling {
                    if let prev, new.scrollY < prev.scrollY - 2 {
                        if following { following = false }
                    } else if new.distanceFromBottom <= 24 {
                        if !following { following = true }
                        if unseen { unseen = false }
                    } else if !new.isNearBottom {
                        if following { following = false }
                    }
                    return
                }

                if let prevReq = tracker.lastFollowRequest, prevReq != followRequest {
                    tracker.lastFollowRequest = followRequest
                    tracker.lastFirstID = firstID
                    goToBottom()
                    return
                } else if tracker.lastFollowRequest == nil {
                    tracker.lastFollowRequest = followRequest
                }

                // Detect prepended older items on the exact layout pass before onChange(of: firstID) fires.
                if let prevFirst = tracker.lastFirstID, let curFirst = firstID, prevFirst != curFirst {
                    tracker.lastFirstID = curFirst
                    if !following, let prev {
                        tracker.prependBottomDistance = prev.contentHeight - prev.scrollY
                        tracker.prependDeadline = ContinuousClock.now.advanced(by: .milliseconds(700))
                    }
                } else if tracker.lastFirstID == nil, let curFirst = firstID {
                    tracker.lastFirstID = curFirst
                }

                if let targetBottomDist = tracker.prependBottomDistance {
                    let expired = tracker.prependDeadline.map { ContinuousClock.now >= $0 } ?? true
                    if expired {
                        tracker.prependBottomDistance = nil
                        tracker.prependDeadline = nil
                    } else {
                        let targetY = max(0, new.contentHeight - targetBottomDist)
                        if abs(new.scrollY - targetY) > 1 {
                            position.scrollTo(y: targetY)
                            return
                        }
                    }
                }

                if following {
                    let sizeChanged = prev == nil
                        || abs(prev!.contentHeight - new.contentHeight) > 0.5
                        || abs(prev!.viewportHeight - new.viewportHeight) > 0.5
                    if sizeChanged || new.distanceFromBottom > 2 {
                        follow()
                    }
                }
            }
            .onChange(of: firstID) { old, new in
                if old == nil && new != nil && following {
                    tracker.lastFirstID = new
                    follow(immediate: true)
                } else if new == nil {
                    tracker.lastFirstID = nil
                }
            }
            .onChange(of: latestToken) { old, new in
                guard old != nil, old != new else { return }
                if following && !tracker.scrolling {
                    follow()
                } else if !following {
                    // Bottom growth from live streaming shouldn't trigger top-prepend compensation.
                    if let targetBottomDist = tracker.prependBottomDistance, let m = tracker.lastMetrics {
                        let expectedH = targetBottomDist + m.scrollY
                        if m.contentHeight > expectedH {
                            tracker.prependBottomDistance = m.contentHeight - m.scrollY
                        }
                    }
                    if !unseen { unseen = true }
                }
            }
            .onChange(of: followRequest) { _, new in
                tracker.lastFollowRequest = new
                tracker.lastFirstID = firstID
                goToBottom()
            }
            .overlay(alignment: .bottomTrailing) {
                if !following && farFromBottom {
                    Button(action: goToBottom) {
                        Image(systemName: "arrow.down").padding(12)
                            .background(.regularMaterial, in: Circle())
                            .overlay(alignment: .topTrailing) {
                                if unseen { Circle().fill(LeverTheme.runningEmerald).frame(width: 7, height: 7) }
                            }
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(unseen ? "回到底部，有新消息" : "回到底部")
                    .padding(12)
                }
            }
            .onDisappear {
                tracker.followTask?.cancel()
                tracker.followTask = nil
            }
    }

    private func goToBottom() {
        tracker.prependBottomDistance = nil
        tracker.prependDeadline = nil
        tracker.followTask?.cancel()
        tracker.followTask = nil
        following = true
        unseen = false
        position.scrollTo(edge: .bottom)
    }

    private func follow(immediate: Bool = false) {
        if immediate {
            tracker.followTask?.cancel()
            tracker.followTask = nil
            if following && !tracker.scrolling {
                position.scrollTo(edge: .bottom)
            }
            return
        }
        guard tracker.followTask == nil else { return }
        tracker.followTask = Task { @MainActor in
            do { try await Task.sleep(for: .milliseconds(60)) } catch { return }
            tracker.followTask = nil
            if following && !tracker.scrolling {
                position.scrollTo(edge: .bottom)
            }
        }
    }
}
