import GateKit
import SwiftUI

/// One message with its whole text and what was said in the conversation before.
struct MessageView: View {
    let opened: Opened
    @Environment(Inbox.self) private var inbox
    @Environment(\.dismiss) private var dismiss
    @State private var message: OpenMessage
    @State private var expanded: Set<Int> = []
    @State private var isRejecting = false

    init(_ opened: Opened, _ session: Session) {
        self.opened = opened
        _message = State(initialValue: OpenMessage(opened.id, session))
    }

    var body: some View {
        Group {
            switch message.state {
            case .loading: ProgressView()
            case .shown(let detail): text(detail)
            case .notPending:
                ContentUnavailableView {
                    Label("No Longer Waiting", systemImage: "tray")
                } description: {
                    Text("This message has been decided or withdrawn.")
                } actions: {
                    Button("Back to Inbox") { leave(nil) }
                }
            case .failed(let problem):
                ContentUnavailableView {
                    Label("Couldn't Load the Message", systemImage: "wifi.exclamationmark")
                } description: {
                    Text(problem)
                } actions: {
                    Button("Try Again") { Task { await load() } }
                }
            }
        }
        .navigationTitle("Message")
        .navigationBarTitleDisplayMode(.inline)
        .toolbarVisibility(.hidden, for: .tabBar)
        .task { await load() }
        .rejectionAlert(isPresented: $isRejecting) { decide(.reject) }
    }

    private func text(_ detail: PendingDetail) -> some View {
        ScrollView {
            // Everything is lazy: a text may have hundreds of kilobytes.
            LazyVStack(alignment: .leading, spacing: 0) {
                header(detail.message).padding(.bottom, 16)
                LongText(detail.body, name: "body")
                if !detail.earlier.isEmpty {
                    Text("Earlier in the Conversation").font(.headline).padding(.top, 28).padding(.bottom, 4)
                    ForEach(detail.earlier.indices, id: \.self) { i in
                        earlier(detail.earlier[i], i)
                        if expanded.contains(i) { LongText(detail.earlier[i].body, name: "earlier \(i)").foregroundStyle(.secondary) }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding()
        }
        .safeAreaInset(edge: .bottom) {
            VStack(spacing: 10) {
                if let problem = message.problem {
                    Text(problem).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center)
                }
                DecisionButtons(isBusy: message.isDeciding) { isRejecting = true } approve: { decide(.approve) }
            }
            .padding(.horizontal)
            .padding(.vertical, 10)
            .background(.bar)
        }
    }

    private func header(_ message: PendingMessage) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                Text(message.sender).font(.headline)
                Spacer()
                Ago(date: message.createdAt).font(.subheadline).foregroundStyle(.secondary)
            }
            Text("To \(message.to)").font(.subheadline).foregroundStyle(.secondary)
            Text(message.summary).font(.title3.bold()).textSelection(.enabled)
            MessageMarks(message: message)
            Divider()
        }
    }

    private func earlier(_ earlier: EarlierMessage, _ i: Int) -> some View {
        Button {
            if expanded.remove(i) == nil { expanded.insert(i) }
        } label: {
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("\(earlier.from), \(earlier.stateText)").font(.footnote).foregroundStyle(.secondary)
                    Text(earlier.summary).foregroundStyle(.primary)
                }
                Spacer()
                Image(systemName: expanded.contains(i) ? "chevron.up" : "chevron.down").foregroundStyle(.secondary)
            }
            .multilineTextAlignment(.leading)
            .padding(.vertical, 10)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityHint(expanded.contains(i) ? "Hides the text." : "Shows the text.")
    }

    private func load() async {
        await message.load()
        if opened.isToReject, case .shown = message.state { isRejecting = true }
    }

    private func decide(_ verdict: Verdict) {
        Task { if await message.decide(verdict) { leave(verdict) } }
    }

    private func leave(_ verdict: Verdict?) {
        inbox.decided(opened.id, verdict)
        dismiss()
    }
}

/// The text exactly as it was sent: rendered Markdown would hide comments and
/// the addresses of links, and the agent reads both.
private struct LongText: View {
    private struct Piece: Identifiable { let id: String, text: Substring }
    private let pieces: [Piece]

    /// The name tells the pieces from those of other texts: a lazy stack loses
    /// views when their ids are equal.
    init(_ text: String, name: String) {
        pieces = GateKit.pieces(of: text).enumerated().map { Piece(id: "\(name) \($0)", text: $1) }
    }

    var body: some View {
        ForEach(pieces) { piece in
            // The next piece starts on a new line anyway.
            Text(verbatim: String(piece.text.last?.isNewline == true ? piece.text.dropLast() : piece.text))
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}
