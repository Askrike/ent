import Foundation
import Observation

public enum PageTone: String, Codable, Sendable, Equatable {
    case none = ""
    case info, success, warning, error

    public init(from decoder: any Decoder) throws {
        let raw = (try? decoder.singleValueContainer().decode(String.self)) ?? ""
        self = PageTone(rawValue: raw) ?? .none
    }
}

public struct PageRef: Codable, Sendable, Equatable, Hashable, Identifiable {
    public var extensionName: String
    public var page: String
    public var title: String
    public var place: String
    public var path: String
    public var keywords: [String]

    enum CodingKeys: String, CodingKey {
        case extensionName = "extension"
        case page = "id"
        case title, place, path, keywords
    }

    public init(extensionName: String, page: String, title: String, place: String = PageRef.settings, path: String = "", keywords: [String] = []) {
        self.extensionName = extensionName
        self.page = page
        self.title = title
        self.place = place
        self.path = path
        self.keywords = keywords
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        extensionName = c.value(.extensionName, or: "")
        page = c.value(.page, or: "")
        title = c.value(.title, or: "")
        place = c.value(.place, or: "")
        path = c.value(.path, or: "")
        keywords = c.value(.keywords, or: [])
    }

    public static let settings = "settings"

    public var id: String { extensionName + "/" + page }

    public var isSettings: Bool { place == PageRef.settings && !extensionName.isEmpty && !page.isEmpty }

    public var displayTitle: String { title.isEmpty ? page : title }

    public static func link(_ url: URL, on server: URL) -> PageRef? {
        guard url.host?.lowercased() == server.host?.lowercased(), url.port == server.port else { return nil }
        let parts = url.path.split(separator: "/").map(String.init)
        guard parts.count == 4, parts[0] == "settings", parts[1] == "x", !parts[2].isEmpty, !parts[3].isEmpty else { return nil }
        let title = parts[3].prefix(1).uppercased() + parts[3].dropFirst()
        return PageRef(extensionName: parts[2], page: parts[3], title: title, path: url.path)
    }
}

public struct PageStat: Codable, Sendable, Equatable {
    public var label: String
    public var value: String
    public var note: String
    public var tone: PageTone

    enum CodingKeys: String, CodingKey {
        case label, value, note, tone
    }

    public init(label: String, value: String, note: String = "", tone: PageTone = .none) {
        self.label = label
        self.value = value
        self.note = note
        self.tone = tone
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = c.value(.label, or: "")
        value = c.value(.value, or: "")
        note = c.value(.note, or: "")
        tone = c.value(.tone, or: .none)
    }
}

public struct PageColumn: Codable, Sendable, Equatable {
    public var label: String
    public var numeric: Bool

    enum CodingKeys: String, CodingKey {
        case label, numeric
    }

    public init(label: String, numeric: Bool = false) {
        self.label = label
        self.numeric = numeric
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = c.value(.label, or: "")
        numeric = c.value(.numeric, or: false)
    }
}

public struct PageTableRow: Codable, Sendable, Equatable {
    public var cells: [String]
    public var href: String
    public var strong: Bool

    enum CodingKeys: String, CodingKey {
        case cells, href, strong
    }

    public init(cells: [String], href: String = "", strong: Bool = false) {
        self.cells = cells
        self.href = href
        self.strong = strong
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        cells = c.value(.cells, or: [])
        href = c.value(.href, or: "")
        strong = c.value(.strong, or: false)
    }

    public var url: URL? { PageLink.url(href) }
}

public struct PageTable: Codable, Sendable, Equatable {
    public var columns: [PageColumn]
    public var rows: [PageTableRow]
    public var empty: String

    enum CodingKeys: String, CodingKey {
        case columns, rows, empty
    }

    public init(columns: [PageColumn], rows: [PageTableRow], empty: String = "") {
        self.columns = columns
        self.rows = rows
        self.empty = empty
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        columns = c.lossy(.columns)
        rows = c.lossy(.rows)
        empty = c.value(.empty, or: "")
    }

    public struct Cell: Sendable, Equatable {
        public var label: String
        public var value: String
    }

