import GateKit
import SwiftUI

/// Everything that waits for a decision, with checkboxes to decide in bulk.
struct InboxView: View {
    @Environment(Inbox.self) private var inbox
    @Environment(Session.self) private var session
    @Environment(Notifications.self) private var notifications
    @Environment(\.openURL) private var openURL
    @Binding var path: [Opened]
    @State private var isRejecting = false
    @State private var list = 0 // a new one starts from the top

    var body: some View {
        NavigationStack(path: $path) {
            List {
                ForEach(inbox.rows) { InboxRow(row: $0) }
                if let problem = notifications.problem { settings(problem) } // at the end, because it may come later than the rows
            }
            .id(list)
            .listStyle(.plain)
            .contentMargins(.bottom, 56, for: .scrollContent) // the last row can get out from under the notes
            .refreshable { await inbox.refresh() }
            .overlay { if inbox.rows.isEmpty { empty } }
            .safeAreaInset(edge: .bottom, spacing: 0) { bottom }
            .navigationTitle("Inbox")
            .navigationDestination(for: Opened.self) { MessageView($0, session).id($0) }
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    let isAll = !inbox.open.isEmpty && inbox.selected.count == inbox.open.count
                    Button(isAll ? "Deselect All" : "Select All") {
                        if isAll { inbox.selected = [] } else { inbox.selectAll() }
                    }
                    .disabled(inbox.open.isEmpty)
                }
            }
        }
        .rejectionAlert(isPresented: $isRejecting, count: inbox.selected.count) {
            Task { await inbox.decide(.reject) }
        }
    }

    private func settings(_ problem: String) -> some View {
        Button {
            if let settings = URL(string: UIApplication.openNotificationSettingsURLString) { openURL(settings) }
        } label: {
            Label(problem, systemImage: "bell.slash").font(.subheadline)
        }
    }

    @ViewBuilder private var empty: some View {
        if let problem = inbox.problem {
            ContentUnavailableView {
                Label("Couldn't Load the List", systemImage: "wifi.exclamationmark")
            } description: {
                Text(problem)
            } actions: {
                Button("Try Again") { Task { await inbox.refresh() } }
            }
        } else if inbox.isLoaded {
            ContentUnavailableView(
                "Nothing to Approve", systemImage: "tray",
                description: Text("New messages will appear here. Your agent can't see them until you approve.")
            )
            .allowsHitTesting(false) // the list under it can be pulled down
        } else {
            ProgressView()
        }
    }

    /// The notes come and go, so they lie over the list. If they took space from
    /// it, the rows at the end of a long list would move under the finger.
    private var bottom: some View {
        VStack(spacing: 0) {
            Color.clear.frame(height: 0).overlay(alignment: .bottom) { notes }
            if !inbox.rows.isEmpty {
                DecisionButtons(count: inbox.selected.count, isBusy: inbox.isDeciding) {
                    isRejecting = true
                } approve: {
                    Task { await inbox.decide(.approve) }
                }
                .padding(.horizontal)
                .padding(.vertical, 10)
                .background { Rectangle().fill(.bar).ignoresSafeArea() }
            }
        }
    }

    private var notes: some View {
        VStack(spacing: 8) {
            if let summary = inbox.summary { Toast(text: summary).id(inbox.decisions) }
            if !inbox.rows.isEmpty, let problem = inbox.problem {
                Text(problem).font(.footnote).multilineTextAlignment(.center).note()
            }
            if inbox.hasNews {
                Button("Show New") {
                    Task {
                        await inbox.refresh()
                        if !inbox.hasNews { list += 1 }
                    }
                }
                .buttonStyle(.glass)
            }
        }
        .padding(.horizontal)
        .padding(.bottom, 8)
        .fixedSize(horizontal: false, vertical: true)
    }
}

/// "Reject" and "Approve", the same under the list and under one message.
struct DecisionButtons: View {
    var count: Int?
    let isBusy: Bool, reject: () -> Void, approve: () -> Void

    var body: some View {
        let number = count.map { $0 > 0 ? " (\($0))" : "" } ?? ""
        VStack(spacing: 8) {
            Text("Your agent may answer without asking you again.") // an approval is more than a permission to read
                .font(.footnote)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
            HStack(spacing: 12) {
                Button(role: .destructive, action: reject) { Text("Reject\(number)").frame(maxWidth: .infinity) }
                    .buttonStyle(.bordered)
                Button(action: approve) { Text("Approve\(number)").frame(maxWidth: .infinity) }
                    .mainButton()
            }
            .controlSize(.large)
            .disabled(isBusy || count == 0)
        }
    }
}

