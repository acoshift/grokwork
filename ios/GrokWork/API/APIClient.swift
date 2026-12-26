import Foundation

enum APIClientError: LocalizedError {
    case signedOut
    case http(Int, String)
    case decoding
    case transport(String)

    var errorDescription: String? {
        switch self {
        case .signedOut: return "Signed out"
        case .http(_, let message): return message
        case .decoding: return "Could not read the server response"
        case .transport(let message): return message
        }
    }
}

@MainActor
final class APIClient {
    private var baseURL: URL
    private var token: String
    private let session: URLSession
    var onUnauthorized: (@Sendable () -> Void)?

    init(baseURL: URL, token: String, session: URLSession = .shared) {
        self.baseURL = baseURL
        self.token = token
        self.session = session
    }

    func update(baseURL: URL, token: String) {
        self.baseURL = baseURL
        self.token = token
    }

    func setUnauthorizedHandler(_ handler: @escaping @Sendable () -> Void) {
        onUnauthorized = handler
    }

    func get<T: Decodable>(_ path: String, query: [String: String] = [:]) async throws -> T {
        try await send(path: path, method: "GET", query: query, body: nil)
    }

    func getJSON(_ path: String, query: [String: String] = [:]) async throws -> JSONValue {
        try await send(path: path, method: "GET", query: query, body: nil)
    }

    func post<T: Decodable>(_ path: String, body: [String: Any] = [:]) async throws -> T {
        try await send(path: path, method: "POST", query: [:], body: body)
    }

    func put<T: Decodable>(_ path: String, body: [String: Any] = [:]) async throws -> T {
        try await send(path: path, method: "PUT", query: [:], body: body)
    }

    func delete<T: Decodable>(_ path: String, body: [String: Any] = [:]) async throws -> T {
        try await send(path: path, method: "DELETE", query: [:], body: body)
    }

    func download(_ path: String, query: [String: String] = [:]) async throws -> Data {
        let request = try makeRequest(path: path, method: "GET", query: query, body: nil)
        let (data, response) = try await session.data(for: request)
        try throwIfNeeded(response: response, data: data)
        return data
    }

    private func send<T: Decodable>(path: String, method: String, query: [String: String], body: [String: Any]?) async throws -> T {
        let request = try makeRequest(path: path, method: method, query: query, body: body)
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            if DiffFileLoad.isCancellation(error) { throw error }
            throw APIClientError.transport(error.localizedDescription)
        }
        try throwIfNeeded(response: response, data: data)
        if T.self == JSONValue.self {
            let value = try JSONDecoder().decode(JSONValue.self, from: data.isEmpty ? Data("null".utf8) : data)
            return value as! T
        }
        if data.isEmpty, let empty = OKResponse(ok: true, message: nil) as? T {
            return empty
        }
        do {
            return try JSONDecoder().decode(T.self, from: data)
        } catch {
            throw APIClientError.decoding
        }
    }

    func makeRequest(path: String, method: String, query: [String: String], body: [String: Any]?) throws -> URLRequest {
        var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) ?? URLComponents()
        let base = components.percentEncodedPath
        let suffix = path.hasPrefix("/") ? path : "/" + path
        // UserAPI.path has escaped its parts. Setting `path` would escape them
        // again, and a name with a space would not be found.
        components.percentEncodedPath = (base.hasSuffix("/") ? String(base.dropLast()) : base) + suffix
        if !query.isEmpty {
            components.queryItems = query.filter { !$0.value.isEmpty }.map { URLQueryItem(name: $0.key, value: $0.value) }
        }
        guard let url = components.url else { throw APIClientError.transport("bad URL") }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("ios", forHTTPHeaderField: "X-Grokwork-Client")
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            let data = try JSONSerialization.data(withJSONObject: body, options: [])
            let limit = UserAPILimit.bodyLimit(for: path)
            if data.count > limit {
                throw APIClientError.http(413, limit == UserAPILimit.uploadRequestBytes
                    ? "Upload body exceeds the limit for a 50 MiB file."
                    : "JSON body exceeds 1 MiB.")
            }
            request.httpBody = data
        }
        return request
    }

    private func throwIfNeeded(response: URLResponse, data: Data) throws {
        guard let http = response as? HTTPURLResponse else { return }
        if http.statusCode == 401 {
            onUnauthorized?()
            throw APIClientError.signedOut
        }
        guard (200..<300).contains(http.statusCode) else {
            let decoded = try? JSONDecoder().decode(APIErrorBody.self, from: data)
            let message = decoded?.error?.message ?? decoded?.message ?? HTTPURLResponse.localizedString(forStatusCode: http.statusCode)
            throw APIClientError.http(http.statusCode, message)
        }
    }
}

enum UserAPI {
    static let prefix = "/api/user/v1"

    static func path(_ parts: String...) -> String {
        prefix + "/" + parts.map { $0.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? $0 }.joined(separator: "/")
    }
}