    public func title(_ row: PageTableRow) -> String {
        row.cells.first ?? ""
    }

    public func details(_ row: PageTableRow) -> [Cell] {
        cells(row, numeric: false)
    }

    public func figures(_ row: PageTableRow) -> [Cell] {
        cells(row, numeric: true)
    }

    public func spoken(_ row: PageTableRow) -> String {
        row.cells.enumerated().compactMap { index, value in
            guard !value.isEmpty else { return nil }
            let label = index < columns.count ? columns[index].label : ""
            return label.isEmpty || index == 0 ? value : "\(label): \(value)"
        }.joined(separator: ", ")
    }

    private func cells(_ row: PageTableRow, numeric: Bool) -> [Cell] {
        row.cells.enumerated().compactMap { index, value in
            guard index > 0, !value.isEmpty else { return nil }
            let column = index < columns.count ? columns[index] : PageColumn(label: "")
            guard column.numeric == numeric else { return nil }
            return Cell(label: column.label, value: value)
        }
    }
}

public struct PageAction: Codable, Sendable, Equatable, Hashable, Identifiable {
    public var id: String
    public var label: String
    public var primary: Bool
    public var danger: Bool
    public var disabled: Bool
    public var confirm: String
    public var values: [String: String]

    enum CodingKeys: String, CodingKey {
        case id, label, primary, danger, disabled, confirm, values
    }

    public init(id: String, label: String, primary: Bool = false, danger: Bool = false, disabled: Bool = false, confirm: String = "", values: [String: String] = [:]) {
        self.id = id
        self.label = label
        self.primary = primary
        self.danger = danger
        self.disabled = disabled
        self.confirm = confirm
        self.values = values
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        label = c.value(.label, or: "")
        primary = c.value(.primary, or: false)
        danger = c.value(.danger, or: false)
        disabled = c.value(.disabled, or: false)
        confirm = c.value(.confirm, or: "")
        values = c.value(.values, or: [:])
    }

    public var title: String { label.isEmpty ? id : label }
}

public struct PageChoice: Codable, Sendable, Equatable {
    public var title: String
    public var detail: String
    public var points: [String]
    public var current: Bool
    public var action: PageAction?

    enum CodingKeys: String, CodingKey {
        case title, detail, points, current, action
    }

    public init(title: String, detail: String = "", points: [String] = [], current: Bool = false, action: PageAction? = nil) {
        self.title = title
        self.detail = detail
        self.points = points
        self.current = current
        self.action = action
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = c.value(.title, or: "")
        detail = c.value(.detail, or: "")
        points = c.value(.points, or: [])
        current = c.value(.current, or: false)
        action = c.optional(.action)
    }
}

public enum PageFieldKind: String, Codable, Sendable, Equatable {
    case text, email, number

    public init(from decoder: any Decoder) throws {
        let raw = (try? decoder.singleValueContainer().decode(String.self)) ?? ""
        self = PageFieldKind(rawValue: raw) ?? .text
    }
}

public struct PageField: Codable, Sendable, Equatable {
    public var name: String
    public var label: String
    public var kind: PageFieldKind
    public var value: String
    public var placeholder: String
    public var required: Bool

    enum CodingKeys: String, CodingKey {
        case name, label, kind, value, placeholder, required
    }

    public init(name: String, label: String, kind: PageFieldKind = .text, value: String = "", placeholder: String = "", required: Bool = false) {
        self.name = name
        self.label = label
        self.kind = kind
        self.value = value
        self.placeholder = placeholder
        self.required = required
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        label = c.value(.label, or: "")
        kind = c.value(.kind, or: .text)
        value = c.value(.value, or: "")
        placeholder = c.value(.placeholder, or: "")
        required = c.value(.required, or: false)
    }

    public var title: String { label.isEmpty ? name : label }

    public func problem(_ raw: String) -> String? {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedLabel = label.trimmingCharacters(in: .whitespaces)
        let name = trimmedLabel.isEmpty ? "This field" : trimmedLabel
        if value.isEmpty {
            return required ? "\(name) is required." : nil
        }
        switch kind {
        case .email:
            let looksLikeEmail = value.contains("@") && !value.hasPrefix("@") && !value.hasSuffix("@") && !value.contains(where: \.isWhitespace)
            return looksLikeEmail ? nil : "\(name) needs an email address."
        case .number:
            guard let number = Double(value), number.isFinite else { return "\(name) needs a number." }
            return nil
        case .text:
            return nil
        }
    }
}

