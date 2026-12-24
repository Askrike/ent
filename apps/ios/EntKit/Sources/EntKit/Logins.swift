import Foundation
import Observation

extension SavedLogin {
    public static let providers = ["google.com": "Google", "github.com": "GitHub", "microsoft.com": "Microsoft", "apple.com": "Apple"]

    public var siteName: String {
        var host = site
        for scheme in ["https://", "http://"] where host.hasPrefix(scheme) { host = String(host.dropFirst(scheme.count)) }
        if host.hasPrefix("www.") { host = String(host.dropFirst(4)) }
        let name = host.split(separator: "/", omittingEmptySubsequences: false).first.map(String.init) ?? ""
        return name.isEmpty ? site : name
    }

    public var viaName: String {
        Self.providers[via] ?? via
    }

    var filledFields: [LoginField] {
        let all = fields.isEmpty ? LoginField.defaults : fields
        guard let filled else { return all.filter { !$0.isTOTP || hasTotp } }
        return all.filter { filled.contains($0.name) }
    }

    public var forgetsText: String {
        if !via.isEmpty { return "ent forgets that this site signs in with \(viaName)." }
        let labels = filledFields.map { $0.label.lowercased() }
        let joined: String
        switch labels.count {
        case 0: joined = "values"
        case 1: joined = labels[0]
        default: joined = labels.dropLast().joined(separator: ", ") + " and " + labels[labels.count - 1]
        }
        return "ent forgets the \(joined) of this login."
    }

    public var deleteQuestion: String { "Delete the \(siteName) login?" }

    public var deleteNote: String {
        "\(forgetsText) Sandboxes that are signed in stay signed in until the site signs them out."
    }

    public var detail: String {
        var parts = [account]
        if hasTotp { parts.append("2FA") }
        if !via.isEmpty { parts.append("via \(viaName)") }
        return parts.joined(separator: " · ")
    }
}

@MainActor
@Observable
public final class LoginsModel {
    public let account: Account
    public private(set) var logins: [SavedLogin] = []
    public private(set) var loaded = false
    public private(set) var deleting: Set<String> = []
    public var error: String?

    public init(account: Account) {
        self.account = account
    }

    public func load() async {
        do {
            logins = try await account.client.savedLogins().sorted { $0.siteName.localizedCaseInsensitiveCompare($1.siteName) == .orderedAscending }
            error = nil
        } catch {
            if !loaded { self.error = Account.describe(error) }
        }
        loaded = true
    }

    public func usedBy(_ login: SavedLogin) -> String {
        let names = login.sandboxes.map { id in account.sandbox(id)?.name ?? id }
        return names.isEmpty ? "No sandbox" : "Used by " + names.joined(separator: ", ")
    }

    public func delete(_ login: SavedLogin) async {
        guard !deleting.contains(login.id) else { return }
        deleting.insert(login.id)
        defer { deleting.remove(login.id) }
        do {
            try await account.client.deleteSavedLogin(login.id)
            logins.removeAll { $0.id == login.id }
        } catch {
            self.error = Account.failure("Could not delete the \(login.siteName) login", error)
        }
    }

    public var dashboardURL: URL {
        account.client.dashboardURL("/settings/logins")
    }
}
