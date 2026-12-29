import GateKit
import UserNotifications

/// Asks gate for the summary, because Apple gets only the id of the message.
/// When that doesn't work, the notification stays as it came, without buttons.
final class NotificationService: UNNotificationServiceExtension {
    override func didReceive(_ request: UNNotificationRequest, withContentHandler show: @escaping (UNNotificationContent) -> Void) {
        nonisolated(unsafe) let (content, show) = (request.content, show)
        Task { show(await filled(content) ?? content) }
    }
}

private func filled(_ content: UNNotificationContent) async -> UNNotificationContent? {
    guard let id = messageID(in: content.userInfo), let login = try? KeychainStore().load(),
          let pending = try? await Client(login, transport: network).pending(),
          let filled = content.mutableCopy() as? UNMutableNotificationContent
    else { return nil }
    let notice = notice(about: id, in: pending)
    (filled.title, filled.body, filled.badge) = (notice.title, notice.body, notice.badge as NSNumber)
    if let thread = notice.thread { filled.threadIdentifier = thread }
    if notice.hasActions { filled.categoryIdentifier = messageCategory }
    return filled
}
