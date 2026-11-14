// swift-tools-version:6.0
import PackageDescription

let package = Package(
    name: "Preen",
    platforms: [.macOS(.v14)],
    products: [
        .library(name: "PreenKit", targets: ["PreenKit"]),
        .executable(name: "Preen", targets: ["Preen"]),
    ],
    targets: [
        .target(name: "PreenKit"),
        .target(name: "PreenUI", dependencies: ["PreenKit"]),
        .executableTarget(name: "Preen", dependencies: ["PreenKit", "PreenUI"]),
        .testTarget(name: "PreenKitTests", dependencies: ["PreenKit"]),
        .testTarget(name: "PreenUITests", dependencies: ["PreenUI", "PreenKit"]),
    ]
)
