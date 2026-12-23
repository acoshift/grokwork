import SwiftUI
import UIKit

enum GitHubBodyPart: Equatable {
    case text(String)
    case image(String)
}

enum GitHubBody {
    static func imageURLs(in text: String) -> [String] {
        parts(in: text).compactMap { part in
            if case .image(let url) = part { return url }
            return nil
        }
    }

    /// Splits issue/PR body text so attachment images replace the markup that
    /// named them. Raw `<img>` tags and markdown image syntax stay out of the
    /// visible text.
    static func parts(in text: String) -> [GitHubBodyPart] {
        let ns = text as NSString
        let full = NSRange(location: 0, length: ns.length)
        var hits: [(range: NSRange, url: String?)] = []
        func collect(_ pattern: String, urlGroup: Int) {
            guard let regex = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive, .dotMatchesLineSeparators]) else { return }
            regex.enumerateMatches(in: text, options: [], range: full) { match, _, _ in
                guard let match else { return }
                var url: String?
                if urlGroup < match.numberOfRanges, match.range(at: urlGroup).location != NSNotFound {
                    url = ns.substring(with: match.range(at: urlGroup))
                } else if urlGroup == 0 {
                    url = ns.substring(with: match.range)
                }
                if var raw = url {
                    raw = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                    while let last = raw.last, ".,;]".contains(last) {
                        raw.removeLast()
                    }
                    url = raw
                }
                hits.append((match.range, url))
            }
        }
        if let img = try? NSRegularExpression(pattern: #"<img\b[^>]*>"#, options: [.caseInsensitive, .dotMatchesLineSeparators]) {
            img.enumerateMatches(in: text, options: [], range: full) { match, _, _ in
                guard let match else { return }
                hits.append((match.range, src(in: ns.substring(with: match.range))?.trimmingCharacters(in: .whitespacesAndNewlines)))
            }
        }
        collect(#"!\[[^\]]*\]\((https://[^)\s]+)(?:\s+"[^"]*")?\)"#, urlGroup: 1)
        collect(#"https://[^\s)>"']+"#, urlGroup: 0)

        hits.sort { lhs, rhs in
            if lhs.range.location != rhs.range.location {
                return lhs.range.location < rhs.range.location
            }
            return lhs.range.length > rhs.range.length
        }

        var parts: [GitHubBodyPart] = []
        var cursor = 0
        var images = 0
        var seen = Set<String>()
        func emitText(_ range: NSRange) {
            guard range.length > 0 else { return }
            let chunk = ns.substring(with: range)
            if chunk.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return }
            parts.append(.text(chunk))
        }
        for hit in hits {
            if hit.range.location < cursor { continue }
            emitText(NSRange(location: cursor, length: hit.range.location - cursor))
            let raw = hit.url ?? ""
            if isAttachmentURL(raw), images < 10, seen.insert(raw).inserted {
                parts.append(.image(raw))
                images += 1
            } else if isAttachmentURL(raw) {
                // Duplicate or over the cap: drop the markup, keep no extra image.
            } else {
                emitText(hit.range)
            }
            cursor = hit.range.location + hit.range.length
        }
        emitText(NSRange(location: cursor, length: ns.length - cursor))
        return parts
    }

    private static func src(in tag: String) -> String? {
        let ns = tag as NSString
        guard let regex = try? NSRegularExpression(pattern: #"\bsrc\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))"#, options: [.caseInsensitive]) else {
            return nil
        }
        guard let match = regex.firstMatch(in: tag, options: [], range: NSRange(location: 0, length: ns.length)) else {
            return nil
        }
        for i in 1..<match.numberOfRanges {
            let range = match.range(at: i)
            if range.location != NSNotFound {
                return ns.substring(with: range)
            }
        }
        return nil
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
            ForEach(Array(GitHubBody.parts(in: text).enumerated()), id: \.offset) { _, part in
                switch part {
                case .text(let chunk):
                    Text(chunk)
                case .image(let url):
                    GitHubAttachmentImage(project: project, source: url)
                }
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
