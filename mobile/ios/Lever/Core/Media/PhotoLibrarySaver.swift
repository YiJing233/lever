import Foundation
import Photos

enum PhotoLibrarySaverError: LocalizedError {
    case accessDenied

    var errorDescription: String? {
        switch self {
        case .accessDenied:
            return L(
                "未获得相册写入权限，请在「系统设置 → Lever → 照片」中允许添加照片",
                "Photo Library access is denied. Allow adding photos in Settings → Lever → Photos."
            )
        }
    }
}

enum PhotoLibrarySaver {
    static func save(fileURL: URL, isVideo: Bool = false) async throws {
        var status = PHPhotoLibrary.authorizationStatus(for: .addOnly)
        if status == .notDetermined {
            status = await PHPhotoLibrary.requestAuthorization(for: .addOnly)
        }
        guard status == .authorized || status == .limited else {
            throw PhotoLibrarySaverError.accessDenied
        }
        let resourceType: PHAssetResourceType = isVideo ? .video : .photo
        try await PHPhotoLibrary.shared().performChanges {
            PHAssetCreationRequest.forAsset().addResource(with: resourceType, fileURL: fileURL, options: nil)
        }
    }
}
