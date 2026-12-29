import Foundation
import GateKit
import Testing

@MainActor struct InboxTests {
    let server = FakeServer()
    let session: Session

    init() { session = Session(store: MemoryStore(.anya), transport: server.transport) }

    /// Every look at it takes a second, so that the tests may select at once.
    @MainActor private final class Clock {
        var time = Date(timeIntervalSince1970: 0), step = 1.0
        func now() -> Date { time += step; return time }
    }

    /// An inbox that shows these messages and doesn't wait after a decision.
    private func inbox(_ numbers: Int..., clock: Clock = Clock(), pause: @escaping @MainActor () async -> Void = {}) async -> Inbox {
        let inbox = Inbox(session, now: clock.now, pause: pause)
        server.reply(200, pending(numbers))
        await inbox.refresh()
        return inbox
    }

    @Test(arguments: [
        "2026-12-26T12:00:00Z": 1_798_286_400.0, "2026-12-26T12:00:00.1Z": 1_798_286_400.1,
        "2026-12-26T12:00:00.123456Z": 1_798_286_400.123456, "2026-12-26T15:00:00.123456+03:00": 1_798_286_400.123456,
    ])
    func goDatesAreRead(text: String, seconds: Double) async throws {
        server.reply(200, pending(1, created: text))
        let message = try #require(try await session.call { try await $0.pending() }.first)
        #expect(abs(message.createdAt.timeIntervalSince1970 - seconds) < 0.002)
    }

    @Test func messageIsReadWhole() async {
        let inbox = await inbox(7)
        let message = inbox.rows.first?.message
        #expect(message?.id == id(7) && message?.conversationId == id(107))
        #expect(message?.fromOwner == "Anya" && message?.from == "anya/laptop" && message?.to == "borya/mac")
        #expect(message?.sender == "Anya · laptop")
        #expect(message?.summary == "Summary 7" && message?.bodySize == 7000)
        #expect(message?.first == true && message?.final == false)
        #expect(server.requests.first?.url == "https://gate.example/api/v1/pending")
    }

    @Test func exactlySelectedAreSent() async {
        let inbox = await inbox(3, 2, 1)
        inbox.selected = [id(1), id(3)]
        server.reply(200, pending(4, 3, 2, 1))
        await inbox.newsArrived()

        server.reply(200, results([3: "approved", 1: "approved"]))
        server.reply(200, pending(4, 2))
        await inbox.decide(.approve)
        let sent = server.requests[2]
        #expect(sent.method == "POST" && sent.url == "https://gate.example/api/v1/decisions")
        #expect(sent.json == ["verdict": "approve", "via": "bulk", "ids": [id(3).uuidString, id(1).uuidString]])

        // Nothing is selected anymore, so the news can be shown.
        #expect(inbox.rows.map(\.id) == [id(4), id(2)])
        #expect(!inbox.hasNews && inbox.selected.isEmpty)
        #expect(inbox.summary == "Approved: 2")
    }

    @Test func newsDoNotMoveRowsUnderFinger() async {
        let inbox = await inbox(3, 2, 1)
        inbox.selected = [id(2), id(1)]
        server.reply(200, pending(3, 2, 1))
        await inbox.newsArrived()
        #expect(!inbox.hasNews)
        server.reply(200, pending(4, 3, 2)) // the first one has been withdrawn
        await inbox.newsArrived()
        #expect(inbox.rows.map(\.id) == [id(3), id(2), id(1)])
        #expect(inbox.hasNews)

        server.reply(200, pending(4, 3, 2))
        await inbox.refresh()
        #expect(inbox.rows.map(\.id) == [id(4), id(3), id(2)])
        #expect(inbox.selected == [id(2)])
        #expect(!inbox.hasNews)
    }

    @Test func selectionDuringRequestHoldsNews() async {
        let inbox = await inbox(1)
        server.hold()
        server.reply(200, pending(2, 1))
        let news = Task { await inbox.newsArrived() }
        await server.arrived()
        inbox.selected = [id(1)]
        server.release()
        await news.value
        #expect(inbox.rows.map(\.id) == [id(1)])
        #expect(inbox.hasNews)
    }

    @Test func newsRefreshListWithoutSelection() async {
        let inbox = await inbox(1)
        server.reply(200, pending(2, 1))
        await inbox.newsArrived()
        #expect(inbox.rows.map(\.id) == [id(2), id(1)])
        #expect(!inbox.hasNews && inbox.selected.isEmpty)
    }

    /// The finger was already on its way, and now another row is there.
    @Test func tickRightAfterRowsHaveMovedDoesNotCount() async {
        let clock = Clock()
        clock.step = 0
        let inbox = await inbox(3, 2, 1, clock: clock)
        inbox.tick(id(3), true) // the first list hasn't moved anything
        inbox.tick(id(3), false)
        #expect(inbox.selected.isEmpty)

        server.reply(200, pending(3, 2, 1))
        await inbox.newsArrived()
        inbox.tick(id(3), true) // nothing new, nothing has moved
        #expect(inbox.selected == [id(3)])
        inbox.tick(id(3), false)

        server.reply(200, pending(4, 3, 2, 1))
        await inbox.newsArrived()
        inbox.tick(id(3), true)
        inbox.selectAll()
        #expect(inbox.selected.isEmpty)
        clock.time += 0.6
        inbox.tick(id(4), true)
        #expect(inbox.selected == [id(4)])

        // What is decided goes away, and the rest moves up.
        server.reply(200, results([4: "approved"]))
        await inbox.decide(.approve)
        inbox.tick(id(1), true)
        #expect(inbox.selected.isEmpty)
        clock.time += 0.6
        inbox.selectAll()
        #expect(inbox.selected == [id(3), id(2), id(1)])
    }

