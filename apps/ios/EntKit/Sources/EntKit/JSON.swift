import Foundation

public enum JSON {
    public static func decoder() -> JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let container = try decoder.singleValueContainer()
            let value = try container.decode(String.self)
            guard let date = parseDate(value) else {
                throw DecodingError.dataCorruptedError(in: container, debugDescription: "unreadable date \(value)")
            }
            return date
        }
        return decoder
    }

    public static func encoder() -> JSONEncoder {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .custom { date, encoder in
            var container = encoder.singleValueContainer()
            try container.encode(formatDate(date))
        }
        return encoder
    }

    private static let fractional = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
    private static let whole = Date.ISO8601FormatStyle()

    public static func parseDate(_ value: String) -> Date? {
        if let date = try? fractional.parse(value) { return date }
        if let date = try? whole.parse(value) { return date }
        if let trimmed = trimmedFraction(value) { return try? fractional.parse(trimmed) }
        return nil
    }

    public static func formatDate(_ date: Date) -> String {
        date.formatted(fractional)
    }

    private static func trimmedFraction(_ value: String) -> String? {
        guard let dot = value.firstIndex(of: ".") else { return nil }
        var end = value.index(after: dot)
        while end < value.endIndex, value[end].isNumber { end = value.index(after: end) }
        let digits = value[value.index(after: dot)..<end]
        guard digits.count > 3 else { return nil }
        return String(value[..<value.index(after: dot)]) + digits.prefix(3) + value[end...]
    }

    static let zeroDateCutoff = Date(timeIntervalSince1970: 0)
}

extension KeyedDecodingContainer {
    func value<T: Decodable>(_ key: Key, or fallback: T) -> T {
        (try? decodeIfPresent(T.self, forKey: key)) ?? fallback
    }

    func optional<T: Decodable>(_ key: Key) -> T? {
        (try? decodeIfPresent(T.self, forKey: key)) ?? nil
    }

    func date(_ key: Key) -> Date? {
        guard let date: Date = optional(key), date > JSON.zeroDateCutoff else { return nil }
        return date
    }
}
