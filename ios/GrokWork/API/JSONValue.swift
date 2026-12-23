import Foundation

enum JSONValue: Codable, Hashable, Sendable {
    case string(String)
    case number(Double)
    case bool(Bool)
    case object([String: JSONValue])
    case array([JSONValue])
    case null

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() {
            self = .null
        } else if let v = try? c.decode(Bool.self) {
            self = .bool(v)
        } else if let v = try? c.decode(Double.self) {
            self = .number(v)
        } else if let v = try? c.decode(String.self) {
            self = .string(v)
        } else if let v = try? c.decode([String: JSONValue].self) {
            self = .object(v)
        } else if let v = try? c.decode([JSONValue].self) {
            self = .array(v)
        } else {
            throw DecodingError.dataCorruptedError(in: c, debugDescription: "unsupported JSON")
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .string(let v): try c.encode(v)
        case .number(let v): try c.encode(v)
        case .bool(let v): try c.encode(v)
        case .object(let v): try c.encode(v)
        case .array(let v): try c.encode(v)
        case .null: try c.encodeNil()
        }
    }

    var string: String? {
        switch self {
        case .string(let v): return v
        case .number(let v):
            if v.rounded() == v { return String(Int(v)) }
            return String(v)
        case .bool(let v): return v ? "true" : "false"
        default: return nil
        }
    }

    var bool: Bool? {
        if case .bool(let v) = self { return v }
        return nil
    }

    var int: Int? {
        if case .number(let v) = self { return Int(v) }
        if case .string(let v) = self { return Int(v) }
        return nil
    }

    var object: [String: JSONValue]? {
        if case .object(let v) = self { return v }
        return nil
    }

    var array: [JSONValue]? {
        if case .array(let v) = self { return v }
        return nil
    }

    subscript(_ key: String) -> JSONValue? {
        object?[key]
    }

    var display: String {
        switch self {
        case .string(let v): return v
        case .number(let v):
            if v.rounded() == v { return String(Int(v)) }
            return String(v)
        case .bool(let v): return v ? "yes" : "no"
        case .null: return "—"
        case .array(let v): return v.map(\.display).joined(separator: ", ")
        case .object:
            if let data = try? JSONEncoder.pretty.encode(self),
               let s = String(data: data, encoding: .utf8) {
                return s
            }
            return "{…}"
        }
    }
}

extension JSONEncoder {
    static let pretty: JSONEncoder = {
        let e = JSONEncoder()
        e.outputFormatting = [.prettyPrinted, .sortedKeys]
        return e
    }()
}

struct AnyJSON: Decodable {
    let value: JSONValue
    init(from decoder: Decoder) throws {
        value = try JSONValue(from: decoder)
    }
}
