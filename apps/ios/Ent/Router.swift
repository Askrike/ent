import Foundation
import Observation
import EntKit

enum Route: Hashable {
    case session(SessionKey)
    case sandbox(String)
    case routine(String)
}

enum AppTab: Hashable {
    case sessions
    case sandboxes
    case routines
    case settings
}

@MainActor
@Observable
final class Router {
    static let shared = Router()

    enum Target: Equatable {
        case session(SessionKey)
        case named(sandbox: String, session: String)
    }

    var target: Target?
    var tab: AppTab = .sessions

    func show(_ key: SessionKey) {
        tab = .sessions
        target = .session(key)
    }

    func open(_ url: URL) {
        guard let link = SessionLink.parse(url) else { return }
        tab = .sessions
        target = .named(sandbox: link.sandboxName, session: link.sessionId)
    }

    func resolve(in account: Account) -> SessionKey? {
        switch target {
        case .session(let key):
            return key
        case .named(let sandbox, let session):
            guard let id = account.sandbox(named: sandbox)?.id else { return nil }
            return SessionKey(sandboxId: id, sessionId: account.fullSessionId(session, inSandbox: id))
        case nil:
            return nil
        }
    }
}
