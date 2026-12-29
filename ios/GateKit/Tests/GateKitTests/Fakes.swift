import Foundation
import GateKit
import Synchronization
import Testing

/// Stands in for the server: gives the prepared answers in turn and remembers
/// what it was asked.
final class FakeServer: Sendable {
    struct Request {
        let method, url: String, token: String?, body: Data?, timeout: TimeInterval

        var json: NSDictionary? {
            body.flatMap { try? JSONSerialization.jsonObject(with: $0) } as? NSDictionary
        }
    }

    private enum Answer { case reply(Int, String), failure(URLError) }

    private struct State {
        var answers: [Answer] = [], requests: [Request] = []
        var held: CheckedContinuation<Void, Never>?, holdNext = false
    }

    private let state = Mutex(State())

    var requests: [Request] { state.withLock { $0.requests } }

    func reply(_ status: Int, _ body: String) { state.withLock { $0.answers.append(.reply(status, body)) } }
    func fail(_ code: URLError.Code) { state.withLock { $0.answers.append(.failure(URLError(code))) } }

    /// The next request gets its answer only after release().
    func hold() { state.withLock { $0.holdNext = true } }

    /// Waits until the request on hold has arrived.
    func arrived() async {
        while state.withLock({ $0.held == nil }) { await Task.yield() }
    }

    func release() {
        state.withLock { state in
            defer { state.held = nil }
            return state.held
        }?.resume()
    }

    var transport: Transport {
        { [self] request in
            let (answer, wait) = state.withLock { state in
                state.requests.append(Request(
                    method: request.httpMethod ?? "GET", url: request.url?.absoluteString ?? "",
                    token: request.value(forHTTPHeaderField: "Authorization"), body: request.httpBody,
                    timeout: request.timeoutInterval))
                defer { state.holdNext = false }
                return (state.answers.isEmpty ? nil : state.answers.removeFirst(), state.holdNext)
            }
            if wait {
                await withCheckedContinuation { continuation in state.withLock { $0.held = continuation } }
            }
            if Task.isCancelled { throw URLError(.cancelled) } // URLSession does the same
            switch answer {
            case .reply(let status, let body):
                let url = try #require(request.url)
                let response = try #require(HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/2", headerFields: nil))
                return (Data(body.utf8), response)
            case .failure(let error):
                throw error
            case nil:
                Issue.record("no answer is prepared for \(request.httpMethod ?? "") \(request.url?.path() ?? "")")
                throw URLError(.badServerResponse)
            }
        }
    }
}

/// Keeps the login in memory instead of the Keychain.
final class MemoryStore: LoginStore {
    private let state: Mutex<(login: Login?, isLocked: Bool)>

    init(_ login: Login? = nil) { state = Mutex((login, false)) }

    var saved: Login? { state.withLock { $0.login } }
    var isLocked: Bool {
        get { state.withLock { $0.isLocked } }
        set { state.withLock { $0.isLocked = newValue } }
    }

    func load() throws -> Login? {
        try state.withLock { if $0.isLocked { throw Locked() } else { $0.login } }
    }

    func save(_ login: Login) throws {
        try state.withLock { if $0.isLocked { throw Locked() } else { $0.login = login } }
    }

    struct Locked: Error {}
}

extension Login {
    static let anya = Login(server: URL(string: "https://gate.example")!, token: "gtp_old", name: "Anya")
}

/// The id of message number n.
func id(_ n: Int) -> UUID { UUID(uuidString: String(format: "00000000-0000-0000-0000-%012d", n))! }

/// The answer to GET /api/v1/pending with these messages, as the server writes it.
func pending(_ numbers: Int..., created: String = "2026-12-26T12:00:00.123456Z") -> String {
    pending(numbers, created: created)
}

func pending(_ numbers: [Int], created: String = "2026-12-26T12:00:00.123456Z") -> String {
    let messages = numbers.map { n in
        """
        {"id":"\(id(n))","conversation_id":"\(id(100 + n))","from_owner":"Anya","from":"anya/laptop","to":"borya/mac",
        "summary":"Summary \(n)","body_size":\(1000 * n),"final":false,"first":true,"created_at":"\(created)"}
        """
    }
    return #"{"messages":["# + messages.joined(separator: ",") + "]}"
}

/// The answer to POST /api/v1/decisions.
func results(_ outcomes: KeyValuePairs<Int, String>) -> String {
    #"{"results":["# + outcomes.map { #"{"id":"\#(id($0))","outcome":"\#($1)"}"# }.joined(separator: ",") + "]}"
}

let unauthorized = #"{"error":{"code":"unauthorized","message":"This login no longer works. Ask for a new invite."}}"#
