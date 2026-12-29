import Foundation
import Observation

/// One of the owner's own agents.
public struct AgentStatus: Decodable, Identifiable, Sendable {
    public let slug, description: String, createdAt: Date, lastSeenAt: Date?
    public var id: String { slug }
}

/// What the server tells about a new agent only once.
public struct NewAgent: Decodable, Sendable {
    public let token, connectCommand: String
    public let codexCommand: String? // an older server doesn't send it
}

extension Client {
    public func agents() async throws(GateError) -> [AgentStatus] {
        struct Answer: Decodable { let agents: [AgentStatus] }
        guard let answer: Answer = try await ask("GET", "api/v1/agents") else { throw .unreachable }
        return answer.agents
    }

    public func createAgent(slug: String, description: String) async throws(GateError) -> NewAgent {
        guard let agent: NewAgent = try await ask("POST", "api/v1/agents", ["slug": slug, "description": description])
        else { throw .unreachable }
        return agent
    }

    /// Takes the token away from an agent. Doing it twice is fine.
    public func revokeAgent(_ slug: String) async throws(GateError) {
        try await tell("DELETE", "api/v1/agents/\(slug)")
    }
}

@MainActor @Observable public final class Agents {
    public private(set) var list: [AgentStatus] = []
    public private(set) var isLoaded = false
    public private(set) var isCreating = false
    public var created: NewAgent? // holds the token until the person closes the window
    public var problem: String?

    private let session: Session

    public init(_ session: Session) { self.session = session }

    public func load() async {
        do {
            list = try await session.call { try await $0.agents() }
            (isLoaded, problem) = (true, nil)
        } catch {
            problem = error.text
        }
    }

    public func create(slug: String, description: String) async {
        guard !isCreating else { return }
        (isCreating, problem) = (true, nil)
        defer { isCreating = false }
        do {
            created = try await session.call { try await $0.createAgent(slug: slug, description: description) }
            await load()
        } catch .unreachable {
            await explainLoss(of: slug)
        } catch {
            problem = error.text
        }
    }

    public func revoke(_ slug: String) async {
        do {
            try await session.call { try await $0.revokeAgent(slug) }
            list.removeAll { $0.slug == slug }
            await load()
        } catch {
            problem = error.text
        }
    }

    /// Either the request or its answer got lost. In the second case the agent
    /// exists, but nobody has seen its token.
    private func explainLoss(of slug: String) async {
        let slug = slug.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() // the server does the same
        let known = list.map(\.slug)
        await load()
        if problem != nil {
            problem = "The connection broke. If \(slug) shows up in the list, revoke it and create it again: nobody has seen its token."
        } else if !known.contains(slug), list.contains(where: { $0.slug == slug }) {
            problem = "Agent \(slug) was created, but its token got lost on the way. Go back to the list, revoke the agent and create it again."
        } else {
            problem = GateError.unreachable.text
        }
    }
}
