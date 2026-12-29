import Foundation
import GateKit
import Testing

struct PiecesTests {
    @Test(arguments: [
        String(repeating: "x", count: 256 << 10),
        String(repeating: "a word and another word ", count: 5000),
        String(repeating: "\n", count: 5000),
        String(repeating: "👨‍👩‍👧‍👦", count: 4001),
        String(repeating: "line\r\n\r\n", count: 3000),
        "short", "",
    ])
    func keepWholeText(text: String) {
        let parts = pieces(of: text)
        #expect(parts.joined().utf8.elementsEqual(text.utf8))
        #expect(parts.allSatisfy { (1...2000).contains($0.count) })
    }

    @Test func endWhereLinesOrWordsEnd() {
        let lines = pieces(of: "one\ntwo\nthree four\nfive", limit: 8)
        #expect(lines == ["one\ntwo\n", "three ", "four\n", "five"])
        #expect(pieces(of: "αβγδεζηθ", limit: 3) == ["αβγ", "δεζ", "ηθ"]) // letters are counted, not bytes
    }
}

@MainActor struct OpenMessageTests {
    let server = FakeServer()
    let session: Session
    let whole = #"""
        {"id":"\#(id(1))","conversation_id":"\#(id(101))","from_owner":"Anya","from":"anya/laptop","to":"borya/mac",
        "summary":"One more","body_size":1,"final":true,"first":false,"created_at":"2026-12-26T12:00:00Z","body":"text\n","earlier":[
        {"from":"borya/mac","summary":"Schema","body":"before","state":"read","final":false,"created_at":"2026-12-26T11:00:00.5Z"}]}
        """#

    init() { session = Session(store: MemoryStore(.anya), transport: server.transport) }

    private func opened() async -> OpenMessage {
        let message = OpenMessage(id(1), session)
        server.reply(200, whole)
        await message.load()
        return message
    }

    @Test func wholeMessageIsRead() async throws {
        let message = await opened()
        guard case .shown(let detail) = message.state else { return #expect(Bool(false), "\(message.state)") }
        #expect(server.requests.first?.url.lowercased() == "https://gate.example/api/v1/pending/\(id(1))".lowercased())
        #expect(detail.message.id == id(1) && detail.message.summary == "One more" && detail.message.final)
        #expect(detail.body == "text\n")
        let earlier = try #require(detail.earlier.first)
        #expect(earlier.from == "borya/mac" && earlier.summary == "Schema" && earlier.body == "before" && earlier.state == "read")
        #expect(earlier.createdAt == Date(timeIntervalSince1970: 1_798_282_800.5))
    }

    @Test func decidedMessageSaysSo() async {
        let message = OpenMessage(id(1), session)
        server.reply(404, #"{"error":{"code":"not_found","message":"Not found. It may have been decided or deleted already."}}"#)
        await message.load()
        guard case .notPending = message.state else { return #expect(Bool(false), "\(message.state)") }
    }

    @Test func failedLoadCanBeRepeated() async {
        let message = OpenMessage(id(1), session)
        server.reply(502, "<html>Bad Gateway</html>")
        await message.load()
        guard case .failed = message.state else { return #expect(Bool(false), "\(message.state)") }
        server.reply(200, whole)
        await message.load()
        guard case .shown = message.state else { return #expect(Bool(false), "\(message.state)") }
    }

    @Test func decisionIsSentAsSingle() async {
        let message = await opened()
        server.reply(200, results([1: "approved"]))
        #expect(await message.decide(.approve))
        #expect(server.requests.last?.json == ["verdict": "approve", "via": "single", "ids": [id(1).uuidString]])
        #expect(message.problem == nil)
    }

    @Test func approvingWithdrawnExplains() async {
        let message = await opened()
        server.reply(200, results([1: "gone"]))
        #expect(await message.decide(.approve) == false)
        #expect(message.problem == "Conversation closed or expired")
    }

    @Test func lostDecisionCanBeRepeated() async {
        let message = await opened()
        server.fail(.networkConnectionLost)
        server.fail(.networkConnectionLost)
        #expect(await message.decide(.reject) == false)
        #expect(message.problem != nil)
        server.reply(200, results([1: "already_rejected"]))
        #expect(await message.decide(.reject))
        #expect(message.problem == nil && !message.isDeciding)
    }

    @Test func doubleTapSendsOnce() async {
        let message = await opened()
        server.hold()
        server.reply(200, results([1: "approved"]))
        let first = Task { await message.decide(.approve) }
        await server.arrived()
        #expect(message.isDeciding)
        #expect(await message.decide(.approve) == false)
        server.release()
        #expect(await first.value)
        #expect(server.requests.count == 2) // the message and one decision
    }

    @Test func decidedAloneLeavesList() async {
        let inbox = Inbox(session, pause: {})
        server.reply(200, pending(3, 2, 1))
        await inbox.refresh()
        inbox.selected = [id(1), id(2)]
        inbox.decided(id(1), .approve)
        #expect(inbox.rows.map(\.id) == [id(3), id(2)])
        #expect(inbox.selected == [id(2)])
        #expect(inbox.summary == "Approved: 1")
        let before = inbox.decisions
        inbox.decided(id(4), .approve) // the same words, but it has to be seen that something has happened
        #expect(inbox.summary == "Approved: 1" && inbox.decisions != before)
        inbox.decided(id(3), nil) // it turned out that somebody else has decided
        #expect(inbox.rows.map(\.id) == [id(2)])
        #expect(inbox.summary == nil)
    }
}
