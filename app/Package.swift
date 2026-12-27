// swift-tools-version:6.0
import PackageDescription

let package = Package(
    name: "Preen",
    platforms: [.macOS(.v14)],
    products: [
        .library(name: "PreenKit", targets: ["PreenKit"]),
        .executable(name: "Preen", targets: ["Preen"]),
    ],
    dependencies: [
        // Sign-in and the person's files at Odin. Only PreenAccount uses it. The commit of version 0.6.1.
        .package(url: "https://github.com/iRavenIO/odin-swift.git", revision: "b024624da4d26e5dd2862e15027d1e7438db90f3"),
    ],
    targets: [
        .target(name: "PreenKit", exclude: ["README.md"]),
        .target(name: "PreenMonitorCore", exclude: ["README.md"]),
        .target(name: "PreenFilterCore", exclude: ["README.md"]),
        .executableTarget(
            name: "PreenMonitor", dependencies: ["PreenMonitorCore"], exclude: ["README.md"],
            linkerSettings: [.linkedLibrary("EndpointSecurity"), .linkedLibrary("bsm")]
        ),
        .executableTarget(name: "PreenFilter", dependencies: ["PreenFilterCore"], exclude: ["README.md"],
                          linkerSettings: [.linkedLibrary("bsm")]),
        .target(name: "PreenUI", dependencies: ["PreenKit"], exclude: ["README.md"]),
        .target(name: "PreenAccount",
                dependencies: ["PreenKit", .product(name: "Odin", package: "odin-swift")], exclude: ["README.md"]),
        .executableTarget(name: "Preen", dependencies: ["PreenKit", "PreenUI", "PreenAccount"], exclude: ["README.md"]),
        .testTarget(name: "PreenKitTests", dependencies: ["PreenKit"], exclude: ["README.md"]),
        .testTarget(name: "PreenAccountTests", dependencies: ["PreenAccount", "PreenKit"], exclude: ["README.md"]),
        .testTarget(name: "PreenUITests", dependencies: ["PreenUI", "PreenKit"], exclude: ["README.md"]),
        .testTarget(name: "PreenMonitorCoreTests", dependencies: ["PreenMonitorCore"], exclude: ["README.md"]),
        .testTarget(name: "PreenFilterCoreTests", dependencies: ["PreenFilterCore"], exclude: ["README.md"]),
    ]
)
