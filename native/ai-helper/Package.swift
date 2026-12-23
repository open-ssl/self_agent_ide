// swift-tools-version:6.2
import PackageDescription

let package = Package(
    name: "ai-helper",
    platforms: [.macOS("26.0")],
    targets: [
        .executableTarget(name: "ai-helper", path: "Sources/ai-helper")
    ]
)
