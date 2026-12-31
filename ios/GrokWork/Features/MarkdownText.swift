import SwiftUI

enum MarkdownBlock: Equatable {
    case heading(Int, String)
    case paragraph(String)
    case code(String)
    case item(depth: Int, marker: String, text: String)
    case quote(String)
    case table([[String]])
    case rule
}

/// The block half of Markdown. Foundation parses the inline half.
enum Markdown {
    static func blocks(in text: String) -> [MarkdownBlock] {
        let lines = text.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        var out: [MarkdownBlock] = []
        var paragraph: [String] = []
        func flush() {
            if !paragraph.isEmpty { out.append(.paragraph(paragraph.joined(separator: "\n"))) }
            paragraph = []
        }
        var i = 0
        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if let fence = fence(trimmed) {
                flush()
                let indent = line.prefix { $0 == " " }.count
                var body: [String] = []
                i += 1
                while i < lines.count, !closes(lines[i].trimmingCharacters(in: .whitespaces), fence) {
                    let drop = min(indent, lines[i].prefix { $0 == " " }.count)
                    body.append(String(lines[i].dropFirst(drop)))
                    i += 1
                }
                i += 1
                out.append(.code(body.joined(separator: "\n")))
                continue
            }
            if trimmed.isEmpty {
                flush()
            } else if let heading = heading(trimmed) {
                flush()
                out.append(heading)
            } else if isRule(trimmed) {
                flush()
                out.append(.rule)
            } else if trimmed.hasPrefix(">") {
                flush()
                var body: [String] = []
                while i < lines.count {
                    let next = lines[i].trimmingCharacters(in: .whitespaces)
                    guard next.hasPrefix(">") else { break }
                    body.append(next.dropFirst().trimmingCharacters(in: .whitespaces))
                    i += 1
                }
                out.append(.quote(body.joined(separator: "\n")))
                continue
            } else if trimmed.contains("|"), i + 1 < lines.count, isTableRule(lines[i + 1]) {
                flush()
                var rows = [cells(trimmed)]
                i += 2
                while i < lines.count, lines[i].contains("|") {
                    rows.append(cells(lines[i]))
                    i += 1
                }
                let width = rows[0].count
                out.append(.table(rows.map { Array(($0 + Array(repeating: "", count: width)).prefix(width)) }))
                continue
            } else if let item = item(line) {
                flush()
                out.append(item)
            } else if paragraph.isEmpty, line.hasPrefix("  "), case .item(let depth, let marker, let text)? = out.last,
                      i > 0, !lines[i - 1].trimmingCharacters(in: .whitespaces).isEmpty {
                // An indented line right after a list item continues it.
                out[out.count - 1] = .item(depth: depth, marker: marker, text: text + "\n" + trimmed)
            } else {
                paragraph.append(trimmed)
            }
            i += 1
        }
        flush()
        return out
    }

    /// Links keep only http and https, so agent text cannot offer a tap that
    /// opens another app.
    static func inline(_ text: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(
            interpretedSyntax: .inlineOnlyPreservingWhitespace,
            failurePolicy: .returnPartiallyParsedIfPossible
        )
        var out = (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)
        for run in out.runs {
            if let link = run.link, !["http", "https"].contains(link.scheme?.lowercased() ?? "") {
                out[run.range].link = nil
            }
        }
        let plain = String(out.characters)
        guard plain.contains("://"),
              let detector = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue) else { return out }
        for match in detector.matches(in: plain, range: NSRange(plain.startIndex..., in: plain)) {
            guard let url = match.url, ["http", "https"].contains(url.scheme?.lowercased() ?? ""),
                  let range = Range(match.range, in: plain) else { continue }
            let start = out.characters.index(out.startIndex, offsetBy: plain.distance(from: plain.startIndex, to: range.lowerBound))
            let end = out.characters.index(start, offsetBy: plain.distance(from: range.lowerBound, to: range.upperBound))
            let linkable = out[start..<end].runs.allSatisfy {
                $0.link == nil && $0.inlinePresentationIntent?.contains(.code) != true
            }
            if linkable { out[start..<end].link = url }
        }
        return out
    }

    private static func fence(_ trimmed: String) -> String? {
        for mark in ["`", "~"] {
            let run = trimmed.prefix { String($0) == mark }
            if run.count >= 3, !(mark == "`" && trimmed.dropFirst(run.count).contains("`")) { return String(run) }
        }
        return nil
    }

    private static func closes(_ trimmed: String, _ fence: String) -> Bool {
        trimmed.count >= fence.count && trimmed.allSatisfy { $0 == fence.first }
    }

    private static func heading(_ trimmed: String) -> MarkdownBlock? {
        let level = trimmed.prefix { $0 == "#" }.count
        guard (1...6).contains(level) else { return nil }
        let rest = trimmed.dropFirst(level)
        guard rest.first == " " else { return nil }
        return .heading(level, rest.trimmingCharacters(in: .whitespaces))
    }

    private static func isRule(_ trimmed: String) -> Bool {
        let marks = trimmed.filter { $0 != " " }
        guard marks.count >= 3, let first = marks.first, "-*_".contains(first) else { return false }
        return marks.allSatisfy { $0 == first }
    }

    private static func isTableRule(_ line: String) -> Bool {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        return trimmed.contains("|") && trimmed.contains("-") && trimmed.allSatisfy { "|-: ".contains($0) }
    }

    private static func cells(_ line: String) -> [String] {
        var row = line.trimmingCharacters(in: .whitespaces)
        if row.hasPrefix("|") { row.removeFirst() }
        if row.hasSuffix("|"), !row.hasSuffix("\\|") { row.removeLast() }
        return row.replacingOccurrences(of: "\\|", with: "\u{0}")
            .components(separatedBy: "|")
            .map { $0.replacingOccurrences(of: "\u{0}", with: "|").trimmingCharacters(in: .whitespaces) }
    }

    private static func item(_ line: String) -> MarkdownBlock? {
        let indent = line.prefix { $0 == " " || $0 == "\t" }.reduce(0) { $0 + ($1 == "\t" ? 4 : 1) }
        let rest = line.trimmingCharacters(in: .whitespaces)
        guard let gap = rest.firstIndex(of: " ") else { return nil }
        let mark = rest[..<gap]
        var text = rest[gap...].trimmingCharacters(in: .whitespaces)
        var marker = "•"
        if let last = mark.last, last == "." || last == ")" {
            let digits = mark.dropLast()
            guard (1...9).contains(digits.count), digits.allSatisfy({ $0.isASCII && $0.isNumber }) else { return nil }
            marker = "\(digits)."
        } else if !["-", "*", "+"].contains(String(mark)) {
            return nil
        }
        if text.hasPrefix("[ ] ") {
            marker = "☐"
            text = String(text.dropFirst(4))
        } else if text.lowercased().hasPrefix("[x] ") {
            marker = "☑"
            text = String(text.dropFirst(4))
        }
        return .item(depth: min(indent / 2, 6), marker: marker, text: text)
    }
}

