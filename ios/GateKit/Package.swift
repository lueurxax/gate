// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "GateKit",
    platforms: [.iOS(.v26), .macOS(.v26)], // macOS only for the tests
    products: [.library(name: "GateKit", targets: ["GateKit"])],
    targets: [
        .target(name: "GateKit"),
        .testTarget(name: "GateKitTests", dependencies: ["GateKit"]),
    ]
)