extension View {
    /// The accent color of the dark theme is too light under white text, so
    /// main buttons have the one of the light theme.
    func mainButton() -> some View { buttonStyle(.borderedProminent).tint(Color(red: 0.05, green: 0.48, blue: 0.42)) }

    /// Something short that lies over the list.
    fileprivate func note() -> some View {
        padding(.horizontal, 16).padding(.vertical, 10).background(.regularMaterial, in: .rect(cornerRadius: 20))
    }

    /// Asks before a rejection: it closes conversations for good.
    func rejectionAlert(isPresented: Binding<Bool>, count n: Int = 1, reject: @escaping () -> Void) -> some View {
        alert(
            n == 1 ? "Reject this message?" : "Reject \(n) messages?",
            isPresented: isPresented
        ) {
            Button("Reject", role: .destructive, action: reject)
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(n == 1 ? "Its conversation will close." : "Their conversations will close.")
        }
    }
}

private struct InboxRow: View {
    let row: Inbox.Row
    @Environment(Inbox.self) private var inbox

    var body: some View {
        HStack(alignment: .top, spacing: 4) {
            mark
            NavigationLink(value: Opened(id: row.id)) { text }.disabled(row.outcome != nil)
        }
        .listRowInsets(EdgeInsets(top: 0, leading: 6, bottom: 0, trailing: 16))
        .animation(.default, value: row.outcome)
    }

    private var text: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(row.message.sender).font(.headline)
                Spacer()
                Ago(date: row.message.createdAt).font(.subheadline).foregroundStyle(.secondary)
            }
            Text(row.message.summary)
            if let outcome = row.outcome {
                Text(outcome.text).font(.subheadline.bold()).foregroundStyle(outcome.fulfills(.approve) ? .green : .secondary)
            } else {
                MessageMarks(message: row.message)
            }
        }
        .padding(.vertical, 10)
    }

    @ViewBuilder private var mark: some View {
        if let outcome = row.outcome {
            Image(systemName: outcome.fulfills(.approve) ? "checkmark.circle.fill" : "xmark.circle")
                .foregroundStyle(outcome.fulfills(.approve) ? .green : .secondary)
                .font(.title2)
                .frame(width: 44, height: 44)
                .accessibilityHidden(true)
        } else {
            Toggle("Select: \(row.message.sender), \(row.message.summary)", isOn: Binding {
                inbox.selected.contains(row.id)
            } set: { isOn in
                inbox.tick(row.id, isOn)
            })
            .toggleStyle(Checkbox())
        }
    }
}

/// The size of the text and what the message means for its conversation.
struct MessageMarks: View {
    let message: PendingMessage

    var body: some View {
        HStack(spacing: 6) {
            Text(Int64(message.bodySize), format: .byteCount(style: .memory)).foregroundStyle(.secondary)
            if message.first { mark("new conversation") }
            if message.final { mark("final") }
        }
        .font(.footnote)
    }

    private func mark(_ text: String) -> some View {
        Text(text).padding(.horizontal, 7).padding(.vertical, 2).background(.tint.opacity(0.15), in: .capsule)
    }
}

/// "2 min. ago", kept up to date.
struct Ago: View {
    let date: Date

    var body: some View {
        TimelineView(.everyMinute) { now in
            if now.date.timeIntervalSince(date) < 60 {
                Text("now")
            } else {
                Text(date, format: .relative(presentation: .numeric, unitsStyle: .abbreviated))
            }
        }
    }
}

private struct Checkbox: ToggleStyle {
    func makeBody(configuration: Configuration) -> some View {
        Button {
            configuration.isOn.toggle()
        } label: {
            Image(systemName: configuration.isOn ? "checkmark.circle.fill" : "circle")
                .font(.title2)
                .foregroundStyle(configuration.isOn ? AnyShapeStyle(.tint) : AnyShapeStyle(.secondary))
                .frame(width: 44, height: 44)
                .contentShape(.rect)
        }
        .buttonStyle(.borderless)
        .accessibilityRepresentation { Toggle(isOn: configuration.$isOn) { configuration.label } }
    }
}

/// Says what has happened and goes away.
private struct Toast: View {
    let text: String
    @State private var isShown = true

    var body: some View {
        if isShown {
            Text(text)
                .font(.subheadline.bold())
                .note()
                .task {
                    // The task ends early when a message still covers the list,
                    // and starts again as soon as the list is seen.
                    guard (try? await Task.sleep(for: .seconds(0.3))) != nil else { return }
                    AccessibilityNotification.Announcement(text).post()
                    guard (try? await Task.sleep(for: .seconds(5))) != nil else { return }
                    withAnimation { isShown = false }
                }
        }
    }
}
