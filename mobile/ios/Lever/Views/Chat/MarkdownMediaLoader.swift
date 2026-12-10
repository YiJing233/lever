import ImageIO
import Nuke
import SwiftUI
import Textual
import UIKit

private enum MarkdownDecodedImageCache {
    static let shared: NSCache<NSString, UIImage> = {
        let cache = NSCache<NSString, UIImage>()
        cache.countLimit = 96
        cache.totalCostLimit = 48 * 1024 * 1024
        return cache
    }()

    static func image(forKey key: String) -> UIImage? {
        shared.object(forKey: key as NSString)
    }

    static func store(_ image: UIImage, forKey key: String) {
        let pixels = Int(max(1, image.size.width * image.scale) * max(1, image.size.height * image.scale))
        shared.setObject(image, forKey: key as NSString, cost: max(1024, pixels * 4))
    }

    static func decodeDownsampled(_ data: Data, maxPixels: Int = 1280) -> UIImage? {
        let sourceOpts: [CFString: Any] = [kCGImageSourceShouldCache: false]
        if let src = CGImageSourceCreateWithData(data as CFData, sourceOpts as CFDictionary) {
            let thumbOpts: [CFString: Any] = [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceShouldCacheImmediately: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: maxPixels,
            ]
            if let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, thumbOpts as CFDictionary) {
                return UIImage(cgImage: cg)
            }
        }
        return UIImage(data: data)
    }
}

struct MarkdownMediaLoader: AttachmentLoader, Equatable {
    var space: String?
    var device: String?
    var agentId: String? = nil
    var roots: [WorkspaceRoot] = []
    var primaryRootId: String? = nil
    var runId: String? = nil
    var canAccessWorkspace: Bool = false
    var pipeline: ImagePipeline?

    static func == (lhs: MarkdownMediaLoader, rhs: MarkdownMediaLoader) -> Bool {
        lhs.space == rhs.space
            && lhs.device == rhs.device
            && lhs.agentId == rhs.agentId
            && lhs.roots == rhs.roots
            && lhs.primaryRootId == rhs.primaryRootId
            && lhs.runId == rhs.runId
            && lhs.canAccessWorkspace == rhs.canAccessWorkspace
            && lhs.pipeline === rhs.pipeline
    }

    static func attachmentID(_ url: URL) -> String? {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.query == nil, parts.fragment == nil, parts.user == nil, parts.password == nil, parts.port == nil else { return nil }
        if parts.scheme == "lever-attachment", parts.path.isEmpty { return parts.host }
        guard parts.scheme == nil && parts.host == nil else { return nil }
        for prefix in ["/api/attachments/", "/peer/v1/attachments/"] where parts.percentEncodedPath.hasPrefix(prefix) {
            let id = String(parts.percentEncodedPath.dropFirst(prefix.count))
            if !id.isEmpty && !id.contains("/") && !id.contains("%") { return id }
        }
        return nil
    }

