import Foundation
import UserNotifications

final class NotificationService: UNNotificationServiceExtension {
    private var contentHandler: ((UNNotificationContent) -> Void)?
    private var bestAttemptContent: UNMutableNotificationContent?

    override func didReceive(
        _ request: UNNotificationRequest,
        withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void
    ) {
        self.contentHandler = contentHandler
        guard let content = request.content.mutableCopy() as? UNMutableNotificationContent else {
            contentHandler(request.content)
            return
        }
        bestAttemptContent = content

        if let payload = content.userInfo["lever"] as? String,
           let notice = LeverPushCrypto.decryptNotice(payload: payload) {
            let mode = LeverPushCrypto.readDisplayMode()
            let formatted = LeverPushCrypto.formatAlert(for: notice, displayMode: mode)
            content.title = formatted.title
            content.subtitle = formatted.subtitle
            content.body = formatted.body
            content.threadIdentifier = formatted.threadIdentifier
            content.categoryIdentifier = formatted.categoryIdentifier
            if notice.kind == "request" || notice.kind == "failure" {
                content.interruptionLevel = .timeSensitive
            } else {
                content.interruptionLevel = .active
            }
        }
        contentHandler(content)
    }

    override func serviceExtensionTimeWillExpire() {
        if let contentHandler, let bestAttemptContent {
            contentHandler(bestAttemptContent)
        }
    }
}
