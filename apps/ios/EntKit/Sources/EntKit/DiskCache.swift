import Foundation

public struct CachedState: Codable, Sendable {
    public var sandboxes: [Sandbox]
    public var sessions: [ClaudeSession]
    public var user: User?
    public var savedAt: Date

    public init(sandboxes: [Sandbox], sessions: [ClaudeSession], user: User?, savedAt: Date = Date()) {
        self.sandboxes = sandboxes
        self.sessions = sessions
        self.user = user
        self.savedAt = savedAt
    }
}

public struct DiskCache: Sendable {
    public let directory: URL

    public init(directory: URL) {
        self.directory = directory
    }

    public static func standard(for server: URL) -> DiskCache {
        let base = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first ?? FileManager.default.temporaryDirectory
        let name = (server.host ?? "server").replacingOccurrences(of: ":", with: "_")
        return DiskCache(directory: base.appendingPathComponent("ent", isDirectory: true).appendingPathComponent(name, isDirectory: true))
    }

    private var stateURL: URL { directory.appendingPathComponent("state.json") }

    private func transcriptURL(_ key: SessionKey) -> URL {
        let safe = (key.sandboxId + "_" + key.sessionId).filter { $0.isLetter || $0.isNumber || $0 == "-" || $0 == "_" }
        return directory.appendingPathComponent("transcripts", isDirectory: true).appendingPathComponent(safe + ".json")
    }

    public func loadState() -> CachedState? {
        guard let data = try? Data(contentsOf: stateURL) else { return nil }
        return try? JSON.decoder().decode(CachedState.self, from: data)
    }

    public func saveState(_ state: CachedState) {
        write(state, to: stateURL)
    }

    public static let transcriptTail = 400

    public func loadTranscript(_ key: SessionKey) -> [SessionEvent]? {
        guard let data = try? Data(contentsOf: transcriptURL(key)) else { return nil }
        return try? JSON.decoder().decode([SessionEvent].self, from: data)
    }

    public func saveTranscript(_ key: SessionKey, events: [SessionEvent]) {
        write(Array(events.suffix(DiskCache.transcriptTail)), to: transcriptURL(key))
    }

    public func pruneTranscripts(keeping keys: Set<SessionKey>, limit: Int = 40) {
        let folder = directory.appendingPathComponent("transcripts", isDirectory: true)
        guard let files = try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: [.contentModificationDateKey]) else { return }
        let keep = Set(keys.map { transcriptURL($0).lastPathComponent })
        let dated = files.map { url in (url, (try? url.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast) }
        let ordered = dated.sorted { $0.1 > $1.1 }
        for (index, entry) in ordered.enumerated() where index >= limit || !keep.contains(entry.0.lastPathComponent) {
            try? FileManager.default.removeItem(at: entry.0)
        }
    }

    public func clear() {
        try? FileManager.default.removeItem(at: directory)
    }

    private func write<T: Encodable>(_ value: T, to url: URL) {
        do {
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            let data = try JSON.encoder().encode(value)
            try data.write(to: url, options: [.atomic])
        } catch {}
    }
}
