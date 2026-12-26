import SwiftUI

enum LoadState<T> {
    case idle
    case loading
    case loaded(T)
    case failed(String)

    /// Starts a load. What is on screen stays until the new answer is here, so
    /// a refresh keeps the person's place in the list.
    mutating func begin() {
        if case .loaded = self { return }
        self = .loading
    }
}

struct LoadBox<T, Content: View>: View {
    let state: LoadState<T>
    var retry: () -> Void
    @ViewBuilder var content: (T) -> Content

    var body: some View {
        switch state {
        case .idle, .loading:
            ProgressView()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        case .failed(let message):
            ContentUnavailableView {
                Label("Could not load", systemImage: "exclamationmark.triangle")
            } description: {
                Text(message)
            } actions: {
                Button("Try Again", action: retry).buttonStyle(.bordered)
            }
        case .loaded(let value):
            content(value)
        }
    }
}

struct ConfirmButton: View {
    var title: String
    var message: String
    var role: ButtonRole? = .destructive
    var icon: String? = nil
    var action: () -> Void
    @State private var open = false

    var body: some View {
        Button(role: role) { open = true } label: {
            if let icon {
                Label(title, systemImage: icon)
                    .foregroundStyle(role == .destructive ? AnyShapeStyle(.red) : AnyShapeStyle(.tint))
            } else { Text(title) }
        }
            .accessibilityLabel(title)
            .confirmationDialog(title, isPresented: $open, titleVisibility: .visible) {
                Button(title, role: role, action: action)
                Button("Cancel", role: .cancel) {}
            } message: {
                Text(message)
            }
    }
}

extension AppModel {
    func get<T: Decodable>(_ path: String, query: [String: String] = [:]) async throws -> T {
        guard let client else { throw APIClientError.signedOut }
        return try await client.get(path, query: query)
    }

    func post<T: Decodable>(_ path: String, body: [String: Any] = [:]) async throws -> T {
        guard let client else { throw APIClientError.signedOut }
        return try await client.post(path, body: body)
    }

    /// An action whose screen has no place for an error. A refusal is shown as
    /// an alert, so it never looks as if it worked.
    func send(_ path: String, body: [String: Any] = [:]) async {
        do {
            _ = try await post(path, body: body) as OKResponse
        } catch {
            if !DiffFileLoad.isCancellation(error) { refusal = error.localizedDescription }
        }
    }
}
