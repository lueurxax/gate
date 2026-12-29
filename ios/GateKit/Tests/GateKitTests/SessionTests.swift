import Foundation
import GateKit
import Testing

@MainActor struct SessionTests {
    let server = FakeServer()
    let link = "gate://join?server=https%3A%2F%2Fnew.example&code=gti_abc"
    let new = Login(server: URL(string: "https://new.example")!, token: "gtp_new", name: "Borya")

    @Test func nothingIsSentBeforeConsent() async throws {
        let session = Session(store: MemoryStore(), transport: server.transport)
        session.open(link)
        try await Task.sleep(for: .milliseconds(50))
        #expect(session.invite?.server.absoluteString == "https://new.example")
        #expect(session.state == .signedOut)
        #expect(server.requests.isEmpty)

        session.decline()
        #expect(session.invite == nil)
        await session.join()
        #expect(server.requests.isEmpty)
    }

    @Test func joinSendsCodeAndPlatform() async throws {
        let store = MemoryStore()
        let session = Session(store: store, transport: server.transport)
        session.open(link)
        server.reply(200, #"{"token":"gtp_new","name":"Borya"}"#)
        await session.join()

        let sent = try #require(server.requests.first)
        #expect(sent.method == "POST")
        #expect(sent.url == "https://new.example/api/v1/login")
        #expect(sent.token == nil)
        #expect(sent.json == ["code": "gti_abc", "platform": "ios"])
        #expect(store.saved == new)
        #expect(session.state == .signedIn(new))
        #expect(session.invite == nil)
        #expect(session.problem == nil)
    }

    @Test func badLinkIsExplained() {
        let session = Session(store: MemoryStore(), transport: server.transport)
        session.open("https://example.com")
        let notAnInvite = session.problem
        session.open("gate://join?server=http%3A%2F%2Fgate.example&code=gti_abc")
        #expect(notAnInvite != nil && session.problem != nil && session.problem != notAnInvite)
        #expect(session.invite == nil)
        session.open(link)
        #expect(session.problem == nil)
    }

    /// Some programs copy a link as a link and not as text. Whatever has been
    /// copied, the person gets an answer.
    @Test func pasteTakesTextAndLinks() async throws {
        let session = Session(store: MemoryStore(), transport: server.transport)
        let link = "gate://join?server=https%3A%2F%2Fgate.example&code=gti_abc"
        for item in [NSItemProvider(object: "Your invite: \(link)" as NSString), NSItemProvider(object: try #require(NSURL(string: link)))] {
            await session.paste([item])
            #expect(session.invite?.code == "gti_abc")
        }
        for nothing in [[], [NSItemProvider()], [NSItemProvider(object: "" as NSString)]] {
            await session.paste(nothing)
            #expect(session.problem == "This is not a gate invite.")
        }
    }

    @Test func failedJoinKeepsOldLogin() async {
        let store = MemoryStore(.anya)
        let session = Session(store: store, transport: server.transport)
        session.open(link)
        server.reply(401, unauthorized)
        await session.join()
        let spent = session.problem
        #expect(spent != nil)
        #expect(session.state == .signedIn(.anya))

        server.fail(.timedOut)
        await session.join()
        #expect(session.problem != nil && session.problem != spent)
        #expect(session.state == .signedIn(.anya))
        #expect(store.saved == .anya)

        server.reply(200, #"{"token":"gtp_new","name":"Borya"}"#) // the same invite, now with a connection
        await session.join()
        #expect(session.state == .signedIn(new))
    }

    @Test func doubleTapSpendsInviteOnce() async {
        let session = Session(store: MemoryStore(), transport: server.transport)
        session.open(link)
        server.hold()
        server.reply(200, #"{"token":"gtp_new","name":"Borya"}"#)
        let first = Task { await session.join() }
        await server.arrived()
        #expect(session.isJoining)
        await session.join()
        server.release()
        await first.value
        #expect(server.requests.count == 1)
        #expect(!session.isJoining)
    }

    @Test func expiredLoginIsKept() async {
        let store = MemoryStore(.anya)
        let session = Session(store: store, transport: server.transport)
        server.reply(401, unauthorized)
        await session.check()
        #expect(session.state == .expired(.anya))
        #expect(store.saved == .anya)
        #expect(server.requests.first?.token == "Bearer gtp_old")

        server.fail(.notConnectedToInternet)
        await session.check()
        #expect(session.state == .expired(.anya))
        #expect(session.problem != nil)

        server.reply(200, #"{"agents":[]}"#)
        await session.check()
        #expect(session.state == .signedIn(.anya))
        #expect(session.problem == nil)
    }

    @Test func lateAnswerDoesNotSpoilNewLogin() async {
        let session = Session(store: MemoryStore(.anya), transport: server.transport)
        server.hold()
        server.reply(401, unauthorized)
        let old = Task { await session.check() }
        await server.arrived()
        session.open(link)
        server.reply(200, #"{"token":"gtp_new","name":"Borya"}"#)
        await session.join()
        server.release()
        await old.value
        #expect(session.state == .signedIn(new))
    }

    @Test func lockedKeychainIsNotLogout() async {
        let store = MemoryStore(.anya)
        store.isLocked = true
        let session = Session(store: store, transport: server.transport)
        #expect(session.state == .signedOut)
        store.isLocked = false
        session.wake()
        #expect(session.state == .signedIn(.anya))
    }

    @Test func unsavedLoginIsTold() async {
        let store = MemoryStore()
        let session = Session(store: store, transport: server.transport)
        session.open(link)
        store.isLocked = true
        server.reply(200, #"{"token":"gtp_new","name":"Borya"}"#)
        await session.join()
        #expect(session.state == .signedIn(new)) // the invite is spent, so at least use the login
        #expect(session.problem != nil)
    }
}

struct ClientTests {
    @Test(arguments: [
        (422, #"{"error":{"code":"invalid","message":"Agent description: no more than 100 characters."}}"#, GateError.refused("Agent description: no more than 100 characters.")),
        (409, #"{"error":{"code":"taken","message":"This name is already taken."}}"#, .refused("This name is already taken.")),
        (500, #"{"error":{"code":"internal","message":"Something went wrong on the server. Try again."}}"#, .refused("Something went wrong on the server. Try again.")),
        (401, unauthorized, .signedOut),
        (401, "<html>Wi-Fi: sign in</html>", .unreachable),
        (502, "<html>Bad Gateway</html>", .unreachable),
        (200, "<html>Wi-Fi: sign in</html>", .unreachable),
    ])
    func errorsAreExplained(status: Int, body: String, expected: GateError) async throws {
        let server = FakeServer()
        server.reply(status, body)
        await #expect(throws: expected) {
            try await Client.join(Invite("gate://join?server=https%3A%2F%2Fgate.example&code=gti_abc"), transport: server.transport)
        }
    }

    @Test func silenceIsUnreachable() async throws {
        let server = FakeServer()
        server.fail(.timedOut)
        await #expect(throws: GateError.unreachable) {
            try await Client.join(Invite("gate://join?server=https%3A%2F%2Fgate.example&code=gti_abc"), transport: server.transport)
        }
    }
}
