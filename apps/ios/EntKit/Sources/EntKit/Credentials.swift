import Foundation
import Synchronization
#if canImport(Security)
import Security
#endif

public struct Credentials: Codable, Sendable, Equatable {
    public var server: URL
    public var token: String
    public var login: String

    public init(server: URL, token: String, login: String) {
        self.server = server
        self.token = token
        self.login = login
    }
}

public protocol CredentialStore: Sendable {
    func load() -> Credentials?
    func save(_ credentials: Credentials) throws
    func clear()
}

public final class MemoryCredentialStore: CredentialStore {
    private let stored: Mutex<Credentials?>

    public init(_ credentials: Credentials? = nil) {
        stored = Mutex(credentials)
    }

    public func load() -> Credentials? { stored.withLock { $0 } }
    public func save(_ credentials: Credentials) throws { stored.withLock { $0 = credentials } }
    public func clear() { stored.withLock { $0 = nil } }
}

#if canImport(Security)
public struct KeychainError: Error, Sendable {
    public var status: OSStatus
}

public final class KeychainCredentialStore: CredentialStore {
    private let service: String
    private let account = "credentials"

    public init(service: String = "com.askrike.ent.credentials") {
        self.service = service
    }

    private var query: [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
    }

    public func load() -> Credentials? {
        var request = query
        request[kSecReturnData as String] = true
        request[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: AnyObject?
        guard SecItemCopyMatching(request as CFDictionary, &result) == errSecSuccess, let data = result as? Data else { return nil }
        return try? JSONDecoder().decode(Credentials.self, from: data)
    }

    public func save(_ credentials: Credentials) throws {
        let data = try JSONEncoder().encode(credentials)
        let attributes: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        ]
        let status = SecItemUpdate(query as CFDictionary, attributes as CFDictionary)
        if status == errSecItemNotFound {
            var insert = query
            insert.merge(attributes) { $1 }
            let added = SecItemAdd(insert as CFDictionary, nil)
            guard added == errSecSuccess else { throw KeychainError(status: added) }
        } else if status != errSecSuccess {
            throw KeychainError(status: status)
        }
    }

    public func clear() {
        SecItemDelete(query as CFDictionary)
    }
}
#endif
