import GateKit
import SwiftUI
import UserNotifications

/// A message that the person wants to see.
struct Opened: Hashable {
    let id: UUID
    var isToReject = false // "Reject" is already pressed, only the question is left
}

/// Gets the notifications and what the person does with them. For "Approve"
/// the system starts the app in the background, without its screens.
///
/// Nothing here may keep the screens waiting: after a restart of the phone the
/// service for notifications can be silent for a minute.
@Observable final class Notifications: NSObject, UIApplicationDelegate {
    let session = Session(store: KeychainStore(), transport: network)
    var opened: Opened? // waits until the screens are there
    private(set) var arrivals = 0 // while the app is open
    private(set) var problem: String? // why they don't come at once

    func application(_ application: UIApplication, didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        Task.detached {
            UNUserNotificationCenter.current().setNotificationCategories([UNNotificationCategory(
                identifier: messageCategory, actions: messageButtons, intentIdentifiers: [],
                hiddenPreviewsBodyPlaceholder: "New message to approve"
            )])
        }
        return true
    }

    /// Asks the person for the permission, once, and the system for the token.
    /// The token comes without the permission too, so notifications start to
    /// work as soon as they are turned on in the settings.
    func start() {
        UIApplication.shared.registerForRemoteNotifications()
        Task {
            problem = await Task.detached {
                let center = UNUserNotificationCenter.current()
                _ = try? await center.requestAuthorization(options: [.alert, .badge, .sound])
                let settings = await center.notificationSettings()
                return notificationProblem(settings.authorizationStatus, scheduled: settings.scheduledDeliverySetting)
            }.value
        }
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken token: Data) {
        #if DEBUG
        let service = "apns-sandbox"
        #else
        let service = "apns"
        #endif
        // Nobody has to know when it doesn't work: the server may have no key
        // for notifications, and after a lost connection the next start helps.
        Task { try? await session.call { try await $0.registerPush(service: service, token: token) } }
    }

    /// Removes notifications about messages that don't wait anymore and
    /// corrects the number on the icon. The news about failed approvals stays:
    /// the person may not have read it yet.
    nonisolated func tidy(_ waiting: Waiting) async {
        let center = UNUserNotificationCenter.current()
        let over = await center.deliveredNotifications().filter { notification in
            guard notification.request.trigger is UNPushNotificationTrigger,
                  let id = messageID(in: notification.request.content.userInfo) else { return false }
            return waiting.isOver(id, shown: notification.date)
        }
        guard !Task.isCancelled else { return } // there is newer knowledge
        center.removeDeliveredNotifications(withIdentifiers: over.map(\.request.identifier))
        try? await center.setBadgeCount(waiting.ids.count)
    }

    private func approve(_ id: UUID, _ notification: UNNotificationContent) async {
        if let problem = await approveFromPush(id, session) {
            let told = UNMutableNotificationContent()
            (told.title, told.subtitle, told.body) = (notification.title, notification.body, problem)
            (told.userInfo, told.sound) = (notification.userInfo, .default) // a tap opens the message
            try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: UUID().uuidString, content: told, trigger: nil))
        } else {
            let asked = Date.now
            if let pending = try? await session.call({ try await $0.pending() }) { await tidy(Waiting(pending, asOf: asked)) }
        }
        arrivals += 1 // the list may be on the screen
    }
}

/// The variants with completion handlers: the async ones don't build in Swift 6.
extension Notifications: UNUserNotificationCenterDelegate {
    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, willPresent notification: UNNotification,
        withCompletionHandler show: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        show([.banner, .list, .sound, .badge])
        Task { @MainActor in arrivals += 1 }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
        withCompletionHandler done: @escaping () -> Void
    ) {
        let verdict = Verdict(rawValue: response.actionIdentifier) // none when the notification itself was tapped
        nonisolated(unsafe) let (content, done) = (response.notification.request.content, done)
        Task { @MainActor in
            if let id = messageID(in: content.userInfo) {
                if verdict == .approve {
                    await approve(id, content)
                } else {
                    opened = Opened(id: id, isToReject: verdict == .reject)
                }
            }
            done() // from now on the system may stop the app
        }
    }
}
