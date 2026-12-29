import Foundation
import Observation

/// Knows whose phone this is.
@MainActor @Observable public final class Session {
    public enum State: Equatable { case signedOut, signedIn(Login), expired(Login) }

    public private(set) var state = State.signedOut
    public private(set) var invite: Invite? // waits for the person's consent
    public private(set) var isJoining = false
    public private(set) var problem: String?

    private let store: any LoginStore, transport: Transport

    public init(store: any LoginStore, transport: @escaping Transport) {
        (self.store, self.transport) = (store, transport)
        wake()
    }

    /// Reads the login if there is none yet: after a restart of the phone the
    /// Keychain stays closed until the first unlock.
    public func wake() {
        if state == .signedOut, let login = try? store.load() { state = .signedIn(login) }
    }

    /// Takes a link from anywhere. Nothing is sent until the person agrees to
    /// the server: the link may come from a stranger.
    public func open(_ link: String) {
        (invite, problem) = (nil, nil)
        do {
            invite = try Invite(link)
        } catch {
            problem = switch error {
            case .notAnInvite: "This is not a gate invite."
            case .insecureServer: "The server address in this invite can't be used: it must be https."
            }
        }
    }

    /// Opens what a person has copied, as text or as a link.
    public func paste(_ items: [NSItemProvider]) async {
        let text = await withCheckedContinuation { result in
            guard let item = items.first else { return result.resume(returning: "") }
            _ = item.loadObject(ofClass: String.self) { text, _ in result.resume(returning: text ?? "") }
        }
        open(text)
    }

    public func decline() { (invite, problem) = (nil, nil) }

    /// Signs in with the invite. Until that works, the old login stays.
    public func join() async {
        guard let invite, !isJoining else { return }
        (isJoining, problem) = (true, nil)
        defer { isJoining = false }
        do {
            let login = try await Client.join(invite, transport: transport)
            state = .signedIn(login)
            if self.invite == invite { self.invite = nil }
            do {
                try store.save(login)
            } catch {
                problem = "Your login couldn't be saved on this phone. If you close the app, you will need a new invite."
            }
        } catch .signedOut {
            problem = "This invite has been used or is older than 24 hours. Ask for a new one."
        } catch {
            problem = error.text
        }
    }

    /// Does something on the server with the current login and notes whether
    /// the server still accepts it.
    public func call<T: Sendable>(_ work: @escaping @MainActor (Client) async throws -> T) async throws(GateError) -> T {
        guard let login else { throw .signedOut }
        let client = Client(login, transport: transport)
        do {
            // A task of its own: SwiftUI cancels the one that called when the
            // screen changes, and that is no reason to give up or to show an error.
            let result = try await Task { try await work(client) }.value
            if self.login == login { state = .signedIn(login) }
            return result
        } catch GateError.signedOut {
            if self.login == login { state = .expired(login) } // it may have been replaced meanwhile
            throw .signedOut
        } catch {
            throw error as? GateError ?? .unreachable
        }
    }

    /// Asks the server whether the login works.
    public func check() async {
        struct Answer: Decodable {}
        problem = nil
        do {
            _ = try await call { client in _ = try await client.ask("GET", "api/v1/agents") as Answer? }
        } catch .signedOut {
            // The state says it.
        } catch {
            problem = error.text
        }
    }

    private var login: Login? {
        switch state {
        case .signedOut: nil
        case .signedIn(let login), .expired(let login): login
        }
    }
}
