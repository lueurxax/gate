import Foundation
import GateKit
import Testing

@MainActor struct AgentsTests {
    let server = FakeServer(), store = MemoryStore(.anya)
    let agents: Agents

    init() { agents = Agents(Session(store: store, transport: server.transport)) }

    private func list(_ slugs: String...) -> String {
        let agents = slugs.map { #"{"slug":"\#($0)","description":"Laptop","created_at":"2026-12-26T12:00:00.5Z","last_seen_at":null}"# }
        return #"{"agents":[\#(agents.joined(separator: ","))]}"#
    }

    private let created = #"""
        {"token":"gta_secret","connect_command":"claude mcp add … gta_secret","codex_command":"codex mcp add … gta_secret"}
        """#

    @Test func listIsRead() async throws {
        server.reply(200, #"""
            {"agents":[
            {"slug":"laptop","description":"Laptop","created_at":"2026-12-26T12:00:00Z","last_seen_at":"2026-12-26T12:05:00Z"},
            {"slug":"mac","description":"","created_at":"2026-12-26T12:00:00Z","last_seen_at":null}]}
            """#)
        #expect(!agents.isLoaded)
        await agents.load()
        #expect(agents.isLoaded && agents.problem == nil)
        #expect(agents.list.map(\.slug) == ["laptop", "mac"])
        #expect(agents.list.map(\.description) == ["Laptop", ""])
        #expect(agents.list.map(\.lastSeenAt) == [Date(timeIntervalSince1970: 1_798_286_700), nil])
        #expect(server.requests.map(\.url) == ["https://gate.example/api/v1/agents"])
    }

    @Test func tokenIsShownOnce() async {
        server.reply(201, created)
        server.reply(200, list("laptop"))
        await agents.create(slug: "laptop", description: "Laptop")
        #expect(server.requests.first?.json == ["slug": "laptop", "description": "Laptop"])
        #expect(agents.created?.token == "gta_secret")
        #expect(agents.created?.connectCommand == "claude mcp add … gta_secret")
        #expect(agents.created?.codexCommand == "codex mcp add … gta_secret")
        #expect(agents.list.map(\.slug) == ["laptop"] && agents.problem == nil)

        agents.created = nil // the person has closed the window
        var rest = ""
        dump(agents, to: &rest)
        dump(store, to: &rest)
        #expect(rest.contains("laptop") && !rest.contains("gta_"))
    }

    @Test func olderServerDoesNotKnowCodex() async {
        server.reply(201, #"{"token":"gta_secret","connect_command":"claude mcp add … gta_secret"}"#)
        server.reply(200, list("laptop"))
        await agents.create(slug: "laptop", description: "")
        #expect(agents.created?.connectCommand == "claude mcp add … gta_secret" && agents.problem == nil)
        #expect(agents.created != nil && agents.created?.codexCommand == nil)
    }

    @Test(arguments: [
        (409, "taken", "This name is already taken."),
        (422, "invalid", "Short name: 1 to 32 characters."),
    ])
    func serverExplainsBadName(status: Int, code: String, message: String) async {
        server.reply(status, #"{"error":{"code":"\#(code)","message":"\#(message)"}}"#)
        await agents.create(slug: "laptop", description: "")
        #expect(agents.problem == message)
        #expect(agents.created == nil && !agents.isCreating)
    }

    @Test func lostAnswerOnCreateIsExplained() async throws {
        server.fail(.networkConnectionLost)
        server.reply(200, list("laptop"))
        await agents.create(slug: " Laptop ", description: "") // the server cleans the name
        #expect(agents.list.map(\.slug) == ["laptop"] && agents.created == nil)
        let advice = try #require(agents.problem)
        #expect(advice.contains("laptop") && advice.contains("revoke"))
    }

    @Test func lostRequestOnCreateCanBeRepeated() async {
        server.reply(200, list("mac"))
        await agents.load()
        server.fail(.timedOut)
        server.reply(200, list("mac"))
        await agents.create(slug: "laptop", description: "")
        #expect(agents.problem == GateError.unreachable.text) // there is nothing to revoke

        server.fail(.timedOut)
        server.reply(200, list("mac"))
        await agents.create(slug: "mac", description: "") // it was there before, and somebody uses it
        #expect(agents.problem == GateError.unreachable.text)
    }

    @Test func adviceSurvivesLostList() async throws {
        server.fail(.networkConnectionLost)
        server.fail(.networkConnectionLost)
        await agents.create(slug: "laptop", description: "")
        let advice = try #require(agents.problem)
        #expect(advice.contains("If") && advice.contains("revoke"))
    }

    @Test func revokingTwiceIsFine() async {
        server.reply(200, list("laptop", "mac"))
        await agents.load()
        server.reply(204, "")
        server.reply(200, list("mac"))
        await agents.revoke("laptop")
        #expect(server.requests[1].method == "DELETE")
        #expect(server.requests[1].url == "https://gate.example/api/v1/agents/laptop")
        #expect(agents.list.map(\.slug) == ["mac"] && agents.problem == nil)

        server.reply(404, #"{"error":{"code":"not_found","message":"Not found. It may have been decided or deleted already."}}"#)
        server.reply(200, list("mac"))
        await agents.revoke("laptop")
        #expect(agents.list.map(\.slug) == ["mac"] && agents.problem == nil)
    }

    @Test func revokedLeavesListAtOnce() async {
        server.reply(200, list("laptop", "mac"))
        await agents.load()
        server.reply(204, "")
        server.fail(.timedOut) // the list can't be read again
        await agents.revoke("laptop")
        #expect(agents.list.map(\.slug) == ["mac"])
    }

    @Test func failedRevocationIsNotHidden() async {
        server.reply(200, list("laptop"))
        await agents.load()
        server.fail(.notConnectedToInternet)
        await agents.revoke("laptop")
        #expect(agents.list.map(\.slug) == ["laptop"] && agents.problem == GateError.unreachable.text)
    }

    @Test func doubleTapCreatesOnce() async {
        server.hold()
        server.reply(201, created)
        server.reply(200, list("laptop"))
        let first = Task { await agents.create(slug: "laptop", description: "") }
        await server.arrived()
        #expect(agents.isCreating)
        await agents.create(slug: "laptop", description: "")
        server.release()
        await first.value
        #expect(server.requests.map(\.method) == ["POST", "GET"])
        #expect(agents.created != nil && !agents.isCreating)
    }
}
