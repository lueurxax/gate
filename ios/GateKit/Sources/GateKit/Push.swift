import Foundation
import UserNotifications

/// The category of notifications about messages that wait.
public let messageCategory = "MESSAGE"

/// The buttons of such a notification. Nobody can decide on a locked phone.
public var messageButtons: [UNNotificationAction] {
    [
        UNNotificationAction(identifier: Verdict.approve.rawValue, title: "Approve", options: .authenticationRequired),
        UNNotificationAction( // the app asks before a rejection
            identifier: Verdict.reject.rawValue, title: "Reject", options: [.authenticationRequired, .destructive, .foreground]),
    ]
}

/// What to tell the person when notifications don't come at once, or nil. iOS
/// itself offers the scheduled summary, in the question whether to allow them.
public func notificationProblem(_ status: UNAuthorizationStatus, scheduled: UNNotificationSetting) -> String? {
    if status == .denied { return "Notifications are off. Turn them on in Settings" }
    if scheduled == .enabled { return "Notifications arrive in a scheduled summary, not at once. Change this in Settings" }
    return nil
}

/// Only the id of the message goes through Apple.
public func messageID(in userInfo: [AnyHashable: Any]) -> UUID? {
    (userInfo["message_id"] as? String).flatMap(UUID.init)
}

/// What a notification says.
public struct Notice: Equatable, Sendable {
    public let title, body: String, thread: String?, badge: Int, hasActions: Bool
}

/// Finds the text for a notification in the list of messages that wait.
public func notice(about id: UUID, in pending: [PendingMessage]) -> Notice {
    guard let message = pending.first(where: { $0.id == id }) else {
        return Notice(title: "", body: "This message has already been decided or withdrawn", thread: nil, badge: pending.count, hasActions: false)
    }
    return Notice(
        title: message.sender, body: message.summary, thread: message.conversationId.uuidString,
        badge: pending.count, hasActions: true)
}

/// Approves a message from its notification. Returns what to tell the person,
/// or nil when it worked: then there is nothing to say.
@MainActor public func approveFromPush(_ id: UUID, _ session: Session) async -> String? {
    let reason: String
    do {
        let outcome = try await session.call { try await $0.decide(.approve, via: .push, ids: [id])[id] } ?? .unknown("")
        if outcome.fulfills(.approve) { return nil }
        reason = switch outcome {
        case .gone: "the conversation is closed or has expired."
        case .rejected, .alreadyRejected: "the message has already been rejected."
        case .notFound: "the message was not found."
        default: "\(outcome.text)."
        }
    } catch .unreachable {
        reason = "the server doesn't answer. Check your Inbox." // it may have worked, only the answer is lost
    } catch {
        reason = error.text
    }
    return "Couldn't approve: \(reason.prefix(1).lowercased())\(reason.dropFirst())"
}

extension Client {
    /// Tells the server where to send notifications for this phone: "apns" or
    /// "apns-sandbox", and the token that the service has given to the app.
    public func registerPush(service: String, token: Data) async throws(GateError) {
        let hex = token.map { String(format: "%02x", $0) }.joined()
        try await tell("PUT", "api/v1/push", ["service": service, "token": hex])
    }
}

/// The messages that waited at one moment.
public struct Waiting: Equatable, Sendable {
    public internal(set) var ids: Set<UUID>
    private let asOf: Date

    /// The moment is the one before the server was asked.
    public init(_ messages: [PendingMessage], asOf: Date) {
        (ids, self.asOf) = (Set(messages.map(\.id)), asOf)
    }

    /// Whether a notification about this message is out of date. One that has
    /// come later may be about a message that the list doesn't have yet.
    public func isOver(_ id: UUID, shown: Date) -> Bool {
        !ids.contains(id) && shown < asOf
    }
}
