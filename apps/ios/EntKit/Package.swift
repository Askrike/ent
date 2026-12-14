// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "EntKit",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "EntKit", targets: ["EntKit"])
    ],
    targets: [
        .target(
            name: "EntKit",
            swiftSettings: [.enableUpcomingFeature("ExistentialAny")]
        ),
        .testTarget(
            name: "EntKitTests",
            dependencies: ["EntKit"],
            resources: [.copy("Fixtures")]
        )
    ]
)
