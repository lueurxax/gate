import Foundation
import GateKit
import Testing
import UserNotifications

@MainActor struct PushTests {
    let server = FakeServer()
    let session: Session

    init() { session = Session(store: MemoryStore(.anya), transport: server.transport) }

    private func messages(_ numbers: Int...) async throws -> [PendingMessage] {
        server.reply(200, pending(numbers))
        return try await session.call { try await $0.pending() }
    }

    @Test func noticeShowsSummary() async throws {
        let notice = notice(about: id(2), in: try await messages(3, 2, 1))
        #expect(notice.title == "Anya · laptop" && notice.body == "Summary 2")
        #expect(notice.thread == id(102).uuidString) // the conversation
        #expect(notice.badge == 3)
        #expect(notice.hasActions)
    }

    @Test func decidedMessageHasNoButtons() async throws {
        let notice = notice(about: id(9), in: try await messages(3, 2))
        #expect(notice.title.isEmpty && notice.body == "This message has already been decided or withdrawn")
        #expect(notice.badge == 2)
        #expect(!notice.hasActions)
    }

    @Test func buttonsNeedUnlockedPhone() {
        #expect(messageButtons.map(\.title) == ["Approve", "Reject"])
        #expect(messageButtons.map { Verdict(rawValue: $0.identifier) } == [.approve, .reject])
        #expect(messageButtons.allSatisfy { $0.options.contains(.authenticationRequired) })
        // Only a rejection opens the app, because it asks first.
        #expect(messageButtons.map { $0.options.contains(.foreground) } == [false, true])
    }

    /// Without this the person waits for a notification that iOS holds back.
    @Test func tellsWhenNotificationsAreLate() {
        #expect(notificationProblem(.authorized, scheduled: .disabled) == nil)
        #expect(notificationProblem(.notDetermined, scheduled: .notSupported) == nil)
        #expect(notificationProblem(.denied, scheduled: .enabled) == "Notifications are off. Turn them on in Settings")
        #expect(notificationProblem(.authorized, scheduled: .enabled) == "Notifications arrive in a scheduled summary, not at once. Change this in Settings")
    }

    @Test(arguments: ["approved", "already_approved"])
    func successIsSilent(outcome: String) async {
        server.reply(200, results([1: outcome]))
        #expect(await approveFromPush(id(1), session) == nil)
        #expect(server.requests.first?.url == "https://gate.example/api/v1/decisions")
        #expect(server.requests.first?.json == ["verdict": "approve", "via": "push", "ids": [id(1).uuidString]])
    }

    /// While the app sleeps, its connection dies without notice, and only the
    /// next request finds out.
    @Test func decisionIsRepeatedOnDeadConnection() async {
        server.fail(.networkConnectionLost)
        server.reply(200, results([1: "approved"]))
        #expect(await approveFromPush(id(1), session) == nil)
        #expect(server.requests.count == 2)
        #expect(server.requests.first?.json == server.requests.last?.json)
        // iOS gives a button of a notification 30 seconds, and a failure has to be told in them.
        #expect(server.requests.map(\.timeout).reduce(0, +) <= 25)

        // An answer is an answer.
        server.reply(500, #"{"error":{"code":"internal","message":"Something went wrong on the server. Try again."}}"#)
        #expect(await approveFromPush(id(1), session) == "Couldn't approve: something went wrong on the server. Try again.")
        #expect(server.requests.count == 3)
    }

    @Test func failedDecisionIsTold() async {
        server.fail(.notConnectedToInternet)
        server.fail(.notConnectedToInternet)
        #expect(await approveFromPush(id(1), session) == "Couldn't approve: the server doesn't answer. Check your Inbox.")
        let refusals = [
            "gone": "Couldn't approve: the conversation is closed or has expired.",
            "already_rejected": "Couldn't approve: the message has already been rejected.",
            "not_found": "Couldn't approve: the message was not found.",
            "surprise": "Couldn't approve: unknown answer from the server: surprise.",
        ]
        for (outcome, text) in refusals {
            server.reply(200, results([1: outcome]))
            #expect(await approveFromPush(id(1), session) == text)
        }
        server.reply(429, #"{"error":{"code":"rate_limited","message":"Too many requests. Wait a moment."}}"#)
        #expect(await approveFromPush(id(1), session) == "Couldn't approve: too many requests. Wait a moment.")
        server.reply(401, unauthorized)
        #expect(await approveFromPush(id(1), session) == "Couldn't approve: this login no longer works. Ask for a new invite.")
        #expect(session.state == .expired(.anya)) // the app will ask for a new invite
    }

    @Test func pushTokenGoesAsHex() async throws {
        server.reply(204, "")
        try await session.call { try await $0.registerPush(service: "apns-sandbox", token: Data([0x00, 0xff, 0x0a])) }
        let sent = try #require(server.requests.first)
        #expect(sent.method == "PUT" && sent.url == "https://gate.example/api/v1/push" && sent.token == "Bearer gtp_old")
        #expect(sent.json == ["service": "apns-sandbox", "token": "00ff0a"])
    }

    @Test func pushSaysWhichMessage() {
        #expect(messageID(in: ["aps": ["alert": "…"], "message_id": "00000000-0000-0000-0000-000000000007"]) == id(7))
        #expect(messageID(in: ["aps": ["alert": "New login"]]) == nil)
        #expect(messageID(in: ["message_id": "seven"]) == nil)
    }

    /// A message may arrive while the list is on its way: the list doesn't have
    /// it, but its notification has to stay.
    @Test func onlyOldNotificationsAreRemoved() async throws {
        let asked = Date.now
        let waiting = Waiting(try await messages(2, 1), asOf: asked)
        #expect(!waiting.isOver(id(1), shown: asked - 60))
        #expect(waiting.isOver(id(3), shown: asked - 60))
        #expect(!waiting.isOver(id(3), shown: asked + 1))
    }

    @Test func inboxKnowsWhatWaits() async {
        let inbox = Inbox(session, pause: {})
        #expect(inbox.waiting == nil) // until the server has answered, nobody knows
        let before = Date.now - 1
        server.reply(200, pending(4, 3, 2, 1))
        server.hold()
        let refresh = Task { await inbox.refresh() }
        await server.arrived()
        let meanwhile = Date.now
        server.release()
        await refresh.value
        #expect(inbox.waiting?.ids == [id(1), id(2), id(3), id(4)])
        #expect(inbox.waiting?.isOver(id(9), shown: before) == true)
        #expect(inbox.waiting?.isOver(id(9), shown: meanwhile) == false)

        // A new message waits too, although the list doesn't show it yet.
        inbox.selected = [id(1), id(2)]
        server.reply(200, pending(5, 4, 3, 2, 1))
        await inbox.newsArrived()
        #expect(inbox.hasNews && inbox.waiting?.ids.count == 5)

        server.reply(200, results([1: "approved", 2: "surprise"]))
        await inbox.decide(.approve)
        #expect(inbox.waiting?.ids == [id(2), id(3), id(4), id(5)])
        inbox.decided(id(3), .approve)
        #expect(inbox.waiting?.ids == [id(2), id(4), id(5)])
    }
}
