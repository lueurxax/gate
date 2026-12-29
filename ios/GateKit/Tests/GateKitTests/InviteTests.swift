import Foundation
import GateKit
import Testing

struct InviteTests {
    @Test func readsLinkOfServer() throws {
        let invite = try Invite("gate://join?server=https%3A%2F%2Fgate.example&code=gti_abc")
        #expect(invite.server.absoluteString == "https://gate.example")
        #expect(invite.code == "gti_abc")
    }

    /// People copy a whole message, not only the link in it.
    @Test(arguments: ["Here is your invite: %@\nSee you there.", "(%@)", "“%@”", "%@.", "%@, it works for 24 hours", " %@\n"])
    func findsLinkInMessage(message: String) throws {
        let link = "gate://join?server=https%3A%2F%2Fgate.example&code=gti_a-B_1"
        let invite = try Invite(message.replacingOccurrences(of: "%@", with: link))
        #expect(invite.server.absoluteString == "https://gate.example")
        #expect(invite.code == "gti_a-B_1")
    }

    @Test(arguments: [
        "https://gate.example/join?server=https%3A%2F%2Fgate.example&code=gti_abc",
        "gate://leave?server=https%3A%2F%2Fgate.example&code=gti_abc",
        "gate://join?server=https%3A%2F%2Fgate.example",
        "gate://join?server=https%3A%2F%2Fgate.example&code=gta_token_of_an_agent",
        "gate://join?code=gti_abc",
        "some text", "",
    ])
    func refusesOtherLinks(link: String) {
        #expect(throws: InviteError.notAnInvite) { try Invite(link) }
    }

    @Test(arguments: [
        "http://gate.example", "http://localhost.evil.example", "ftp://gate.example", "gate.example", "https://",
        "https://gate.example/admin", "https://gate.example?to=evil", "https://gate.example@evil.example", "https://anya:1@gate.example",
    ])
    func refusesInsecureServers(server: String) throws {
        let escaped = try #require(server.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
        #expect(throws: InviteError.insecureServer) { try Invite("gate://join?server=\(escaped)&code=gti_abc") }
    }

    @Test(arguments: [
        "http://localhost:8080": "http://localhost:8080", "https://gate.example:8443": "https://gate.example:8443",
        "https://gate.example/": "https://gate.example",
    ])
    func allowsOtherServers(server: String, expected: String) throws {
        #expect(try Invite(" gate://join?server=\(server)&code=gti_abc\n").server.absoluteString == expected)
    }
}
