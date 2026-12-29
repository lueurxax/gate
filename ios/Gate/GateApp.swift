import GateKit
import SwiftUI

@main
struct GateApp: App {
    @UIApplicationDelegateAdaptor private var notifications: Notifications

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(notifications)
                .environment(notifications.session)
                .onOpenURL { notifications.session.open($0.absoluteString) }
        }
    }
}

struct RootView: View {
    @Environment(Session.self) private var session
    @Environment(\.scenePhase) private var phase

    var body: some View {
        Group {
            switch session.state {
            case .signedOut, .expired: JoinView()
            case .signedIn(let login): HomeView(session: session).id(login.token)
            }
        }
        .sheet(item: Binding(get: { session.invite }, set: { if $0 == nil { session.decline() } })) { invite in
            ConsentView(invite: invite)
        }
        .alert("Something Went Wrong", isPresented: isTold) {
            Button("OK") { session.decline() }
        } message: {
            Text(session.problem ?? "")
        }
        .onChange(of: phase) {
            if phase == .active { session.wake() }
        }
    }

    /// The other screens show the problem themselves.
    private var isTold: Binding<Bool> {
        let isSignedIn = if case .signedIn = session.state { true } else { false }
        return Binding(get: { isSignedIn && session.invite == nil && session.problem != nil }, set: { _ in })
    }
}

/// What a person sees after the login.
private struct HomeView: View {
    @Environment(Notifications.self) private var notifications
    @Environment(\.scenePhase) private var phase
    @State private var inbox: Inbox
    @State private var agents: Agents
    @State private var tab = Screen.inbox
    @State private var path: [Opened] = []

    private enum Screen { case inbox, agents }

    init(session: Session) {
        _inbox = State(initialValue: Inbox(session))
        _agents = State(initialValue: Agents(session))
    }

    var body: some View {
        TabView(selection: $tab) {
            Tab("Inbox", systemImage: "tray", value: .inbox) { InboxView(path: $path) }.badge(inbox.open.count)
            Tab("Agents", systemImage: "laptopcomputer", value: .agents) { AgentsView() }
        }
        .environment(inbox)
        .environment(agents)
        .task(id: phase) {
            guard phase == .active else { return }
            notifications.start()
            await inbox.newsArrived()
        }
        .task(id: notifications.arrivals) {
            // Several in a row need one new list.
            guard notifications.arrivals > 0, (try? await Task.sleep(for: .seconds(0.5))) != nil else { return }
            await inbox.newsArrived()
        }
        .task(id: inbox.waiting) {
            if let waiting = inbox.waiting { await notifications.tidy(waiting) }
        }
        .onChange(of: notifications.opened, initial: true) {
            guard let opened = notifications.opened else { return }
            (tab, path, notifications.opened) = (.inbox, [opened], nil)
        }
    }
}