/// A one-line preview of Markdown, matching the web's `plain()`.
enum MarkdownPreview {
    static func plain(_ raw: String?) -> String {
        var text = raw ?? ""
        text = text.replacingOccurrences(of: #"(?m)^\s*(```|~~~).*$"#, with: "", options: .regularExpression)
        text = text.replacingOccurrences(of: #"!?\[([^\]]*)\]\([^)]*\)?"#, with: "$1", options: .regularExpression)
        text = text.replacingOccurrences(of: #"(?m)^\s*(#{1,6}|>|[-*+]|\d+[.)])\s+"#, with: "", options: .regularExpression)
        text = text.replacingOccurrences(of: #"\*\*|__|`"#, with: "", options: .regularExpression)
        text = text.replacingOccurrences(of: #"\s+"#, with: " ", options: .regularExpression)
        return text.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

struct MarkdownText: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(Markdown.blocks(in: text).enumerated()), id: \.offset) { _, block in
                view(block)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func view(_ block: MarkdownBlock) -> some View {
        switch block {
        case .heading(let level, let text):
            Text(Markdown.inline(text))
                .font(level == 1 ? .title3.bold() : level == 2 ? .headline : .subheadline.bold())
                .accessibilityAddTraits(.isHeader)
        case .paragraph(let text):
            Text(Markdown.inline(text)).textSelection(.enabled)
        case .code(let text):
            ScrollView(.horizontal) {
                Text(text)
                    .font(.footnote.monospaced())
                    .textSelection(.enabled)
                    .padding(8)
            }
            .background(Theme.fill, in: RoundedRectangle(cornerRadius: 8))
        case .item(let depth, let marker, let text):
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(marker).foregroundStyle(.secondary)
                Text(Markdown.inline(text)).textSelection(.enabled)
            }
            .padding(.leading, CGFloat(depth) * 14)
        case .quote(let text):
            Text(Markdown.inline(text))
                .foregroundStyle(.secondary)
                .padding(.leading, 10)
                .overlay(alignment: .leading) { Rectangle().fill(.tertiary).frame(width: 3) }
        case .table(let rows):
            ScrollView(.horizontal) {
                Grid(alignment: .leading, horizontalSpacing: 12, verticalSpacing: 6) {
                    ForEach(Array(rows.enumerated()), id: \.offset) { index, row in
                        GridRow {
                            ForEach(Array(row.enumerated()), id: \.offset) { _, cell in
                                Text(Markdown.inline(cell))
                                    .font(index == 0 ? .footnote.bold() : .footnote)
                            }
                        }
                        if index == 0 { Divider() }
                    }
                }
            }
        case .rule:
            Divider()
        }
    }
}
