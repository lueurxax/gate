import Foundation

/// A link that lets a phone in once: gate://join?server=…&code=gti_…
public struct Invite: Equatable, Identifiable, Sendable {
    public let server: URL, code: String
    public var id: String { code }

    /// Finds the link in text: people copy a whole message, not only the link.
    public init(_ text: String) throws(InviteError) {
        let found = text.firstMatch(of: /gate:\/\/join\?[a-z0-9_%&=.:\/+-]*[a-z0-9_-]/.ignoresCase())
        let link = found.flatMap { URLComponents(string: String($0.output)) }
        func value(_ name: String) -> String? { link?.queryItems?.first { $0.name == name }?.value }
        guard let code = value("code"), code.hasPrefix("gti_"), let address = value("server")
        else { throw .notAnInvite }

        // The token of the phone goes to this address with every request, so
        // it must be exactly a server, and only https keeps the token secret.
        // The simulator talks to a server on the same computer.
        guard var server = URLComponents(string: address), let host = server.host, !host.isEmpty,
              server.scheme == "https" || server.scheme == "http" && host == "localhost",
              server.user == nil, server.password == nil, server.query == nil, server.fragment == nil,
              ["", "/"].contains(server.path)
        else { throw .insecureServer }
        server.path = ""
        guard let url = server.url else { throw .insecureServer }
        (self.server, self.code) = (url, code)
    }
}

public enum InviteError: Error { case notAnInvite, insecureServer }
