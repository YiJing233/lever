import ImageIO
import PhotosUI
import SwiftUI
import UIKit

struct AvatarPickerSheetView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore
    let deviceId: String
    let agentName: String
    @Binding var avatarSpec: AvatarSpec?

    @State private var activeTab: String = "lucide" // "lucide" | "emoji" | "monogram" | "image"
    @State private var selectedLucide: String = "Bot"
    @State private var selectedEmoji: String = "🤖"
    @State private var monogramText: String = ""
    @State private var selectedColorKey: String = "gradient-prism"
    @State private var searchQuery: String = ""
    @State private var photoItem: PhotosPickerItem?
    @State private var isUploadingImage = false
    @State private var optimisticPreviewImage: UIImage?
    @State private var uploadError: String?

    private static let curatedEmojis: [String] = [
        "🤖", "✨", "⚡️", "🧠", "🚀", "💻", "🛠", "🔍",
        "📐", "🧪", "📡", "🛡", "📦", "🎯", "🌐", "🧭",
        "📚", "📝", "🎨", "🌿", "🔥", "💎", "🦉", "🦊",
        "🐙", "🐝", "🐋", "🦄", "🛰", "⚙️", "📊", "🧩",
    ]

    private var currentRecipe: AvatarSource? {
        avatarSpec?.recipe
    }

    private var filteredLucideChoices: [(id: String, label: String)] {
        let q = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !q.isEmpty else { return DesktopAvatarPalette.lucideChoices }
        return DesktopAvatarPalette.lucideChoices.filter {
            $0.id.lowercased().contains(q) || $0.label.lowercased().contains(q)
        }
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: 20) {
                    previewHeader

                    tabBar

                    Group {
                        switch activeTab {
                        case "lucide":
                            lucidePickerSection
                        case "emoji":
                            emojiPickerSection
                        case "monogram":
                            monogramSection
                        case "image":
                            photoUploadSection
                        default:
                            EmptyView()
                        }
                    }

                    if activeTab != "image" {
                        colorSwatchSection
                    }
                }
                .padding(.horizontal, 18)
                .padding(.top, 12)
                .padding(.bottom, 32)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle(L("设置头像", "Edit Avatar"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    if avatarSpec != nil {
                        Button(L("默认", "Default")) {
                            Haptics.light()
                            optimisticPreviewImage = nil
                            avatarSpec = nil
                        }
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkSecondary)
                    }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button(L("完成", "Done")) {
                        dismiss()
                    }
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
            .onAppear(perform: syncFromBinding)
            .onChange(of: photoItem) { _, newItem in
                guard let newItem else { return }
                Task { await handleSelectedPhoto(newItem) }
            }
        }
        .presentationDetents([.fraction(0.76), .large])
        .presentationDragIndicator(.visible)
    }

    // MARK: - Sections

    private var previewHeader: some View {
        VStack(spacing: 8) {
            if let optimisticPreviewImage {
                Image(uiImage: optimisticPreviewImage)
                    .resizable()
                    .scaledToFill()
                    .frame(width: 76, height: 76)
                    .clipShape(Circle())
                    .overlay(
                        Circle()
                            .strokeBorder(Color.primary.opacity(0.08), lineWidth: 0.5)
                    )
            } else {
                AgentAvatarView(
                    name: agentName.isEmpty ? "Agent" : agentName,
                    avatar: nil,
                    avatarSpec: avatarSpec,
                    deviceId: deviceId,
                    store: store,
                    seed: agentName.isEmpty ? "agent" : agentName,
                    size: 76
                )
            }
            if let uploadError, !uploadError.isEmpty {
                Text(uploadError)
                    .font(.system(size: 12))
                    .foregroundStyle(LeverTheme.unreadRed)
                    .multilineTextAlignment(.center)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 4)
    }

    private var tabBar: some View {
        let tabs: [(id: String, label: String)] = [
            ("lucide", L("图标", "Icon")),
            ("emoji", "Emoji"),
            ("monogram", L("缩写", "Initials")),
            ("image", L("图片", "Photo")),
        ]
        return HStack(spacing: 4) {
            ForEach(tabs, id: \.id) { tab in
                let isSelected = activeTab == tab.id
                Button {
                    Haptics.light()
                    activeTab = tab.id
                    applyNonImageChoiceIfNeeded()
                } label: {
                    Text(tab.label)
                        .font(.system(size: 13, weight: isSelected ? .semibold : .medium))
                        .foregroundStyle(isSelected ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                        .frame(maxWidth: .infinity)
                        .frame(height: 32)
                        .background(
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .fill(isSelected ? LeverTheme.segmentedThumb : Color.clear)
                        )
                }
                .buttonStyle(.plain)
            }
        }
        .padding(3)
        .background(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .fill(LeverTheme.surfaceInset)
        )
    }

    private var lucidePickerSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 13))
                    .foregroundStyle(LeverTheme.inkTertiary)
                TextField(L("搜索图标", "Search icons"), text: $searchQuery)
                    .font(.system(size: 14))
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                if !searchQuery.isEmpty {
                    Button {
                        searchQuery = ""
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
            .background(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 10, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )

            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: 6), spacing: 8) {
                ForEach(filteredLucideChoices, id: \.id) { item in
                    let selected = currentRecipe?.kind == "lucide" && currentRecipe?.value?.lowercased() == item.id.lowercased()
                    Button {
                        Haptics.light()
                        selectedLucide = item.id
                        avatarSpec = AvatarSpec(kind: "lucide", value: item.id, color: selectedColorKey)
                    } label: {
                        VStack(spacing: 4) {
                            Image(systemName: DesktopAvatarPalette.sfSymbol(forLucide: item.id))
                                .font(.system(size: 17, weight: .semibold))
                                .foregroundStyle(selected ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                                .frame(height: 22)
                            Text(item.label)
                                .font(.system(size: 10))
                                .foregroundStyle(selected ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                                .lineLimit(1)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 8)
                        .background(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .fill(selected ? LeverTheme.surfaceInset : LeverTheme.surface)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                                        .strokeBorder(selected ? LeverTheme.inkPrimary.opacity(0.45) : LeverTheme.hairline, lineWidth: selected ? 1.2 : 0.5)
                                )
                        )
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private var emojiPickerSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Text(L("自定义", "Custom"))
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                TextField(L("输入任意 Emoji", "Enter any emoji"), text: Binding(
                    get: { selectedEmoji },
                    set: { raw in
                        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                        if let last = trimmed.last {
                            selectedEmoji = String(last)
                            avatarSpec = AvatarSpec(kind: "emoji", value: selectedEmoji, color: selectedColorKey)
                        }
                    }
                ))
                .font(.system(size: 18))
                .multilineTextAlignment(.trailing)
            }
            .padding(.horizontal, 12)
            .frame(height: 40)
            .background(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .fill(LeverTheme.surface)
                    .overlay(
                        RoundedRectangle(cornerRadius: 10, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
            )

            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: 8), spacing: 8) {
                ForEach(Self.curatedEmojis, id: \.self) { emoji in
                    let selected = currentRecipe?.kind == "emoji" && currentRecipe?.value == emoji
                    Button {
                        Haptics.light()
                        selectedEmoji = emoji
                        avatarSpec = AvatarSpec(kind: "emoji", value: emoji, color: selectedColorKey)
                    } label: {
                        Text(emoji)
                            .font(.system(size: 21))
                            .frame(maxWidth: .infinity)
                            .frame(height: 38)
                            .background(
                                RoundedRectangle(cornerRadius: 9, style: .continuous)
                                    .fill(selected ? LeverTheme.surfaceInset : LeverTheme.surface)
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 9, style: .continuous)
                                            .strokeBorder(selected ? LeverTheme.inkPrimary.opacity(0.45) : LeverTheme.hairline, lineWidth: selected ? 1.2 : 0.5)
                                    )
                            )
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private var monogramSection: some View {
        HStack(spacing: 10) {
            Text(L("字母缩写", "Initials"))
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(LeverTheme.inkPrimary)
            Spacer()
            TextField(L("自动取首字母", "Auto initials"), text: Binding(
                get: { monogramText },
                set: { raw in
                    let clipped = String(raw.trimmingCharacters(in: .whitespacesAndNewlines).prefix(2)).uppercased()
                    monogramText = clipped
                    avatarSpec = AvatarSpec(kind: "monogram", value: clipped, color: selectedColorKey)
                }
            ))
            .font(.system(size: 15, weight: .semibold, design: .rounded))
            .multilineTextAlignment(.trailing)
            .textInputAutocapitalization(.characters)
            .autocorrectionDisabled()
            .frame(maxWidth: 150)
        }
        .padding(.horizontal, 14)
        .frame(height: 44)
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(LeverTheme.surface)
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                )
        )
    }

    private var photoUploadSection: some View {
        VStack(spacing: 12) {
            PhotosPicker(selection: $photoItem, matching: .images) {
                HStack(spacing: 8) {
                    if isUploadingImage {
                        ProgressView()
                            .controlSize(.small)
                    } else {
                        Image(systemName: "photo.on.rectangle.angled")
                            .font(.system(size: 15, weight: .medium))
                    }
                    Text(isUploadingImage ? L("正在上传头像…", "Uploading avatar…") : L("从相册选择图片", "Choose from Photos"))
                        .font(.system(size: 15, weight: .medium))
                }
                .foregroundStyle(LeverTheme.inkPrimary)
                .frame(maxWidth: .infinity)
                .frame(height: 44)
                .background(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(LeverTheme.surface)
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
                        )
                )
            }
            .buttonStyle(.plain)
            .disabled(isUploadingImage)
        }
    }

    private var colorSwatchSection: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 8) {
                Text(L("渐变", "Gradients"))
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 10), count: 8), spacing: 10) {
                    ForEach(DesktopAvatarPalette.orderedMeshKeys, id: \.self) { key in
                        swatchButton(for: key)
                    }
                }
            }

            VStack(alignment: .leading, spacing: 8) {
                Text(L("纯色", "Solid Colors"))
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 10), count: 8), spacing: 10) {
                    ForEach(DesktopAvatarPalette.orderedSolidKeys, id: \.self) { key in
                        swatchButton(for: key)
                    }
                }
            }
        }
    }

    private func swatchButton(for key: String) -> some View {
        let isSelected = selectedColorKey == key
        return Button {
            Haptics.light()
            selectedColorKey = key
            updateColorOnSpec(key)
        } label: {
            AvatarSwatchCircleView(colorKey: key, size: 30)
                .padding(3)
                .overlay(
                    Circle()
                        .strokeBorder(isSelected ? LeverTheme.inkPrimary : Color.clear, lineWidth: 1.8)
                )
        }
        .buttonStyle(.plain)
    }

    // MARK: - Helpers

    private func syncFromBinding() {
        guard let spec = avatarSpec, !spec.kind.isEmpty else {
            activeTab = "lucide"
            selectedColorKey = "gradient-prism"
            return
        }
        if let recipe = spec.recipe {
            if let color = recipe.color, !color.isEmpty {
                selectedColorKey = color
            }
            switch recipe.kind {
            case "lucide":
                activeTab = "lucide"
                if let v = recipe.value, !v.isEmpty { selectedLucide = v }
            case "emoji":
                activeTab = "emoji"
                if let v = recipe.value, !v.isEmpty { selectedEmoji = v }
            case "monogram":
                activeTab = "monogram"
                monogramText = recipe.value ?? ""
            default:
                activeTab = "lucide"
            }
            return
        }
        if let color = spec.color, !color.isEmpty {
            selectedColorKey = color
        }
        activeTab = spec.kind == "image" || spec.kind == "preset" ? "image" : "lucide"
    }

    private func applyNonImageChoiceIfNeeded() {
        switch activeTab {
        case "lucide":
            if currentRecipe?.kind != "lucide" {
                avatarSpec = AvatarSpec(kind: "lucide", value: selectedLucide, color: selectedColorKey)
            }
        case "emoji":
            if currentRecipe?.kind != "emoji" {
                avatarSpec = AvatarSpec(kind: "emoji", value: selectedEmoji, color: selectedColorKey)
            }
        case "monogram":
            if currentRecipe?.kind != "monogram" {
                avatarSpec = AvatarSpec(kind: "monogram", value: monogramText, color: selectedColorKey)
            }
        default:
            break
        }
    }

    private func updateColorOnSpec(_ newColor: String) {
        let kind = currentRecipe?.kind ?? activeTab
        switch kind {
        case "emoji":
            avatarSpec = AvatarSpec(kind: "emoji", value: selectedEmoji, color: newColor)
        case "monogram":
            avatarSpec = AvatarSpec(kind: "monogram", value: monogramText, color: newColor)
        default:
            avatarSpec = AvatarSpec(kind: "lucide", value: selectedLucide, color: newColor)
        }
    }

    @MainActor
    private func handleSelectedPhoto(_ item: PhotosPickerItem) async {
        uploadError = nil
        isUploadingImage = true
        defer {
            isUploadingImage = false
            photoItem = nil
        }
        do {
            guard let rawData = try await item.loadTransferable(type: Data.self),
                  let prepared = await Task.detached(priority: .userInitiated, operation: {
                      Self.prepareAvatarPayload(from: rawData)
                  }).value else {
                optimisticPreviewImage = nil
                uploadError = L("无法读取所选图片", "Unable to read selected image")
                return
            }
            optimisticPreviewImage = prepared.preview
            let uploadedSpec = try await store.uploadAvatarImage(deviceId: deviceId, imageData: prepared.data)
            if let imageId = uploadedSpec.value, imageId.count == 64 {
                store.media.storeAvatar(
                    data: prepared.data,
                    image: prepared.preview,
                    space: store.activeSpace?.id,
                    device: deviceId,
                    id: imageId
                )
            }
            Haptics.light()
            optimisticPreviewImage = nil
            avatarSpec = uploadedSpec
        } catch {
            optimisticPreviewImage = nil
            uploadError = error.localizedDescription
        }
    }

    private nonisolated static func prepareAvatarPayload(from rawData: Data) -> (data: Data, preview: UIImage)? {
        let maxDimension: CGFloat = 512
        let baseImage: UIImage? = {
            guard let source = CGImageSourceCreateWithData(rawData as CFData, [kCGImageSourceShouldCache: false] as CFDictionary) else {
                return UIImage(data: rawData)
            }
            let options: [CFString: Any] = [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceShouldCacheImmediately: true,
                kCGImageSourceThumbnailMaxPixelSize: 1024,
            ]
            if let cgThumb = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) {
                return UIImage(cgImage: cgThumb)
            }
            return UIImage(data: rawData)
        }()
        guard let image = baseImage, image.size.width > 0, image.size.height > 0 else {
            return nil
        }
        let side = min(image.size.width, image.size.height)
        let targetSide = max(1, min(maxDimension, floor(side)))
        let scale = targetSide / side
        let drawSize = CGSize(width: image.size.width * scale, height: image.size.height * scale)
        let origin = CGPoint(x: (targetSide - drawSize.width) / 2, y: (targetSide - drawSize.height) / 2)
        let alphaInfo = image.cgImage?.alphaInfo
        let hasAlpha = alphaInfo == .first || alphaInfo == .last || alphaInfo == .premultipliedFirst || alphaInfo == .premultipliedLast || alphaInfo == .alphaOnly
        let format = UIGraphicsImageRendererFormat.default()
        format.scale = 1.0
        format.opaque = !hasAlpha
        let square = UIGraphicsImageRenderer(size: CGSize(width: targetSide, height: targetSide), format: format).image { _ in
            image.draw(in: CGRect(origin: origin, size: drawSize))
        }
        if hasAlpha, let png = square.pngData(), !png.isEmpty, png.count <= 400_000 {
            return (png, square)
        }
        var quality: CGFloat = 0.84
        while quality > 0.4 {
            if let jpeg = square.jpegData(compressionQuality: quality), jpeg.count <= 250_000 {
                return (jpeg, square)
            }
            quality -= 0.14
        }
        guard let fallback = square.jpegData(compressionQuality: 0.4), !fallback.isEmpty else {
            return nil
        }
        return (fallback, square)
    }
}

private struct AvatarSwatchCircleView: View {
    let colorKey: String
    let size: CGFloat

    var body: some View {
        ZStack {
            if let mesh = DesktopAvatarPalette.meshes[colorKey] {
                LinearGradient(colors: mesh.base, startPoint: mesh.start, endPoint: mesh.end)
                RadialGradient(
                    colors: [mesh.glowA.0, mesh.glowA.0.opacity(0)],
                    center: mesh.glowA.1,
                    startRadius: 0,
                    endRadius: size * 0.85
                )
                RadialGradient(
                    colors: [mesh.glowB.0, mesh.glowB.0.opacity(0)],
                    center: mesh.glowB.1,
                    startRadius: 0,
                    endRadius: size * 0.85
                )
            } else if let solid = DesktopAvatarPalette.solids[colorKey] {
                solid.bg
            }
        }
        .frame(width: size, height: size)
        .clipShape(Circle())
        .overlay(
            Circle()
                .strokeBorder(Color.primary.opacity(0.10), lineWidth: 0.5)
        )
    }
}
