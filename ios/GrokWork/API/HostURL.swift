import Foundation

enum HostURL {
    enum Failure: Error, Equatable {
        case empty
        case notHTTPS
        case invalid
    }

    static func normalize(_ raw: String) throws -> URL {
        var trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { throw Failure.empty }
        if !trimmed.contains("://") {
            trimmed = "https://" + trimmed
        }
        guard var components = URLComponents(string: trimmed) else { throw Failure.invalid }
        guard let scheme = components.scheme?.lowercased(), scheme == "https" else {
            throw Failure.notHTTPS
        }
        components.scheme = "https"
        guard let host = components.host, !host.isEmpty else { throw Failure.invalid }
        if components.path == "/" {
            components.path = ""
        }
        guard let url = components.url else { throw Failure.invalid }
        return url
    }
}

enum LoginToken {
    static func normalize(_ raw: String) -> String? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.hasPrefix("gl_"), trimmed.count > 4 else { return nil }
        if trimmed.contains(where: { $0.isWhitespace }) { return nil }
        return trimmed
    }
}
