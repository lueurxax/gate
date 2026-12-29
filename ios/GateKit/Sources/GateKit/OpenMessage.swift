import Foundation
import Observation

/// A message with everything the owner may want to read before the decision.
public struct PendingDetail: Decodable, Sendable {
    public let message: PendingMessage, body: String, earlier: [EarlierMessage]

    private enum Key: CodingKey { case body, earlier }

    public init(from decoder: any Decoder) throws {
        message = try PendingMessage(from: decoder)
        let rest = try decoder.container(keyedBy: Key.self)
        body = try rest.decode(String.self, forKey: .body)
        earlier = try rest.decode([EarlierMessage].self, forKey: .earlier)
    }
}

/// What was sent in the same conversation before.
public struct EarlierMessage: Decodable, Sendable {
    public let from, summary, body, state: String, final: Bool, createdAt: Date

    public var stateText: String {
        switch state {
        case "pending": "waiting for approval"
        case "approved": "approved, not read yet"
        case "read": "read"
        case "rejected": "rejected"
        case "withdrawn": "withdrawn"
        case "expired": "expired"
        default: state
        }
    }
}

extension Client {
    /// Returns nil if the message doesn't wait for a decision.
    public func message(_ id: UUID) async throws(GateError) -> PendingDetail? {
        try await ask("GET", "api/v1/pending/\(id.uuidString)")
    }
}

/// Cuts a long text into pieces that a lazy list can show one by one: after a
/// line if possible, otherwise after a word. Together they are the whole text.
public func pieces(of text: String, limit: Int = 2000) -> [Substring] {
    var pieces: [Substring] = [], rest = text[...]
    while !rest.isEmpty {
        var piece = rest.prefix(limit)
        if piece.endIndex != rest.endIndex, let cut = piece.lastIndex(where: \.isNewline) ?? piece.lastIndex(of: " ") {
            piece = piece[...cut]
        }
        pieces.append(piece)
        rest = rest[piece.endIndex...]
    }
    return pieces
}

/// One message on its own screen.
@MainActor @Observable public final class OpenMessage {
    public enum State { case loading, shown(PendingDetail), notPending, failed(String) }

    public private(set) var state = State.loading
    public private(set) var isDeciding = false
    public private(set) var problem: String? // why the last decision didn't work

    private let id: UUID, session: Session

    public init(_ id: UUID, _ session: Session) { (self.id, self.session) = (id, session) }

    public func load() async {
        state = .loading
        do {
            state = try await session.call { [id] in try await $0.message(id) }.map(State.shown) ?? .notPending
        } catch {
            state = .failed(error.text)
        }
    }

    /// Returns true if the person got what they wanted and can go back to the list.
    public func decide(_ verdict: Verdict) async -> Bool {
        guard !isDeciding else { return false }
        (isDeciding, problem) = (true, nil)
        defer { isDeciding = false }
        do {
            let outcome = try await session.call { [id] in try await $0.decide(verdict, via: .single, ids: [id])[id] } ?? .unknown("")
            if outcome.fulfills(verdict) { return true }
            problem = outcome.text
        } catch {
            problem = error.text
        }
        return false
    }
}
