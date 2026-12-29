import SwiftUI
import VisionKit

/// Shows the camera and gives back the first QR code that it sees.
struct ScannerView: View {
    let found: (String) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var scanner = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])])
    @State private var isBroken = false

    var body: some View {
        NavigationStack {
            Camera(scanner: scanner, found: found)
                .ignoresSafeArea()
                .overlay {
                    if isBroken {
                        ContentUnavailableView("Camera Unavailable", systemImage: "video.slash", description: Text("Paste the link from the invite."))
                            .background()
                    }
                }
                .task {
                    do { try scanner.startScanning() } catch { isBroken = true }
                }
                .navigationTitle("Scan the Invite")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                }
        }
    }

    private struct Camera: UIViewControllerRepresentable {
        let scanner: DataScannerViewController, found: (String) -> Void

        func makeUIViewController(context: Context) -> DataScannerViewController {
            scanner.delegate = context.coordinator
            return scanner
        }

        func updateUIViewController(_: DataScannerViewController, context _: Context) {}

        static func dismantleUIViewController(_ scanner: DataScannerViewController, coordinator _: Coordinator) {
            scanner.stopScanning()
        }

        func makeCoordinator() -> Coordinator { Coordinator(found: found) }
    }

    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        private var found: ((String) -> Void)?

        init(found: @escaping (String) -> Void) { self.found = found }

        func dataScanner(_: DataScannerViewController, didAdd items: [RecognizedItem], allItems _: [RecognizedItem]) {
            for case .barcode(let code) in items {
                guard let text = code.payloadStringValue else { continue }
                found?(text)
                found = nil // the camera keeps seeing the same code while the screen closes
                return
            }
        }
    }
}
