import Foundation
import Observation

@MainActor
@Observable
public final class AppModel {
    public private(set) var account: Account?
    public private(set) var signIn: SignInModel?
    public private(set) var notice: String?
    @ObservationIgnored public let store: any CredentialStore
    @ObservationIgnored public let transport: any HTTPTransport
    @ObservationIgnored private let deviceName: String
    @ObservationIgnored private let cacheFor: @Sendable (URL) -> DiskCache

    public init(store: any CredentialStore, transport: any HTTPTransport, deviceName: String, cacheFor: @escaping @Sendable (URL) -> DiskCache = DiskCache.standard) {
        self.store = store
        self.transport = transport
        self.deviceName = deviceName
        self.cacheFor = cacheFor
        if let credentials = store.load() {
            open(credentials)
        } else {
            showSignIn(server: "")
        }
    }

    private func open(_ credentials: Credentials) {
        let account = Account(credentials: credentials, transport: transport, cache: cacheFor(credentials.server))
        account.onUnauthorized = { [weak self] in
            self?.expire()
        }
        self.account = account
        signIn = nil
    }

    private func showSignIn(server: String) {
        let model = SignInModel(server: server, transport: transport, deviceName: deviceName)
        model.onSignedIn = { [weak self] credentials, _ in
            self?.complete(credentials)
        }
        signIn = model
    }

    private func complete(_ credentials: Credentials) {
        do {
            try store.save(credentials)
        } catch {
            signIn?.reset()
            notice = "Couldn't save your sign-in to the Keychain."
            return
        }
        notice = nil
        open(credentials)
        account?.activate()
    }

    private func expire() {
        guard let account else { return }
        account.deactivate()
        store.clear()
        let host = account.credentials.server.absoluteString
        self.account = nil
        notice = "Your sign-in expired. Sign in again to continue."
        showSignIn(server: host)
    }

    public func signOut() async {
        guard let account else { return }
        account.deactivate()
        try? await account.client.revokeCurrentToken()
        account.cache.clear()
        store.clear()
        let host = account.credentials.server.absoluteString
        self.account = nil
        notice = nil
        showSignIn(server: host)
    }

    public func dismissNotice() {
        notice = nil
    }
}