public struct PageSection: Codable, Sendable, Equatable {
    public var title: String
    public var note: String
    public var tone: PageTone
    public var text: String
    public var stats: [PageStat]
    public var table: PageTable?
    public var choices: [PageChoice]
    public var fields: [PageField]
    public var actions: [PageAction]
    public var footnote: String

    enum CodingKeys: String, CodingKey {
        case title, note, tone, text, stats, table, choices, fields, actions, footnote
    }

    public init(title: String = "", note: String = "", tone: PageTone = .none, text: String = "", stats: [PageStat] = [], table: PageTable? = nil, choices: [PageChoice] = [], fields: [PageField] = [], actions: [PageAction] = [], footnote: String = "") {
        self.title = title
        self.note = note
        self.tone = tone
        self.text = text
        self.stats = stats
        self.table = table
        self.choices = choices
        self.fields = fields
        self.actions = actions
        self.footnote = footnote
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = c.value(.title, or: "")
        note = c.value(.note, or: "")
        tone = c.value(.tone, or: .none)
        text = c.value(.text, or: "")
        stats = c.lossy(.stats)
        table = c.optional(.table)
        choices = c.lossy(.choices)
        fields = c.lossy(.fields)
        actions = c.lossy(.actions)
        footnote = c.value(.footnote, or: "")
    }
}

public struct Page: Codable, Sendable, Equatable {
    public var extensionName: String
    public var page: String
    public var title: String
    public var sections: [PageSection]

    enum CodingKeys: String, CodingKey {
        case extensionName = "extension"
        case page = "id"
        case title, sections
    }

    public init(extensionName: String, page: String, title: String, sections: [PageSection]) {
        self.extensionName = extensionName
        self.page = page
        self.title = title
        self.sections = sections
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        extensionName = c.value(.extensionName, or: "")
        page = c.value(.page, or: "")
        title = c.value(.title, or: "")
        sections = c.lossy(.sections)
    }
}

public struct PageActionResult: Codable, Sendable, Equatable {
    public var message: String
    public var tone: PageTone
    public var open: String

    enum CodingKeys: String, CodingKey {
        case message, tone, open
    }

    public init(message: String = "", tone: PageTone = .none, open: String = "") {
        self.message = message
        self.tone = tone
        self.open = open
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        message = c.value(.message, or: "")
        tone = c.value(.tone, or: .none)
        open = c.value(.open, or: "")
    }

    public var openURL: URL? { PageLink.url(open) }
}

private struct Lossy<T: Decodable>: Decodable {
    var value: T?

    init(from decoder: any Decoder) throws {
        value = try? T(from: decoder)
    }
}

extension KeyedDecodingContainer {
    func lossy<T: Decodable>(_ key: Key) -> [T] {
        let items: [Lossy<T>] = value(key, or: [])
        return items.compactMap(\.value)
    }
}

enum PageLink {
    static func url(_ href: String) -> URL? {
        guard !href.isEmpty, let url = URL(string: href), url.scheme == "https" || url.scheme == "http", url.host != nil else { return nil }
        return url
    }
}

extension APIClient {
    static func pagePath(_ ref: PageRef) -> String {
        "/api/v1/pages/\(segment(ref.extensionName))/\(segment(ref.page))"
    }

    public func page(_ ref: PageRef) async throws -> Page {
        try await get(APIClient.pagePath(ref))
    }

    public func runPageAction(_ ref: PageRef, action: String, values: [String: String]) async throws -> PageActionResult {
        struct Body: Encodable { var values: [String: String] }
        let data = try await call("POST", APIClient.pagePath(ref) + "/actions/\(APIClient.segment(action))", body: Body(values: values))
        if data.isEmpty { return PageActionResult() }
        return try JSON.decoder().decode(PageActionResult.self, from: data)
    }
}