    func attachment(for url: URL, text: String, environment: ColorEnvironmentValues) async throws -> MediaAttachment {
        // 1. Authenticated Lever attachment image
        if let pipeline, let device, let id = Self.attachmentID(url),
           let media = LeverMedia(space: space, device: device, kind: .attachment, id: id) {
            if let image = try? await pipeline.image(for: media.request(maxPixels: 960)) {
                return MediaAttachment(image: image, description: text.isEmpty ? L("图片", "Image") : text)
            }
        }

        // 2. External http(s) inline image
        if let scheme = url.scheme?.lowercased(), (scheme == "https" || scheme == "http"),
           url.host != nil, url.user == nil, url.password == nil {
            if let image = await Self.fetchExternalImage(url) {
                let title = text.isEmpty ? url.lastPathComponent : text
                return MediaAttachment(image: image, description: title.isEmpty ? L("图片", "Image") : title, external: url)
            }
            let label = [text, url.host].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
            return MediaAttachment(image: nil, description: label.isEmpty ? L("查看图片", "View Image") : label, external: url)
        }

        // 3. Authenticated workspace or run-scoped preview image (e.g. ![shot](docs/idea.png) or file:///...)
        if canAccessWorkspace, let device, let target = ChatLinkResolver.parseFileTarget(url.absoluteString) {
            let fallbackName = (target.path as NSString).lastPathComponent
            let title = text.isEmpty ? fallbackName : text

            if let agentId,
               let resolved = ChatLinkResolver.resolveWorkspaceTarget(target, roots: roots, primaryRootId: primaryRootId),
               !resolved.isDirectory {
                let cacheKey = "ws|\(device)|\(agentId)|\(resolved.root.id)|\(resolved.path)"
                if let cached = MarkdownDecodedImageCache.image(forKey: cacheKey) {
                    return MediaAttachment(image: cached, description: title.isEmpty ? L("图片", "Image") : title)
                }
                if let (data, _) = try? await WorkspaceAssetCache.shared.fetch(
                    deviceId: device,
                    agentId: agentId,
                    rootId: resolved.root.id,
                    path: resolved.path
                ),
                let image = MarkdownDecodedImageCache.decodeDownsampled(data) {
                    MarkdownDecodedImageCache.store(image, forKey: cacheKey)
                    return MediaAttachment(image: image, description: title.isEmpty ? L("图片", "Image") : title)
                }
            }

            if let runId, !runId.isEmpty {
                let previewPath = WorkspaceAPI.runPreviewBinaryPath(
                    device: device,
                    runId: runId,
                    kind: "image",
                    path: target.path
                )
                if !previewPath.isEmpty {
                    let cacheKey = "run|\(previewPath)"
                    if let cached = MarkdownDecodedImageCache.image(forKey: cacheKey) {
                        return MediaAttachment(image: cached, description: title.isEmpty ? L("图片", "Image") : title)
                    }
                    if let (data, _) = try? await LeverBridge.shared.fetchBinaryWithContentType(previewPath),
                       let image = MarkdownDecodedImageCache.decodeDownsampled(data) {
                        MarkdownDecodedImageCache.store(image, forKey: cacheKey)
                        return MediaAttachment(image: image, description: title.isEmpty ? L("图片", "Image") : title)
                    }
                }
            }

            if let hostPath = ChatLinkResolver.resolveHostTarget(target) {
                let hostBinaryPath = WorkspaceAPI.rawHostFileBinaryPath(device: device, path: hostPath)
                if !hostBinaryPath.isEmpty {
                    let cacheKey = "host|\(hostBinaryPath)"
                    if let cached = MarkdownDecodedImageCache.image(forKey: cacheKey) {
                        return MediaAttachment(image: cached, description: title.isEmpty ? L("图片", "Image") : title)
                    }
                    if let (data, _) = try? await LeverBridge.shared.fetchBinaryWithContentType(hostBinaryPath),
                       let image = MarkdownDecodedImageCache.decodeDownsampled(data) {
                        MarkdownDecodedImageCache.store(image, forKey: cacheKey)
                        return MediaAttachment(image: image, description: title.isEmpty ? L("图片", "Image") : title)
                    }
                }
            }
        }

        let label = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return MediaAttachment(image: nil, description: label.isEmpty ? L("图片未加载", "Image unavailable") : label, external: nil)
    }

    private static func fetchExternalImage(_ url: URL) async -> UIImage? {
        let cacheKey = "ext|\(url.absoluteString)"
        if let cached = MarkdownDecodedImageCache.image(forKey: cacheKey) {
            return cached
        }
        var req = URLRequest(url: url)
        req.timeoutInterval = 12
        req.setValue("no-referrer", forHTTPHeaderField: "Referrer-Policy")
        guard let (data, resp) = try? await URLSession.shared.data(for: req),
              let http = resp as? HTTPURLResponse,
              (200..<300).contains(http.statusCode),
              data.count <= 15 * 1024 * 1024,
              let image = MarkdownDecodedImageCache.decodeDownsampled(data) else {
            return nil
        }
        MarkdownDecodedImageCache.store(image, forKey: cacheKey)
        return image
    }

    struct MediaAttachment: Textual.Attachment {
        let image: UIImage?
        let description: String
        var external: URL? = nil

        @MainActor @ViewBuilder var body: some View {
            MediaAttachmentBody(image: image, description: description, external: external)
        }

        func sizeThatFits(_ proposal: ProposedViewSize, in environment: TextEnvironmentValues) -> CGSize {
            guard let image else {
                return CGSize(width: min(proposal.width ?? 240, CGFloat(min(32, description.count) * 9 + 28)), height: 24)
            }
            let size = image.size
            let scale = min(1, (proposal.width ?? 300) / max(size.width, 1), 320 / max(size.height, 1))
            return CGSize(width: max(24, size.width * scale), height: max(24, size.height * scale))
        }
    }
}

private struct MediaAttachmentBody: View {
    let image: UIImage?
    let description: String
    let external: URL?

    @Environment(\.leverPreviewImage) private var previewImage
    @Environment(\.openURL) private var openURL

    var body: some View {
        if let image {
            Image(uiImage: image)
                .resizable()
                .scaledToFit()
                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                )
                .contentShape(Rectangle())
                .onTapGesture {
                    previewImage?(image, title: description)
                }
                .accessibilityLabel(description)
        } else if let external {
            Button {
                openURL(external)
            } label: {
                Label(description, systemImage: "arrow.up.right.square")
                    .lineLimit(1)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .buttonStyle(.plain)
        } else {
            Label(description, systemImage: "photo")
                .lineLimit(1)
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }
}

extension EnvironmentValues {
    @Entry var leverMarkdownMedia = MarkdownMediaLoader()
}
