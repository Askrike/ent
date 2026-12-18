import Foundation
import Observation

@MainActor
@Observable
public final class SignInModel {
    public enum Phase: Equatable {
        case enterServer
        case checking
        case approving(DeviceCode)
        case finishing
        case failed(String)
    }

    public var serverText: String
    public var tokenText = ""
    public private(set) var phase: Phase = .enterServer
    @ObservationIgnored private let transport: any HTTPTransport
    @ObservationIgnored private let deviceName: String
    @ObservationIgnored private var pollTask: Task<Void, Never>?
    @ObservationIgnored private var resolved: URL?
    @ObservationIgnored public var onSignedIn: (@MainActor (Credentials, User) -> Void)?

    public init(server: String = "", transport: any HTTPTransport, deviceName: String) {
        serverText = server
        self.transport = transport
        self.deviceName = deviceName
    }

    public var isBusy: Bool {
        switch phase {
        case .checking, .approving, .finishing: true
        default: false
        }
    }

    @ObservationIgnored private var lastCode: DeviceCode?

    public var userCode: String? {
        switch phase {
        case .approving(let code): code.userCode
        case .finishing: lastCode?.userCode
        default: nil
        }
    }

    public func resolveServer() async throws -> URL {
        guard let url = ServerURL.normalize(serverText) else {
            throw APIError(status: 0, message: "Enter the address of your ent server, like ent.example.com.")
        }
        let candidates = url == ServerURL.origin(url) ? [url] : [url, ServerURL.origin(url)]
        var lastError: (any Error)?
        for candidate in candidates {
            let client = APIClient(baseURL: candidate, token: nil, transport: transport)
            do {
                let status = try await client.status()
                if status.setupRequired {
                    throw APIError(status: 0, message: "This server isn't set up yet. Open it in a browser first to finish setup.")
                }
                if let base = ServerURL.normalize(status.baseUrl), Self.isDashboard(base, of: candidate) { return base }
                return candidate
            } catch let error as APIError where error.status == 0 {
                throw error
            } catch {
                lastError = error
            }
        }
        if let api = lastError as? APIError, api.status == 404 {
            throw APIError(status: 404, message: "That address doesn't look like an ent server.")
        }
        throw APIError(status: 0, message: lastError.map(Account.describe) ?? "Couldn't reach that server.")
    }

    public static let hostedServer = "ent.garden"

    static func isDashboard(_ base: URL, of typed: URL) -> Bool {
        guard let host = base.host?.lowercased(), let typedHost = typed.host?.lowercased() else { return false }
        if host == typedHost { return true }
        return host.hasSuffix("." + typedHost) && (base.scheme == "https" || base.scheme == typed.scheme)
    }

    public static func prefersOwnServer(_ lastServer: String) -> Bool {
        guard let host = ServerURL.normalize(lastServer)?.host?.lowercased() else { return false }
        return host != hostedServer && !host.hasSuffix("." + hostedServer)
    }

    public var signInPageHost: String? {
        let code: DeviceCode? = switch phase {
        case .approving(let code): code
        case .finishing: lastCode
        default: nil
        }
        return code.flatMap { URL(string: $0.verifyURL)?.host }
    }

    public func dismissFailure() {
        if case .failed = phase { phase = .enterServer }
    }

    public func beginHosted() async -> URL? {
        serverText = Self.hostedServer
        return await begin()
    }

    public func begin() async -> URL? {
        cancel()
        phase = .checking
        do {
            let server = try await resolveServer()
            resolved = server
            let client = APIClient(baseURL: server, token: nil, transport: transport)
            let code = try await client.startDeviceSignIn(name: deviceName)
            lastCode = code
            phase = .approving(code)
            poll(code, client: client)
            return URL(string: code.verifyURL)
        } catch {
            phase = .failed(Account.describe(error))
            return nil
        }
    }

    private func poll(_ code: DeviceCode, client: APIClient) {
        pollTask = Task { [weak self] in
            let deadline = code.expiresAt ?? Date().addingTimeInterval(600)
            let interval = Duration.milliseconds(max(code.intervalMS, 750))
            while !Task.isCancelled {
                try? await Task.sleep(for: interval)
                guard !Task.isCancelled else { return }
                if Date() > deadline {
                    self?.phase = .failed("The sign-in code expired. Try again.")
                    return
                }
                let poll: DevicePoll
                do {
                    poll = try await client.pollDeviceSignIn(code: code.code)
                } catch let error as APIError where error.status == 403 {
                    self?.phase = .failed(error.message)
                    return
                } catch {
                    continue
                }
                switch poll.status {
                case "approved" where !poll.token.isEmpty:
                    await self?.finish(token: poll.token)
                    return
                case "expired":
                    self?.phase = .failed("The sign-in code expired. Try again.")
                    return
                default:
                    continue
                }
            }
        }
    }

    public func signIn(withToken raw: String) async {
        let token = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard token.hasPrefix("ent_") else {
            phase = .failed("API tokens start with ent_. Create one in the dashboard under Settings → API tokens.")
            return
        }
        cancel()
        lastCode = nil
        phase = .checking
        do {
            resolved = try await resolveServer()
            await finish(token: token)
        } catch {
            phase = .failed(Account.describe(error))
        }
    }

    private func finish(token: String) async {
        guard let server = resolved else { return }
        phase = .finishing
        do {
            let user = try await APIClient(baseURL: server, token: token, transport: transport).me()
            onSignedIn?(Credentials(server: server, token: token, login: user.login), user)
        } catch let error as APIError where error.isUnauthorized {
            phase = .failed("That token isn't valid on this server.")
        } catch {
            phase = .failed(Account.describe(error))
        }
    }

    public func cancel() {
        pollTask?.cancel()
        pollTask = nil
        if isBusy { phase = .enterServer }
    }

    public func reset() {
        cancel()
        phase = .enterServer
    }
}