public struct PageNotice: Sendable, Equatable {
    public var message: String
    public var tone: PageTone

    public init(message: String, tone: PageTone = .none) {
        self.message = message
        self.tone = tone
    }
}

@MainActor
@Observable
public final class PageModel {
    public let account: Account
    public let ref: PageRef
    public private(set) var page: Page?
    public private(set) var loading = false
    public private(set) var loadError: ShownError?
    public private(set) var running: String?
    public private(set) var notice: PageNotice?
    public var failure: ShownError?
    public private(set) var waitingForReturn = false
    private var values: [String: String] = [:]
    private var edited: Set<String> = []

    public init(account: Account, ref: PageRef) {
        self.account = account
        self.ref = ref
    }

    public var title: String {
        if let title = page?.title, !title.isEmpty { return title }
        return ref.displayTitle
    }

    public func load() async {
        loading = true
        defer { loading = false }
        do {
            let fresh = try await account.client.page(ref)
            apply(fresh)
            loadError = nil
        } catch {
            if page == nil { loadError = ShownError(error) } else { failure = ShownError(error) }
        }
    }

    private func apply(_ fresh: Page) {
        var next: [String: String] = [:]
        var kept: Set<String> = []
        for (index, section) in fresh.sections.enumerated() {
            for field in section.fields {
                let key = PageModel.key(index, field.name)
                if edited.contains(key), let typed = values[key] {
                    next[key] = typed
                    kept.insert(key)
                } else {
                    next[key] = field.value
                }
            }
        }
        values = next
        edited = kept
        page = fresh
    }

    private static func key(_ section: Int, _ name: String) -> String {
        "\(section)\u{1F}\(name)"
    }

    public func value(section: Int, field: String) -> String {
        values[PageModel.key(section, field)] ?? ""
    }

    public func setValue(_ value: String, section: Int, field: String) {
        let key = PageModel.key(section, field)
        values[key] = value
        edited.insert(key)
    }

    public func values(for action: PageAction, section: Int) -> [String: String] {
        var out: [String: String] = [:]
        if let fields = page?.sections[safe: section]?.fields {
            for field in fields {
                out[field.name] = value(section: section, field: field.name).trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }
        for (name, value) in action.values {
            out[name] = value
        }
        return out
    }

    public func problem(section: Int) -> String? {
        guard let fields = page?.sections[safe: section]?.fields else { return nil }
        for field in fields {
            if let problem = field.problem(value(section: section, field: field.name)) { return problem }
        }
        return nil
    }

    public static func runningKey(_ action: PageAction, section: Int) -> String {
        let values = action.values.sorted { $0.key < $1.key }.map { "\($0.key)=\($0.value)" }.joined(separator: "&")
        return "\(section):\(action.id):\(values)"
    }

    public func isRunning(_ action: PageAction, section: Int) -> Bool {
        running == PageModel.runningKey(action, section: section)
    }

    @discardableResult
    public func run(_ action: PageAction, section: Int) async -> URL? {
        guard running == nil, !action.disabled else { return nil }
        if let problem = problem(section: section) {
            notice = PageNotice(message: problem, tone: .error)
            return nil
        }
        running = PageModel.runningKey(action, section: section)
        defer { running = nil }
        notice = nil
        do {
            let result = try await account.client.runPageAction(ref, action: action.id, values: values(for: action, section: section))
            if !result.message.isEmpty {
                notice = PageNotice(message: result.message, tone: result.tone)
            }
            if let url = result.openURL {
                waitingForReturn = true
                return url
            }
            clearEdits(section: section)
            await load()
            return nil
        } catch {
            failure = ShownError(error)
            return nil
        }
    }

    public func returned() async {
        guard waitingForReturn else { return }
        waitingForReturn = false
        await load()
    }

    public func dismissNotice() {
        notice = nil
    }

    private func clearEdits(section: Int) {
        let prefix = "\(section)\u{1F}"
        edited = edited.filter { !$0.hasPrefix(prefix) }
    }
}

extension Array {
    subscript(safe index: Int) -> Element? {
        indices.contains(index) ? self[index] : nil
    }
}
