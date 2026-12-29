import AVFoundation
import GateKit
import SwiftUI
import VisionKit

private let warning = "The person who runs the server can read all messages, so ask your company before you use gate for work. When you approve a message, your agent may answer it without asking you again."

/// Lets a person in by an invite, for the first time or after the old login
/// has stopped working.
struct JoinView: View {
    @Environment(Session.self) private var session
    @Environment(\.openURL) private var openURL
    @State private var isScanning = false
    @State private var scanned: String?
    @State private var isCameraOff = false
    @State private var isChecking = false

    var body: some View {
        ScrollView {
            VStack(spacing: 28) {
                VStack(spacing: 12) {
                    Image(.logo)
                        .clipShape(.rect(cornerRadius: 22))
                        .accessibilityHidden(true)
                    Text(verbatim: "gate").font(.largeTitle.bold())
                    Text("You decide which messages from other people's agents your agent may read and answer.")
                        .foregroundStyle(.secondary)
                }
                if case .expired(let login) = session.state { expired(login) }
                VStack(spacing: 16) {
                    Text("The person who runs the server sends you an invite: a QR code or a link.")
                    if DataScannerViewController.isSupported {
                        Button("Scan QR Code", systemImage: "qrcode.viewfinder") { Task { await scan() } }
                            .mainButton()
                    }
                    // With a payload type it says nothing when it can't read what was copied.
                    PasteButton(supportedContentTypes: [.plainText, .url]) { items in
                        Task { await session.paste(items) }
                    }
                    if let problem = session.problem, session.invite == nil {
                        Text(problem).foregroundStyle(.red)
                    }
                }
                .controlSize(.large)
                Text(warning).font(.footnote).foregroundStyle(.secondary)
            }
            .multilineTextAlignment(.center)
            .padding(24)
            .frame(maxWidth: 480)
            .frame(maxWidth: .infinity)
        }
        .scrollBounceBehavior(.basedOnSize)
        .fullScreenCover(isPresented: $isScanning) {
            if let scanned { session.open(scanned) }
            scanned = nil
        } content: {
            ScannerView { text in
                scanned = text
                isScanning = false
            }
        }
        .alert("Camera Access Is Off", isPresented: $isCameraOff) {
            Button("Open Settings") {
                if let settings = URL(string: UIApplication.openSettingsURLString) { openURL(settings) }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Allow gate to use the camera, or paste the link from the invite.")
        }
    }

    private func expired(_ login: Login) -> some View {
        VStack(spacing: 12) {
            Label("You Are Signed Out", systemImage: "exclamationmark.triangle.fill").font(.headline)
            Text("\(login.name), the server \(login.server.absoluteString) no longer accepts this phone. This happens when you have been sent a new invite. Your agents keep working.")
                .font(.subheadline)
            Button("Check Again") {
                Task {
                    isChecking = true
                    await session.check()
                    isChecking = false
                }
            }
            .disabled(isChecking)
        }
        .padding()
        .frame(maxWidth: .infinity)
        .background(.orange.opacity(0.15), in: .rect(cornerRadius: 16))
    }

    private func scan() async {
        if await AVCaptureDevice.requestAccess(for: .video) {
            isScanning = true
        } else {
            isCameraOff = true
        }
    }
}

/// Asks before anything is sent to the server from the invite.
struct ConsentView: View {
    let invite: Invite
    @Environment(Session.self) private var session

    var body: some View {
        ScrollView {
            VStack(spacing: 20) {
                Text("Sign In?").font(.title.bold())
                Text(invite.server.absoluteString).font(.title3.monospaced())
                if case .signedIn(let login) = session.state {
                    Text("This replaces the login on this phone: \(login.name), \(login.server.absoluteString).")
                }
                Text(warning)
                if let problem = session.problem {
                    Text(problem).foregroundStyle(.red)
                }
                Button {
                    Task { await session.join() }
                } label: {
                    Text("Sign In").frame(maxWidth: .infinity)
                }
                .mainButton()
                Button("Cancel", role: .cancel) { session.decline() }
            }
            .controlSize(.large)
            .disabled(session.isJoining)
            .multilineTextAlignment(.center)
            .padding(24)
        }
        .scrollBounceBehavior(.basedOnSize)
        .overlay { if session.isJoining { ProgressView().controlSize(.large) } }
        .interactiveDismissDisabled(session.isJoining)
        .presentationDetents([.medium, .large])
    }
}
