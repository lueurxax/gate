import Foundation

public typealias Transport = @Sendable (URLRequest) async throws -> (Data, URLResponse)

/// The real network. Nothing is cached or written to disk.
public let network: Transport = {
    let settings = URLSessionConfiguration.ephemeral
    settings.timeoutIntervalForRequest = 20
    settings.urlCache = nil
    let session = URLSession(configuration: settings)
    return { try await session.data(for: $0) }
}()

public enum GateError: Error, Equatable {
    case signedOut       // the server no longer accepts the login
    case refused(String) // the server explains why, in words for the person
    case unreachable     // no connection, no answer, or the answer isn't from gate

    /// What to tell the person.
    public var text: String {
        switch self {
        case .signedOut: "This login no longer works. Ask for a new invite."
        case .refused(let message): message
        case .unreachable: "The server doesn't answer. Check your connection and try again."
        }
    }
}

/// Talks to the phone API of one server with one login.
public struct Client: Sendable {
    private let login: Login, transport: Transport

    public init(_ login: Login, transport: @escaping Transport) {
        (self.login, self.transport) = (login, transport)
    }

    /// Spends the invite and returns the login of this phone.
    public static func join(_ invite: Invite, transport: Transport) async throws(GateError) -> Login {
        struct Answer: Decodable { let token, name: String }
        let data = try await exchange(
            "POST", invite.server, "api/v1/login", token: nil, ["code": invite.code, "platform": "ios"], transport)
        guard let data else { throw .unreachable }
        let answer: Answer = try decode(data)
        return Login(server: invite.server, token: answer.token, name: answer.name)
    }

    /// Returns the answer, or nil if gate says that there is no such thing.
    func ask<Answer: Decodable>(
        _ method: String, _ path: String, _ body: (any Encodable & Sendable)? = nil, within seconds: TimeInterval? = nil
    ) async throws(GateError) -> Answer? {
        let data = try await Self.exchange(method, login.server, path, token: login.token, body, within: seconds, transport)
        return if let data { try Self.decode(data) } else { nil }
    }

    /// Does something that has no answer. When the thing it is about doesn't
    /// exist, there is nothing left to do.
    func tell(_ method: String, _ path: String, _ body: (any Encodable & Sendable)? = nil) async throws(GateError) {
        _ = try await Self.exchange(method, login.server, path, token: login.token, body, transport)
    }

    private static func exchange(
        _ method: String, _ server: URL, _ path: String, token: String?, _ body: (any Encodable & Sendable)?,
        within seconds: TimeInterval? = nil, _ transport: Transport
    ) async throws(GateError) -> Data? {
        var request = URLRequest(url: server.appending(path: path))
        request.httpMethod = method
        if let seconds { request.timeoutInterval = seconds }
        if let token { request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let body {
            request.httpBody = try? JSONEncoder().encode(body)
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        guard let (data, response) = try? await transport(request), let status = (response as? HTTPURLResponse)?.statusCode
        else { throw .unreachable }
        if 200..<300 ~= status { return data }

        struct Refusal: Decodable { struct Details: Decodable { let code, message: String }; let error: Details }
        guard let error = try? JSONDecoder().decode(Refusal.self, from: data).error else { throw .unreachable }
        switch error.code {
        case "unauthorized": throw .signedOut
        case "not_found": return nil
        default: throw .refused(error.message)
        }
    }

    private static func decode<Answer: Decodable>(_ data: Data) throws(GateError) -> Answer {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        decoder.dateDecodingStrategy = .custom { decoder in
            let value = try decoder.singleValueContainer(), text = try value.decode(String.self)
            // Go leaves the fraction out when it is zero.
            for style in [Date.ISO8601FormatStyle(includingFractionalSeconds: true), Date.ISO8601FormatStyle()] {
                if let date = try? style.parse(text) { return date }
            }
            throw DecodingError.dataCorruptedError(in: value, debugDescription: "not a date")
        }
        guard let answer = try? decoder.decode(Answer.self, from: data) else { throw .unreachable }
        return answer
    }
}
