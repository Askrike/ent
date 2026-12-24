import Foundation
import Observation

public struct AppConnection: Decodable, Sendable, Equatable {
    public var account: String
    public var identity: String
    public var status: String
    public var error: String
    public var tools: Int

    enum CodingKeys: String, CodingKey {
        case account, identity, status, error, tools
    }

    public init(account: String = "", identity: String = "", status: String = "connected", error: String = "", tools: Int = 0) {
        self.account = account
        self.identity = identity
        self.status = status
        self.error = error
        self.tools = tools
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        account = c.value(.account, or: "")
        identity = c.value(.identity, or: "")
        status = c.value(.status, or: "")
        error = c.value(.error, or: "")
        tools = c.value(.tools, or: 0)
    }

    public var needsSignIn: Bool { status == "needs_reauth" }
}

public struct AppEntry: Decodable, Sendable, Equatable, Identifiable {
    public struct Auth: Decodable, Sendable, Equatable {
        public var kind: String
        public var shared: Bool

        enum CodingKeys: String, CodingKey {
            case kind, shared
        }

        public init(kind: String = "oauth", shared: Bool = false) {
            self.kind = kind
            self.shared = shared
        }

        public init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            kind = c.value(.kind, or: "")
            shared = c.value(.shared, or: false)
        }
    }

    public var id: String
    public var name: String
    public var auth: Auth
    public var enabled: Bool
    public var ready: Bool
    public var connections: [AppConnection]

    enum CodingKeys: String, CodingKey {
        case id, name, auth, enabled, ready, connection, connections
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = c.value(.name, or: id)
        auth = c.value(.auth, or: Auth())
        enabled = c.value(.enabled, or: false)
        ready = c.value(.ready, or: false)
        let single: AppConnection? = c.optional(.connection)
        connections = c.optional(.connections) ?? (single.map { [$0] } ?? [])
    }

    public var connectsItself: Bool { auth.kind == "none" || (auth.kind == "key" && auth.shared) }
    public var takesPersonalKey: Bool { auth.kind == "key" && !auth.shared }
}

public struct ConnectedApp: Sendable, Equatable, Identifiable {
    public var app: AppEntry
    public var connection: AppConnection

    public var id: String { "\(app.id)/\(connection.account)" }

    public var title: String {
        connection.account.isEmpty ? app.name : "\(app.name) (\(connection.account))"
    }

    public var status: String {
        if connection.needsSignIn { return "Needs sign-in again" }
        let tools = connection.tools
        let connected = tools > 0 ? "Connected · \(tools) \(tools == 1 ? "tool" : "tools")" : "Connected"
        return connection.identity.isEmpty ? connected : "\(connected) · \(connection.identity)"
    }

    public var canDisconnect: Bool { !app.connectsItself }

    public var signsInAgainHere: Bool { connection.needsSignIn && app.ready && !app.takesPersonalKey && !app.connectsItself }
}

@MainActor
@Observable
public final class AppsModel {
    public let account: Account
    public private(set) var connected: [ConnectedApp] = []
    public private(set) var loaded = false
    public private(set) var disconnecting: Set<String> = []
    public var error: String?

    public init(account: Account) {
        self.account = account
    }

    public func load() async {
        do {
            let apps = try await account.client.appCatalog()
            connected = apps
                .filter(\.enabled)
                .flatMap { app in app.connections.map { ConnectedApp(app: app, connection: $0) } }
                .sorted { $0.title.localizedCaseInsensitiveCompare($1.title) == .orderedAscending }
            error = nil
        } catch {
            if !loaded { self.error = Account.describe(error) }
        }
        loaded = true
    }

    public func disconnect(_ row: ConnectedApp) async {
        guard !disconnecting.contains(row.id) else { return }
        disconnecting.insert(row.id)
        defer { disconnecting.remove(row.id) }
        do {
            try await account.client.disconnectApp(row.app.id, account: row.connection.account)
            connected.removeAll { $0.id == row.id }
        } catch {
            self.error = Account.failure("Could not disconnect \(row.title)", error)
        }
    }

    public func signInAgainURL(_ row: ConnectedApp) -> URL {
        account.client.appAuthorizeURL(row.app.id, account: row.connection.account)
    }

    public var moreURL: URL {
        account.client.dashboardURL("/settings/apps")
    }

    public nonisolated static func disconnectQuestion(_ row: ConnectedApp) -> String {
        "Disconnect \(row.title)?"
    }

    public nonisolated static let disconnectNote = "Claude in your sandboxes loses its tools, also in running sessions. You can connect it again any time."
}
