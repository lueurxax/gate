import Foundation
import Observation

/// A message that waits for the owner's decision.
public struct PendingMessage: Codable, Identifiable, Sendable {
    public let id, conversationId: UUID
    public let fromOwner, from, to, summary: String // from and to look like "anya/laptop"
    public let bodySize: Int                        // in bytes
    public let final, first: Bool                   // the last and the first message of its conversation
    public let createdAt: Date

    /// The person and the name of their agent: "Anya · laptop".
    public var sender: String { "\(fromOwner) · \(from.split(separator: "/").last ?? "")" }
}

public enum Verdict: String, Sendable { case approve, reject }

/// Where the decision was made. Only statistics need it.
public enum Via: String, Sendable { case push, single, bulk }

/// What happened to one message after a decision.
public enum Outcome: Equatable, Sendable {
    case approved, rejected, alreadyApproved, alreadyRejected, gone, notFound, unknown(String)

    init(_ word: String) {
        self = switch word {
        case "approved": .approved
        case "rejected": .rejected
        case "already_approved": .alreadyApproved
        case "already_rejected": .alreadyRejected
        case "gone": .gone
        case "not_found": .notFound
        default: .unknown(word)
        }
    }

    /// Whether the person got what they wanted. A rejection closes the
    /// conversation, so another message rejected from it is gone by then.
    public func fulfills(_ verdict: Verdict) -> Bool {
        switch verdict {
        case .approve: self == .approved || self == .alreadyApproved
        case .reject: self == .rejected || self == .alreadyRejected || self == .gone
        }
    }

    /// Whether the message doesn't wait anymore.
    var isFinal: Bool { if case .unknown = self { false } else { true } }

    public var text: String {
        switch self {
        case .approved: "Approved"
        case .rejected: "Rejected"
        case .alreadyApproved: "Already approved"
        case .alreadyRejected: "Already rejected"
        case .gone: "Conversation closed or expired"
        case .notFound: "Not found"
        case .unknown(let word): "Unknown answer from the server: \(word)"
        }
    }
}

extension Client {
    /// The newest first.
    public func pending() async throws(GateError) -> [PendingMessage] {
        struct Answer: Decodable { let messages: [PendingMessage] }
        guard let answer: Answer = try await ask("GET", "api/v1/pending") else { throw .unreachable }
        return answer.messages
    }

    /// While the app sleeps, its connection may die, and the system doesn't send
    /// a decision again when it finds out. Here that is safe: the server only
    /// says that everything is decided already. Both tries fit into the 30
    /// seconds that a button of a notification has.
    public func decide(_ verdict: Verdict, via: Via, ids: [UUID]) async throws(GateError) -> [UUID: Outcome] {
        struct Decision: Encodable { let verdict, via: String, ids: [UUID] }
        struct Answer: Decodable {
            struct Result: Decodable { let id: UUID, outcome: String }
            let results: [Result]
        }
        let decision = Decision(verdict: verdict.rawValue, via: via.rawValue, ids: ids)
        var answer: Answer?
        do {
            answer = try await ask("POST", "api/v1/decisions", decision, within: 10)
        } catch .unreachable {
            answer = try await ask("POST", "api/v1/decisions", decision, within: 15)
        }
        guard let answer else { throw .unreachable }
        return Dictionary(answer.results.map { ($0.id, Outcome($0.outcome)) }) { $1 }
    }
}

/// The list of messages that wait, and what is selected in it.
@MainActor @Observable public final class Inbox {
    public struct Row: Identifiable {
        public let message: PendingMessage
        public var outcome: Outcome?
        public var id: UUID { message.id }
    }

    public private(set) var rows: [Row] = [] {
        didSet {
            if !oldValue.isEmpty, oldValue.map(\.id) != rows.map(\.id) { moved = now() }
        }
    }
    public var selected: Set<UUID> = []
    public private(set) var hasNews = false // new messages wait until the person has finished with the selected ones
    public private(set) var isDeciding = false
    public private(set) var isLoaded = false
    public private(set) var summary: String?
    public private(set) var decisions = 0 // tells two equal summaries apart
    public private(set) var problem: String?
    public private(set) var waiting: Waiting? // on the server, also what the list doesn't show yet