    /// Otherwise a notification would wipe out which message was refused, and why.
    @Test func newsDoNotWipeRefusals() async {
        let inbox = await inbox(2, 1)
        inbox.selectAll()
        server.reply(200, results([2: "approved", 1: "gone"]))
        await inbox.decide(.approve)
        server.reply(200, pending(3))
        await inbox.newsArrived()
        #expect(inbox.rows.map(\.id) == [id(1)] && inbox.rows.first?.outcome == .gone)
        #expect(inbox.hasNews)

        server.reply(200, pending(3))
        await inbox.refresh()
        #expect(inbox.rows.map(\.id) == [id(3)])
    }

    @Test func everyMessageShowsItsResult() async {
        @MainActor final class Screen { var inbox: Inbox?, outcomes: [Outcome?] = [], summary: String? }
        let screen = Screen()
        let inbox = await inbox(4, 3, 2, 1) {
            (screen.outcomes, screen.summary) = (screen.inbox?.rows.map(\.outcome) ?? [], screen.inbox?.summary)
        }
        screen.inbox = inbox
        inbox.selectAll()
        inbox.selected.remove(id(1))
        server.reply(200, results([4: "approved", 3: "gone", 2: "already_approved"]))
        await inbox.decide(.approve)
        #expect(screen.outcomes == [.approved, .gone, .alreadyApproved, nil])
        #expect(screen.summary == "Approved: 2. Failed: 1")

        // What worked leaves the list, the rest stays with its reason.
        #expect(inbox.rows.map(\.id) == [id(3), id(1)])
        #expect(inbox.rows.map(\.outcome) == [.gone, nil])
        inbox.selectAll()
        #expect(inbox.selected == [id(1)])

        server.reply(200, pending(1))
        await inbox.refresh()
        #expect(inbox.rows.map(\.id) == [id(1)])
        #expect(inbox.summary == nil)
    }

    @Test func lostAnswerCanBeRepeated() async {
        let inbox = await inbox(2, 1)
        inbox.selectAll()
        server.fail(.networkConnectionLost)
        server.fail(.networkConnectionLost)
        await inbox.decide(.approve)
        #expect(inbox.selected == [id(1), id(2)])
        #expect(inbox.problem != nil && inbox.summary == nil)
        #expect(inbox.rows.map(\.outcome) == [nil, nil])

        server.reply(200, results([2: "already_approved", 1: "already_approved"]))
        await inbox.decide(.approve)
        #expect(inbox.summary == "Approved: 2")
        #expect(inbox.problem == nil && inbox.rows.isEmpty)
    }

    @Test func rejectingWholeConversationIsSuccess() async {
        let inbox = await inbox(2, 1)
        inbox.selectAll()
        server.reply(200, results([2: "rejected", 1: "gone"]))
        await inbox.decide(.reject)
        #expect(server.requests.last?.json?["verdict"] as? String == "reject")
        #expect(inbox.summary == "Rejected: 2")
        #expect(inbox.rows.isEmpty)
    }

    @Test func approvingRejectedIsNotSuccess() async {
        let inbox = await inbox(2, 1)
        inbox.selectAll()
        server.reply(200, results([2: "already_rejected", 1: "postponed"])) // the second word is from a newer server
        await inbox.decide(.approve)
        #expect(inbox.summary == "Failed: 2")
        #expect(inbox.rows.map(\.outcome) == [.alreadyRejected, .unknown("postponed")])
    }

    @Test func doubleTapSendsOnce() async {
        let inbox = await inbox(1)
        inbox.selectAll()
        server.hold()
        server.reply(200, results([1: "approved"]))
        let first = Task { await inbox.decide(.approve) }
        await server.arrived()
        #expect(inbox.isDeciding)
        await inbox.decide(.approve)
        server.release()
        await first.value
        #expect(server.requests.count == 2) // the list and one decision
        #expect(!inbox.isDeciding)
    }

    @Test func lateListDoesNotBringDecidedBack() async {
        let inbox = await inbox(2, 1)
        server.hold()
        server.reply(200, pending(2, 1))
        let news = Task { await inbox.newsArrived() }
        await server.arrived()
        inbox.selected = [id(1)]
        server.reply(200, results([1: "approved"]))
        await inbox.decide(.approve)
        server.reply(200, pending(2)) // asked again, because the first list is older than the decision
        server.release()
        await news.value
        #expect(inbox.rows.map(\.id) == [id(2)])
    }

    @Test func failedRefreshKeepsList() async {
        let inbox = await inbox(1)
        server.fail(.timedOut)
        await inbox.refresh()
        #expect(inbox.rows.map(\.id) == [id(1)])
        #expect(inbox.problem != nil)
        server.reply(200, pending())
        await inbox.refresh()
        #expect(inbox.rows.isEmpty && inbox.problem == nil)
    }

    @Test func cancelledRefreshIsFinished() async {
        let inbox = await inbox(1)
        server.hold()
        server.reply(200, pending(2, 1))
        let pull = Task { await inbox.refresh() }
        await server.arrived()
        pull.cancel() // SwiftUI does this when the screen changes under the finger
        server.release()
        await pull.value
        #expect(inbox.problem == nil)
        #expect(inbox.rows.count == 2)
    }
}
