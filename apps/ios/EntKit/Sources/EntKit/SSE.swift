import Foundation

public struct SSEMessage: Sendable, Equatable {
    public var event: String
    public var data: String
    public var id: String

    public init(event: String = "message", data: String, id: String = "") {
        self.event = event
        self.data = data
        self.id = id
    }
}

public struct SSEParser: Sendable {
    private var buffer: [UInt8] = []
    private var event = ""
    private var data: [String] = []
    private var id = ""
    private var sawCarriageReturn = false

    public init() {}

    public mutating func feed(_ chunk: Data) -> [SSEMessage] {
        var messages: [SSEMessage] = []
        for byte in chunk {
            if sawCarriageReturn {
                sawCarriageReturn = false
                if byte == 0x0A { continue }
            }
            if byte == 0x0A || byte == 0x0D {
                sawCarriageReturn = byte == 0x0D
                if let message = takeLine() { messages.append(message) }
            } else {
                buffer.append(byte)
            }
        }
        return messages
    }

    private mutating func takeLine() -> SSEMessage? {
        let line = String(decoding: buffer, as: UTF8.self)
        buffer.removeAll(keepingCapacity: true)
        if line.isEmpty { return dispatch() }
        if line.hasPrefix(":") { return nil }
        let field: Substring
        var value: Substring
        if let colon = line.firstIndex(of: ":") {
            field = line[..<colon]
            value = line[line.index(after: colon)...]
            if value.hasPrefix(" ") { value = value.dropFirst() }
        } else {
            field = line[...]
            value = ""
        }
        switch field {
        case "event": event = String(value)
        case "data": data.append(String(value))
        case "id": id = String(value)
        default: break
        }
        return nil
    }

    private mutating func dispatch() -> SSEMessage? {
        defer {
            event = ""
            data = []
        }
        guard !data.isEmpty else { return nil }
        return SSEMessage(event: event.isEmpty ? "message" : event, data: data.joined(separator: "\n"), id: id)
    }
}