    private let session: Session, now: @MainActor () -> Date, pause: @MainActor () async -> Void
    @ObservationIgnored private var moved = Date.distantPast // when the rows changed their places

    /// The pause leaves the results on the screen before the rows disappear.
    public init(
        _ session: Session, now: @escaping @MainActor () -> Date = { .now },
        pause: @escaping @MainActor () async -> Void = { try? await Task.sleep(for: .seconds(1)) }
    ) {
        (self.session, self.now, self.pause) = (session, now, pause)
    }

    /// Shows the list as it is now, because the person asked for it.
    public func refresh() async {
        summary = nil
        await load { _ in true }
    }

    /// Shows what is new, unless something is selected: then the rows must not
    /// move under the finger. A refusal stays until the person has seen it.
    public func newsArrived() async {
        await load { inbox in inbox.selected.isEmpty && !inbox.isDeciding && inbox.open.count == inbox.rows.count }
    }

    public func tick(_ id: UUID, _ isOn: Bool) {
        guard isStill else { return }
        if isOn { selected.insert(id) } else { selected.remove(id) }
    }

    public func selectAll() {
        if isStill { selected = Set(open.map(\.id)) }
    }

    /// Half a second after the rows have moved, a finger may still be on its way
    /// to the old place, and the person would approve another message.
    private var isStill: Bool { now().timeIntervalSince(moved) > 0.5 }

    /// Everything that can still be selected.
    public var open: [Row] { rows.filter { $0.outcome == nil } }

    /// Sends exactly the selected messages. When the answer gets lost, they stay
    /// selected, and it is safe to repeat the decision.
    public func decide(_ verdict: Verdict) async {
        let ids = open.map(\.id).filter(selected.contains)
        guard !ids.isEmpty, !isDeciding else { return }
        (isDeciding, summary, problem) = (true, nil, nil)
        let outcomes: [UUID: Outcome]
        do {
            outcomes = try await session.call { try await $0.decide(verdict, via: .bulk, ids: ids) }
        } catch {
            (isDeciding, problem) = (false, error.text)
            return
        }
        decisions += 1
        for i in rows.indices where ids.contains(rows[i].id) {
            rows[i].outcome = outcomes[rows[i].id] ?? .unknown("")
        }
        selected.subtract(ids)
        waiting?.ids.subtract(ids.filter { outcomes[$0]?.isFinal == true })
        let done = Set(ids.filter { outcomes[$0]?.fulfills(verdict) == true })
        summary = Self.summary(verdict, done: done.count, failed: ids.count - done.count)
        isDeciding = false

        await pause()
        rows.removeAll { $0.outcome != nil && done.contains($0.id) }
        if hasNews, done.count == ids.count { await newsArrived() } // not with a refusal on the screen
    }

    /// Takes a message off the list after the person has decided about it on its
    /// own screen, or has seen there that it doesn't wait anymore.
    public func decided(_ id: UUID, _ verdict: Verdict?) {
        decisions += 1
        rows.removeAll { $0.id == id }
        selected.remove(id)
        waiting?.ids.remove(id)
        summary = verdict.map { Self.summary($0, done: 1, failed: 0) }
    }

    private static func summary(_ verdict: Verdict, done: Int, failed: Int) -> String {
        [
            done > 0 ? "\(verdict == .approve ? "Approved" : "Rejected"): \(done)" : nil,
            failed > 0 ? "Failed: \(failed)" : nil,
        ].compactMap(\.self).joined(separator: ". ")
    }

    /// Asks for the list and shows it if it may be shown by then.
    private func load(when mayShow: @escaping (Inbox) -> Bool) async {
        do {
            var messages: [PendingMessage], before: Int, asked: Date
            repeat { // a list from before a decision would bring the decided rows back
                (before, asked) = (decisions, .now)
                messages = try await session.call { try await $0.pending() }
            } while before != decisions
            (problem, isLoaded, waiting) = (nil, true, Waiting(messages, asOf: asked))
            if mayShow(self) {
                (rows, hasNews) = (messages.map { Row(message: $0) }, false)
                selected.formIntersection(messages.map(\.id))
            } else {
                hasNews = !Set(messages.map(\.id)).isSubset(of: rows.map(\.id))
            }
        } catch {
            problem = error.text
        }
    }
}
