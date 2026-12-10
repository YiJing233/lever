import AVKit
import Nuke
import NukeUI
import QuickLook
import SwiftUI

struct AttachmentPreviewViews: View {
    let attachments: [AttachmentRef]
    let device: DeviceInfo?
    let store: LeverStore?
    var alignment: HorizontalAlignment = .trailing
    @State private var preview: AttachmentRef?
    @State private var message: String?
    @State private var retry = 0

    private static let maxImageWidth: CGFloat = 276
    private static let maxSingleImageHeight: CGFloat = 240
    private static let minSingleImageWidth: CGFloat = 72
    private static let minSingleImageHeight: CGFloat = 56

    /// Fits an image proportionally inside `maxWidth × maxHeight` without upscaling tiny images
    /// past 1pt/px, so wide/landscape and tall/portrait attachments stay completely visible.
    static func singleImageDisplaySize(
        for uiImage: UIImage,
        maxWidth: CGFloat = maxImageWidth,
        maxHeight: CGFloat = maxSingleImageHeight
    ) -> CGSize {
        let pixelW = max(uiImage.size.width * uiImage.scale, 1)
        let pixelH = max(uiImage.size.height * uiImage.scale, 1)
        let scale = min(1.0, maxWidth / pixelW, maxHeight / pixelH)
        return CGSize(width: pixelW * scale, height: pixelH * scale)
    }

    var body: some View {
        let canRead = device?.revoked == false && device?.node?.supportsChat == true && ["workspace", "admin"].contains(device?.node?.accessLevel ?? "")
        let images = canRead ? attachments.filter(\.isImage) : []
        let otherFiles = attachments.filter { !canRead || !$0.isImage }

        VStack(alignment: alignment, spacing: 6) {
            if !images.isEmpty, let store {
                if images.count == 1, let file = images.first, let reference = media(file) {
                    singleImageView(file, reference: reference, pipeline: store.media.pipeline)
                } else {
                    multiImageGridView(images, store: store)
                }
            }
            ForEach(otherFiles) { file in
                Button {
                    if let reason = NodeAction.attachment.unavailable(on: device) { message = reason }
                    else { preview = file }
                } label: {
                    Label("\(file.name)  \(formatByteSize(file.size))", systemImage: file.isImage ? "photo" : (file.isVideo ? "play.rectangle.fill" : "doc"))
                        .font(.caption)
                        .lineLimit(2)
                        .padding(8)
                        .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 8))
                }
            }
        }
        .fullScreenCover(item: $preview) { file in
            if let reference = media(file), let device, let store {
                AttachmentViewer(file: file, deviceId: device.id, media: reference, pipeline: store.media.pipeline)
            }
        }
        .alert(L("附件预览", "Attachment Preview"), isPresented: Binding(get: { message != nil }, set: { if !$0 { message = nil } })) {
            Button(L("好", "OK")) {}
        } message: { Text(message ?? "") }
    }

    @ViewBuilder
    private func singleImageView(_ file: AttachmentRef, reference: LeverMedia, pipeline: ImagePipeline) -> some View {
        LazyImage(request: reference.request(maxPixels: 960)) { state in
            if let image = state.image, let uiImage = state.imageContainer?.image {
                let fitted = Self.singleImageDisplaySize(for: uiImage)
                Button {
                    preview = file
                } label: {
                    image
                        .resizable()
                        .scaledToFit()
                        .frame(maxWidth: fitted.width, maxHeight: fitted.height)
                        .frame(minWidth: Self.minSingleImageWidth, minHeight: Self.minSingleImageHeight)
                        .background(LeverTheme.surfaceInset)
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                        )
                        .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(file.name)
            } else if state.error != nil {
                Button {
                    retry += 1
                } label: {
                    Label(L("重试", "Retry"), systemImage: "arrow.clockwise")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .frame(width: 180, height: 96)
                        .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                        )
                }
                .buttonStyle(.plain)
                .accessibilityLabel(L("\(file.name)，加载失败，点按重试", "\(file.name), failed to load, tap to retry"))
            } else {
                ProgressView()
                    .frame(width: 180, height: 120)
                    .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .accessibilityLabel(L("正在加载 \(file.name)", "Loading \(file.name)"))
            }
        }
        .pipeline(pipeline)
        .id("\(file.id):\(retry)")
    }

    @ViewBuilder
    private func multiImageGridView(_ images: [AttachmentRef], store: LeverStore) -> some View {
        let columnCount = min(images.count, images.count > 4 ? 3 : 2)
        let tileHeight: CGFloat = columnCount == 3 ? 88 : 96
        let columns = Array(repeating: GridItem(.flexible(), spacing: 4), count: columnCount)

        LazyVGrid(columns: columns, spacing: 4) {
            ForEach(images) { file in
                if let reference = media(file) {
                    LazyImage(request: reference.request(maxPixels: 480)) { state in
                        if let image = state.image {
                            Button {
                                preview = file
                            } label: {
                                Color.clear
                                    .frame(maxWidth: .infinity)
                                    .frame(height: tileHeight)
                                    .overlay {
                                        image
                                            .resizable()
                                            .scaledToFit()
                                    }
                                    .background(LeverTheme.surfaceInset)
                                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 10, style: .continuous)
                                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                                    )
                                    .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(file.name)
                        } else if state.error != nil {
                            Button {
                                retry += 1
                            } label: {
                                Label(L("重试", "Retry"), systemImage: "arrow.clockwise")
                                    .font(.caption)
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .frame(maxWidth: .infinity)
                                    .frame(height: tileHeight)
                                    .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }
                            .buttonStyle(.plain)
                        } else {
                            ProgressView()
                                .frame(maxWidth: .infinity)
                                .frame(height: tileHeight)
                                .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
                    }
                    .pipeline(store.media.pipeline)
                    .id("\(file.id):\(retry)")
                }
            }
        }
        .frame(maxWidth: Self.maxImageWidth)
    }

    private func media(_ file: AttachmentRef) -> LeverMedia? {
        device.flatMap { LeverMedia(space: store?.activeSpace?.id, device: $0.id, kind: .attachment, id: file.id) }
    }
}

