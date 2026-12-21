import SwiftUI
import Network
import EntKit

@main
struct EntApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var app = Launch.makeModel()
    @State private var router = Router.shared
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(app)
                .environment(router)
                .onOpenURL { router.open($0) }
                .task {
                    var edge = NetworkEdge()
                    for await online in NetworkPaths.updates() {
                        if edge.update(online: online) { app.account?.networkReturned() }
                    }
                }
        }
        .onChange(of: app.account == nil) { _, signedOut in
            if signedOut { BackgroundRefresh.forget() }
        }
        .onChange(of: scenePhase) { _, phase in
            guard let account = app.account else { return }
            switch phase {
            case .active:
                account.activate()
            case .background:
                account.deactivate()
                BackgroundRefresh.remember(account.sessions)
                BackgroundRefresh.schedule()
            default:
                break
            }
        }
    }
}

enum Launch {
    static let arguments = ProcessInfo.processInfo.arguments
    static let isDemo = arguments.contains("-demo") || arguments.contains("-demo-signed-out")

    @MainActor
    static func makeModel() -> AppModel {
        if arguments.contains("-demo-signed-out") {
            return AppModel(store: MemoryCredentialStore(), transport: DemoTransport(), deviceName: deviceName) { _ in demoCache() }
        }
        if arguments.contains("-demo") {
            return AppModel(store: MemoryCredentialStore(DemoTransport.credentials), transport: DemoTransport(), deviceName: deviceName) { _ in demoCache() }
        }
        return AppModel(store: KeychainCredentialStore(), transport: URLSessionTransport(), deviceName: deviceName)
    }

    static func demoCache() -> DiskCache {
        DiskCache(directory: FileManager.default.temporaryDirectory.appendingPathComponent("ent-demo-\(UUID().uuidString)", isDirectory: true))
    }

    static var deviceName: String {
        UIDevice.current.userInterfaceIdiom == .pad ? "ent for iPad" : "ent for iPhone"
    }
}

enum NetworkPaths {
    static func updates() -> AsyncStream<Bool> {
        AsyncStream { continuation in
            let monitor = NWPathMonitor()
            monitor.pathUpdateHandler = { path in continuation.yield(path.status == .satisfied) }
            continuation.onTermination = { _ in monitor.cancel() }
            monitor.start(queue: DispatchQueue(label: "ent.network-paths"))
        }
    }
}
