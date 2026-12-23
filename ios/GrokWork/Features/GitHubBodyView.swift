import SwiftUI
import UIKit

enum GitHubBody {
    static func imageURLs(in text: String) -> [String] {
        var found: [String] = []
        var seen = Set<String>()
        func add(_ raw: String) {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard isAttachmentURL(trimmed), seen.insert(trimmed).inserted else { return }
            found.append(trimmed)
        }
        let ns = text as NSString
        guard let regex = try? NSRegularExpression(pattern: #"https://[^\s)>"']+"#, options: [.caseInsensitive]) else {
            return found
        }
        let range = NSRange(location: 0, length: ns.length)
        regex.enumerateMatches(in: text, options: [], range: range) { match, _, _ in
            guard let match else { return }
            var raw = ns.substring(with: match.range)
            while let last = raw.last, ".,;]".contains(last) {
                raw.removeLast()
            }
            add(raw)
        }
        if found.count > 10 {
            return Array(found.prefix(10))
        }
        return found
    }

    static func isAttachmentURL(_ raw: String) -> Bool {
        guard let url = URL(string: raw), url.scheme?.lowercased() == "https", url.port == nil, url.user == nil else { return false }
        let host = (url.host ?? "").lowercased()
        let path = url.path
        if path.contains("..") || path.contains("//") { return false }
        if host == "github.com" || host == "www.github.com" {
            return githubAttachmentPath(path)
        }
        switch host {
        case "user-images.githubusercontent.com",
             "private-user-images.githubusercontent.com",
             "objects.githubusercontent.com",
             "objects-origin.githubusercontent.com":
            return path.count > 1
        default:
            return githubUserAssetS3Host(host) && path.count > 1
        }
    }

    private static func githubAttachmentPath(_ path: String) -> Bool {
        let trimmed = path.hasSuffix("/") ? String(path.dropLast()) : path
        if trimmed.hasPrefix("/user-attachments/assets/") {
            let rest = String(trimmed.dropFirst("/user-attachments/assets/".count))
            return !rest.isEmpty && !rest.contains("/")
        }
        if trimmed.hasPrefix("/user-attachments/files/") {
            let rest = String(trimmed.dropFirst("/user-attachments/files/".count))
            let parts = rest.split(separator: "/", omittingEmptySubsequences: false)
            guard parts.count == 2, !parts[0].isEmpty, !parts[1].isEmpty else { return false }
            let name = parts[1].lowercased()
            return name.hasSuffix(".png") || name.hasSuffix(".jpg") || name.hasSuffix(".jpeg") || name.hasSuffix(".gif") || name.hasSuffix(".webp")
        }
        return false
    }

    private static func githubUserAssetS3Host(_ host: String) -> Bool {
        let prefix = "github-production-user-asset-"
        guard host.hasPrefix(prefix) else { return false }
        let rest = String(host.dropFirst(prefix.count))
        guard let dot = rest.firstIndex(of: ".") else { return false }
        let id = rest[..<dot]
        let suffix = rest[rest.index(after: dot)...]
        guard !id.isEmpty, id.allSatisfy({ $0.isHexDigit }) else { return false }
        if suffix == "s3.amazonaws.com" { return true }
        return suffix.hasPrefix("s3.") && suffix.hasSuffix(".amazonaws.com")
    }
}

struct GitHubBodyView: View {
    @Environment(AppModel.self) private var model
    let project: String
    let text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !text.isEmpty {
                Text(text)
            }
            ForEach(GitHubBody.imageURLs(in: text), id: \.self) { url in
                GitHubAttachmentImage(project: project, source: url)
            }
        }
    }
}

struct GitHubAttachmentImage: View {
    @Environment(AppModel.self) private var model
    let project: String
    let source: String
    @State private var image: UIImage?
    @State private var failed = false

    var body: some View {
        Group {
            if let image {
                Image(uiImage: image)
                    .resizable()
                    .scaledToFit()
                    .frame(maxWidth: .infinity)
                    .accessibilityLabel("GitHub attachment")
            } else if failed {
                Text("Could not load image")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else {
                ProgressView()
            }
        }
        .task { await load() }
    }

    private func load() async {
        guard !project.isEmpty, let client = model.client else {
            failed = true
            return
        }
        do {
            let data = try await client.download(
                UserAPI.path("projects", project, "github-images"),
                query: ["u": source]
            )
            if let decoded = UIImage(data: data) {
                image = decoded
                failed = false
            } else {
                failed = true
            }
        } catch {
            failed = true
        }
    }
}