private struct AttachmentViewer: View {
    private static let maxHTMLPreviewBytes = 2 * 1024 * 1024
    private static let maxCacheBytes: Int64 = 512 << 20

    let file: AttachmentRef
    let deviceId: String
    let media: LeverMedia
    let pipeline: ImagePipeline
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme
    @State private var local: URL?
    @State private var isCachedFile = false
    @State private var downloadProgress: Double?
    @State private var image: UIImage?
    @State private var htmlContent: String?
    @State private var htmlViewport = HTMLPreviewViewportState()
    @State private var htmlZoom = HTMLPreviewZoomController()
    @State private var landscapeToken: UUID?
    @State private var isLandscape = false
    @State private var presentedWebURL: PresentedWebURL?
    @State private var message: String?
    @State private var loadingError: String?
    @State private var attempt = 0
    @State private var zoomed = false

    private var canRotateOnPhone: Bool {
        UIDevice.current.userInterfaceIdiom == .phone
    }

    var body: some View {
        NavigationStack {
            Group {
                if let image {
                    ZoomImage(image: image, zoomed: $zoomed)
                        .simultaneousGesture(DragGesture().onEnded { value in
                            if !zoomed && value.translation.height > 100 && abs(value.translation.width) < value.translation.height { dismiss() }
                        })
                } else if let htmlContent {
                    let mode = htmlViewport.resolvedMode(for: htmlContent)
                    SandboxedInteractiveHTMLWebView(
                        html: htmlContent,
                        isDark: colorScheme == .dark,
                        currentPath: file.name,
                        reloadToken: attempt,
                        isFullScreen: true,
                        viewportMode: mode,
                        allowAutoPromoteToDesktop: htmlViewport.isAutoMode,
                        allowAutoExpandDesktopWidth: htmlViewport.canAutoExpandDesktopWidth,
                        zoomController: htmlZoom,
                        onAutoDetectDesktopWidth: { detectedWidth in
                            htmlViewport.recordRuntimeDesktopWidth(detectedWidth)
                        },
                        onOpenWebURL: { url in
                            if let web = PresentedWebURL(url: url) {
                                Haptics.light()
                                presentedWebURL = web
                            }
                        }
                    )
                    .ignoresSafeArea(.container, edges: .bottom)
                } else if let local, file.isVideo {
                    VideoPlayerView(url: local)
                        .ignoresSafeArea(.container, edges: .bottom)
                } else if let local { FileQuickLook(url: local) }
                else if let loadingError {
                    VStack(spacing: 12) {
                        Text(loadingError)
                            .multilineTextAlignment(.center)
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .padding(.horizontal, 24)
                        Button(L("重试", "Retry")) { attempt += 1 }
                    }
                } else if let progress = downloadProgress {
                    VStack(spacing: 10) {
                        ProgressView(value: progress)
                            .progressViewStyle(.linear)
                            .frame(maxWidth: 220)
                        Text(L("正在下载 \(Int((progress * 100).rounded()))%\(file.size.map { " · \(formatByteSize($0))" } ?? "")", "Downloading \(Int((progress * 100).rounded()))%\(file.size.map { " · \(formatByteSize($0))" } ?? "")"))
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .padding(24)
                } else { ProgressView(L("正在打开附件", "Opening attachment")) }
            }
            .navigationTitle(file.name).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L("关闭", "Close")) { dismiss() }
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
                if let htmlContent {
                    ToolbarItemGroup(placement: .primaryAction) {
                        let mode = htmlViewport.resolvedMode(for: htmlContent)
                        Button {
                            Haptics.light()
                            htmlViewport.toggleMode(for: htmlContent)
                        } label: {
                            Text(mode.shortLabel)
                                .font(.system(size: 13, weight: .medium))
                        }
                        .accessibilityLabel(
                            mode.isDesktop
                                ? L("当前桌面视图，点按切换为手机视图", "Desktop view, tap to switch to mobile view")
                                : L("当前手机视图，点按切换为桌面视图", "Mobile view, tap to switch to desktop view")
                        )

                        Button {
                            Haptics.light()
                            htmlZoom.toggleZoom()
                        } label: {
                            Image(
                                systemName: htmlZoom.isZoomedIn
                                    ? "arrow.down.right.and.arrow.up.left"
                                    : "plus.magnifyingglass"
                            )
                        }
                        .accessibilityLabel(htmlZoom.isZoomedIn ? L("适应屏幕宽度", "Fit to width") : L("放大阅读", "Zoom in"))

                        if canRotateOnPhone {
                            Button {
                                Haptics.light()
                                AppOrientationLock.shared.setLandscape(!isLandscape)
                            } label: {
                                Image(
                                    systemName: isLandscape
                                        ? "rectangle.portrait.rotate"
                                        : "rectangle.landscape.rotate"
                                )
                            }
                            .accessibilityLabel(isLandscape ? L("切换为竖屏", "Switch to portrait") : L("切换为横屏", "Switch to landscape"))
                        }

                        Menu {
                            HTMLPreviewViewportMenuItems(
                                html: htmlContent,
                                viewport: $htmlViewport,
                                zoomController: htmlZoom
                            )
                            if let local {
                                Divider()
                                ShareLink(item: local) {
                                    Label(L("分享 HTML 文件", "Share HTML File"), systemImage: "square.and.arrow.up")
                                }
                            }
                        } label: {
                            Image(systemName: "ellipsis.circle")
                        }
                        .accessibilityLabel(L("更多操作", "More actions"))
                    }
                } else if let local {
                    ToolbarItemGroup(placement: .primaryAction) {
                        if file.isImage || file.isVideo {
                            Button {
                                Task {
                                    do {
                                        try await PhotoLibrarySaver.save(fileURL: local, isVideo: file.isVideo)
                                        message = L("已保存到相册", "Saved to Photos")
                                    } catch { message = error.localizedDescription }
                                }
                            } label: { Label(L("保存到相册", "Save to Photos"), systemImage: "square.and.arrow.down") }
                        }
                        ShareLink(item: local)
                    }
                }
            }
        }
        .tint(LeverTheme.inkPrimary)
        .inAppWebSheet(url: $presentedWebURL)
        .onGeometryChange(for: Bool.self) { $0.size.width > $0.size.height } action: { landscape in
            if isLandscape != landscape {
                isLandscape = landscape
            }
        }
        .onChange(of: htmlContent != nil, initial: true) { _, showingHTML in
            if showingHTML, landscapeToken == nil {
                landscapeToken = AppOrientationLock.shared.acquireLandscape()
            } else if !showingHTML, let token = landscapeToken {
                landscapeToken = nil
                AppOrientationLock.shared.releaseLandscape(token)
            }
        }
        .task(id: attempt) {
            loadingError = nil
            downloadProgress = nil
            do {
                if file.isImage {
                    let request = media.request(maxPixels: 4096)
                    async let decoded = pipeline.image(for: request)
                    let (bytes, _) = try await pipeline.data(for: media.originalRequest)
                    let fullImage = try await decoded
                    try Task.checkCancellation()
                    image = fullImage
                    let url = try await Task.detached { try Self.temporaryFile(bytes, named: file.name) }.value
                    guard !Task.isCancelled else { Self.remove(url); return }
                    if let old = local, !isCachedFile { Self.remove(old) }
                    isCachedFile = false
                    local = url
                } else {
                    let cacheURL = try Self.cachedFileURL(for: file)
                    let cachedSize = (try? FileManager.default.attributesOfItem(atPath: cacheURL.path)[.size] as? NSNumber)?.int64Value ?? 0
                    let hasValidCache = FileManager.default.fileExists(atPath: cacheURL.path)
                        && cachedSize > 0
                        && (file.size == nil || file.size == 0 || cachedSize == file.size)

                    if !hasValidCache {
                        let transferId = UUID().uuidString.lowercased()
                        downloadProgress = 0
                        let progressTask = Task {
                            let decoder = JSONDecoder()
                            for await ev in LeverBridge.shared.events() {
                                guard ev.kind == "transfer.progress",
                                      let raw = ev.payload.data(using: .utf8),
                                      let prog = try? decoder.decode(TransferProgressEvent.self, from: raw),
                                      prog.transferId == transferId,
                                      prog.direction == "download" else { continue }
                                let total = prog.total > 0 ? prog.total : (file.size ?? 0)
                                let fraction = total > 0 ? min(1.0, max(0.0, Double(prog.done) / Double(total))) : 0
                                await MainActor.run { downloadProgress = fraction }
                            }
                        }
                        defer { progressTask.cancel() }
                        _ = try await LeverBridge.shared.downloadAttachmentFile(
                            transferId: transferId,
                            deviceId: deviceId,
                            attachmentId: file.id,
                            destPath: cacheURL.path
                        )
                        try Task.checkCancellation()
                        Task.detached(priority: .utility) {
                            Self.trimCache(keeping: cacheURL)
                        }
                    } else {
                        try? FileManager.default.setAttributes([.modificationDate: Date()], ofItemAtPath: cacheURL.path)
                    }

                    downloadProgress = nil
                    let finalSize = (try? FileManager.default.attributesOfItem(atPath: cacheURL.path)[.size] as? NSNumber)?.int64Value ?? 0
                    if file.isHTML, finalSize <= Int64(Self.maxHTMLPreviewBytes) {
                        let data = try await Task.detached(priority: .userInitiated) { try Data(contentsOf: cacheURL) }.value
                        try Task.checkCancellation()
                        htmlViewport.resetForReload()
                        htmlContent = String(data: data, encoding: .utf8) ?? String(decoding: data, as: UTF8.self)
                    } else {
                        htmlContent = nil
                    }
                    if let old = local, !isCachedFile { Self.remove(old) }
                    isCachedFile = true
                    local = cacheURL
                }
            } catch {
                downloadProgress = nil
                if !Task.isCancelled { loadingError = error.localizedDescription }
            }
        }
        .onDisappear {
            if let token = landscapeToken {
                landscapeToken = nil
                AppOrientationLock.shared.releaseLandscape(token)
            }
            if let local, !isCachedFile { Self.remove(local) }
        }
        .alert(L("附件", "Attachment"), isPresented: Binding(get: { message != nil }, set: { if !$0 { message = nil } })) {
            Button(L("好", "OK")) {}
        } message: { Text(message ?? "") }
    }

    private nonisolated static func cacheDirectory() throws -> URL {
        let base = try FileManager.default.url(for: .cachesDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        let dir = base.appendingPathComponent("lever-attachments", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    private nonisolated static func cachedFileURL(for file: AttachmentRef) throws -> URL {
        let dir = try cacheDirectory()
        let rawName = (file.name as NSString).lastPathComponent
        let sanitized = rawName.replacingOccurrences(of: "[^a-zA-Z0-9._-]", with: "_", options: .regularExpression)
        let safeName = ["", ".", ".."].contains(sanitized) ? file.id : sanitized
        return dir.appendingPathComponent("\(file.id)_\(safeName)")
    }

    private nonisolated static func trimCache(keeping activeURL: URL) {
        guard let dir = try? cacheDirectory(),
              let items = try? FileManager.default.contentsOfDirectory(
                  at: dir,
                  includingPropertiesForKeys: [.fileSizeKey, .contentModificationDateKey],
                  options: [.skipsHiddenFiles]
              ) else { return }
        var entries: [(url: URL, size: Int64, date: Date)] = []
        var total: Int64 = 0
        for item in items {
            let vals = try? item.resourceValues(forKeys: [.fileSizeKey, .contentModificationDateKey])
            let size = Int64(vals?.fileSize ?? 0)
            let date = vals?.contentModificationDate ?? .distantPast
            entries.append((item, size, date))
            total += size
        }
        guard total > maxCacheBytes else { return }
        for entry in entries.sorted(by: { $0.date < $1.date }) {
            if total <= maxCacheBytes { break }
            if entry.url.standardizedFileURL == activeURL.standardizedFileURL { continue }
            try? FileManager.default.removeItem(at: entry.url)
            total -= entry.size
        }
    }

    private nonisolated static func temporaryFile(_ data: Data, named: String) throws -> URL {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        let name = (named as NSString).lastPathComponent
        let url = directory.appendingPathComponent(["", ".", "..", "/"].contains(name) ? L("附件", "attachment") : name)
        do { try data.write(to: url, options: [.atomic, .completeFileProtection]); return url }
        catch { try? FileManager.default.removeItem(at: directory); throw error }
    }

    private static func remove(_ url: URL) { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
}

private struct VideoPlayerView: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> AVPlayerViewController {
        let controller = AVPlayerViewController()
        controller.showsPlaybackControls = true
        controller.allowsPictureInPicturePlayback = true
        let player = AVPlayer(url: url)
        controller.player = player
        player.play()
        return controller
    }

    func updateUIViewController(_ uiViewController: AVPlayerViewController, context: Context) {}

    static func dismantleUIViewController(_ uiViewController: AVPlayerViewController, coordinator: ()) {
        uiViewController.player?.pause()
        uiViewController.player = nil
    }
}

struct FileQuickLook: UIViewControllerRepresentable {
    let url: URL
    final class Source: NSObject, QLPreviewControllerDataSource {
        let url: URL
        init(_ url: URL) { self.url = url }
        func numberOfPreviewItems(in controller: QLPreviewController) -> Int { 1 }
        func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> QLPreviewItem { url as NSURL }
    }
    func makeCoordinator() -> Source { Source(url) }
    func makeUIViewController(context: Context) -> QLPreviewController {
        let view = QLPreviewController(); view.dataSource = context.coordinator; return view
    }
    func updateUIViewController(_ view: QLPreviewController, context: Context) {}
}

struct ZoomImage: UIViewRepresentable {
    let image: UIImage
    @Binding var zoomed: Bool
    final class Coordinator: NSObject, UIScrollViewDelegate {
        let imageView = UIImageView()
        var zoomed: Binding<Bool>
        var currentImage: UIImage?
        init(_ zoomed: Binding<Bool>) { self.zoomed = zoomed }
        func viewForZooming(in scrollView: UIScrollView) -> UIView? { imageView }
        func scrollViewDidZoom(_ scrollView: UIScrollView) { zoomed.wrappedValue = scrollView.zoomScale > 1.01 }
        func configureZoomBounds(for scrollView: UIScrollView, image: UIImage) {
            let w = max(image.size.width * image.scale, 1)
            let h = max(image.size.height * image.scale, 1)
            let extremeRatio = max(w / h, h / w)
            scrollView.minimumZoomScale = 1
            scrollView.maximumZoomScale = min(16, max(5, extremeRatio * 2.0))
        }
        @objc func doubleTap(_ tap: UITapGestureRecognizer) {
            guard let view = tap.view as? UIScrollView else { return }
            if view.zoomScale > 1.01 { view.setZoomScale(1, animated: true); return }
            let point = tap.location(in: imageView), size = view.bounds.size
            let targetScale: CGFloat = {
                guard let img = currentImage else { return 2.2 }
                let w = max(img.size.width * img.scale, 1)
                let h = max(img.size.height * img.scale, 1)
                let extremeRatio = max(w / h, h / w)
                return min(view.maximumZoomScale, max(2.2, min(6.0, extremeRatio * 0.9)))
            }()
            let rectW = size.width / targetScale
            let rectH = size.height / targetScale
            view.zoom(to: CGRect(x: point.x - rectW / 2, y: point.y - rectH / 2, width: rectW, height: rectH), animated: true)
        }
    }
    func makeCoordinator() -> Coordinator { Coordinator($zoomed) }
    func makeUIView(context: Context) -> UIScrollView {
        let scroll = UIScrollView(), view = context.coordinator.imageView
        context.coordinator.currentImage = image
        context.coordinator.configureZoomBounds(for: scroll, image: image)
        scroll.delegate = context.coordinator
        view.image = image; view.contentMode = .scaleAspectFit
        scroll.addSubview(view)
        view.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([view.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor),
                                     view.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor),
                                     view.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
                                     view.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
                                     view.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
                                     view.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor)])
        let tap = UITapGestureRecognizer(target: context.coordinator, action: #selector(Coordinator.doubleTap(_:)))
        tap.numberOfTapsRequired = 2; scroll.addGestureRecognizer(tap)
        return scroll
    }
    func updateUIView(_ view: UIScrollView, context: Context) {
        if context.coordinator.currentImage !== image {
            context.coordinator.currentImage = image
            context.coordinator.imageView.image = image
            context.coordinator.configureZoomBounds(for: view, image: image)
            view.setZoomScale(1, animated: false)
        }
    }
}
