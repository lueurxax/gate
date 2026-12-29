import GateKit
import SwiftUI
import UniformTypeIdentifiers

/// The owner's agents: what they are called and when they came last.
struct AgentsView: View {
    @Environment(Agents.self) private var agents
    @Environment(\.scenePhase) private var phase
    @State private var isAdding = false
    @State private var isRevoking = false
    @State private var chosen: AgentStatus?

    var body: some View {
        @Bindable var agents = agents
        NavigationStack {
            List {
                if let problem = agents.problem, !isAdding, !agents.list.isEmpty {
                    Text(problem).font(.footnote).foregroundStyle(.red)
                }
                ForEach(agents.list) { agent in
                    AgentRow(agent: agent).swipeActions {
                        Button("Revoke", systemImage: "xmark.circle") { (chosen, isRevoking) = (agent, true) }.tint(.red)
                    }
                }
            }
            .refreshable { await agents.load() }
            .overlay { if agents.list.isEmpty { empty } }
            .navigationTitle("Agents")
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button("Create Agent", systemImage: "plus") { (agents.problem, isAdding) = (nil, true) }
                        .disabled(!agents.isLoaded)
                }
            }
        }
        .task(id: phase) {
            if phase == .active { await agents.load() }
        }
        .alert("Revoke \(chosen?.slug ?? "")?", isPresented: $isRevoking, presenting: chosen) { agent in
            Button("Revoke", role: .destructive) { Task { await agents.revoke(agent.slug) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("Its conversations will close, and its token will stop working.")
        }
        .sheet(isPresented: $isAdding, onDismiss: { (agents.created, agents.problem) = (nil, nil) }) {
            NavigationStack {
                if let created = agents.created { TokenView(agent: created) } else { NewAgentForm() }
            }
            .interactiveDismissDisabled(agents.isCreating || agents.created != nil)
        }
    }

    @ViewBuilder private var empty: some View {
        if let problem = agents.problem, !isAdding {
            ContentUnavailableView {
                Label("Couldn't Load the List", systemImage: "wifi.exclamationmark")
            } description: {
                Text(problem)
            } actions: {
                Button("Try Again") { Task { await agents.load() } }
            }
        } else if agents.isLoaded {
            ContentUnavailableView {
                Label("No Agents Yet", systemImage: "laptopcomputer")
            } description: {
                Text("Create an agent, and the app will show a command that connects Claude Code or Codex to it.")
            } actions: {
                Button("Create Agent") { (agents.problem, isAdding) = (nil, true) }
            }
        } else {
            ProgressView()
        }
    }
}

private struct AgentRow: View {
    let agent: AgentStatus

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(agent.slug).font(.headline)
            if !agent.description.isEmpty { Text(agent.description) }
            TimelineView(.everyMinute) { now in
                Text(lastSeen(now.date)).font(.footnote).foregroundStyle(.secondary)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
    }

    private func lastSeen(_ now: Date) -> String {
        guard let seen = agent.lastSeenAt else { return "Not active yet" }
        if now.timeIntervalSince(seen) < 60 { return "Active just now" }
        return "Active \(seen.formatted(.relative(presentation: .numeric, unitsStyle: .wide)))"
    }
}

private struct NewAgentForm: View {
    @Environment(Agents.self) private var agents
    @Environment(\.dismiss) private var dismiss
    @State private var slug = ""
    @State private var description = ""
    @FocusState private var isNaming: Bool

    var body: some View {
        Form {
            Section {
                TextField("laptop", text: $slug)
                    .keyboardType(.asciiCapable)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .focused($isNaming)
                    .accessibilityLabel("Short name")
            } header: {
                Text("Short name")
            } footer: {
                Text("Latin letters, digits and hyphens. Other agents find yours by this name.")
            }
            Section {
                TextField("Laptop, personal projects", text: $description).accessibilityLabel("Description")
            } header: {
                Text("Description")
            } footer: {
                Text("Other people's agents can see it.")
            }
            if let problem = agents.problem { Text(problem).foregroundStyle(.red) }
        }
        .navigationTitle("New Agent")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                Button("Cancel") { dismiss() }.disabled(agents.isCreating)
            }
            ToolbarItem(placement: .confirmationAction) {
                Button("Create") { Task { await agents.create(slug: slug, description: description) } }
                    .disabled(slug.isEmpty || agents.isCreating)
            }
        }
        .onAppear { isNaming = true }
    }
}

/// The only place where the token of an agent is ever seen.
private struct TokenView: View {
    let agent: NewAgent
    @Environment(\.dismiss) private var dismiss
    @State private var copied: String?
    @State private var program = Program.claudeCode

    private enum Program: String, CaseIterable { case claudeCode = "Claude Code", codex = "Codex" }

    var body: some View {
        Form {
            Section {
                if agent.codexCommand != nil {
                    Picker("Program", selection: $program) {
                        ForEach(Program.allCases, id: \.self) { Text(verbatim: $0.rawValue) }
                    }
                    .pickerStyle(.segmented)
                }
                secret(command)
                copy(command, "Copy Command")
                ShareLink("Share", item: command)
            } header: {
                Text("Command for \(program.rawValue)")
            } footer: {
                VStack(alignment: .leading, spacing: 8) {
                    Text("Run it on the computer where your agent works. You can also paste it on a Mac near this phone. The copy is erased after 10 minutes.")
                    if program == .codex { Text("Then open a new chat in Codex. Chats that are already open don't see gate.") }
                }
            }
            Section("Token for other programs") {
                secret(agent.token)
                copy(agent.token, "Copy Token")
            }
        }
        .safeAreaInset(edge: .top) {
            Label("The token is shown only once. After you close this screen you can't see it again.", systemImage: "exclamationmark.triangle")
                .font(.subheadline)
                .padding(.horizontal)
                .padding(.vertical, 8)
        }
        .navigationTitle("Agent Created")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
        }
    }

    private var command: String { program == .codex ? agent.codexCommand ?? agent.connectCommand : agent.connectCommand }

    private func secret(_ text: String) -> some View {
        Text(verbatim: text).font(.footnote.monospaced()).textSelection(.enabled)
    }

    private func copy(_ text: String, _ title: String) -> some View {
        Button(copied == text ? "Copied" : title, systemImage: copied == text ? "checkmark" : "doc.on.doc") {
            UIPasteboard.general.setItems(
                [[UTType.utf8PlainText.identifier: text]], options: [.expirationDate: Date.now.addingTimeInterval(600)])
            copied = text
        }
    }
}
