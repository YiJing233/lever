import Nuke
import NukeUI
import Photos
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
                    Label("\(file.name)  \(formatByteSize(file.size))", systemImage: file.isImage ? "photo" : "doc")
                        .font(.caption)
                        .lineLimit(2)
                        .padding(8)
                        .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 8))
                }
            }
        }
        .fullScreenCover(item: $preview) { file in
            if let reference = media(file), let store { AttachmentViewer(file: file, media: reference, pipeline: store.media.pipeline) }
        }
        .alert("附件预览", isPresented: Binding(get: { message != nil }, set: { if !$0 { message = nil } })) {
            Button("好") {}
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
                    Label("重试", systemImage: "arrow.clockwise")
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
                .accessibilityLabel("\(file.name)，加载失败，点按重试")
            } else {
                ProgressView()
                    .frame(width: 180, height: 120)
                    .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .accessibilityLabel("正在加载 \(file.name)")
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
                                Label("重试", systemImage: "arrow.clockwise")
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

    let file: AttachmentRef
    let media: LeverMedia
    let pipeline: ImagePipeline
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme
    @State private var local: URL?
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
                } else if let local { FileQuickLook(url: local) }
                else if let loadingError { VStack { Text(loadingError); Button("重试") { attempt += 1 } } }
                else { ProgressView("正在打开附件") }
            }
            .navigationTitle(file.name).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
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
                                ? "当前桌面视图，点按切换为手机视图"
                                : "当前手机视图，点按切换为桌面视图"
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
                        .accessibilityLabel(htmlZoom.isZoomedIn ? "适应屏幕宽度" : "放大阅读")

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
                            .accessibilityLabel(isLandscape ? "切换为竖屏" : "切换为横屏")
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
                                    Label("分享 HTML 文件", systemImage: "square.and.arrow.up")
                                }
                            }
                        } label: {
                            Image(systemName: "ellipsis.circle")
                        }
                        .accessibilityLabel("更多操作")
                    }
                } else if let local {
                    ToolbarItemGroup(placement: .primaryAction) {
                        if file.isImage {
                            Button {
                                Task {
                                    do {
                                        try await PHPhotoLibrary.shared().performChanges {
                                            PHAssetCreationRequest.forAsset().addResource(with: .photo, fileURL: local, options: nil)
                                        }
                                        message = "已保存到相册"
                                    } catch { message = error.localizedDescription }
                                }
                            } label: { Label("保存到相册", systemImage: "square.and.arrow.down") }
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
            do {
                let data: Data
                if file.isImage {
                    let request = media.request(maxPixels: 4096)
                    async let decoded = pipeline.image(for: request)
                    let (bytes, _) = try await pipeline.data(for: media.originalRequest)
                    data = bytes
                    let fullImage = try await decoded
                    try Task.checkCancellation()
                    image = fullImage
                } else {
                    data = try await LeverBridge.shared.fetchBinary(media.path)
                    try Task.checkCancellation()
                    if file.isHTML, data.count <= Self.maxHTMLPreviewBytes {
                        htmlViewport.resetForReload()
                        htmlContent = String(data: data, encoding: .utf8) ?? String(decoding: data, as: UTF8.self)
                    } else {
                        htmlContent = nil
                    }
                }
                let url = try await Task.detached { try Self.temporaryFile(data, named: file.name) }.value
                guard !Task.isCancelled else { Self.remove(url); return }
                if let old = local { Self.remove(old) }
                local = url
            } catch { if !Task.isCancelled { loadingError = error.localizedDescription } }
        }
        .onDisappear {
            if let token = landscapeToken {
                landscapeToken = nil
                AppOrientationLock.shared.releaseLandscape(token)
            }
            if let local { Self.remove(local) }
        }
        .alert("附件", isPresented: Binding(get: { message != nil }, set: { if !$0 { message = nil } })) {
            Button("好") {}
        } message: { Text(message ?? "") }
    }

    private nonisolated static func temporaryFile(_ data: Data, named: String) throws -> URL {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        let name = (named as NSString).lastPathComponent
        let url = directory.appendingPathComponent(["", ".", "..", "/"].contains(name) ? "附件" : name)
        do { try data.write(to: url, options: [.atomic, .completeFileProtection]); return url }
        catch { try? FileManager.default.removeItem(at: directory); throw error }
    }

    private static func remove(_ url: URL) { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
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
