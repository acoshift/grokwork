package figma

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// ParseRef accepts a figma.com/design or /file URL, or a bare file key.
// node overrides a node-id query when it is non-empty. URL node ids use
// hyphens where the API uses colons (1-2 → 1:2).
func ParseRef(ref, node string) (fileKey, nodeID string, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", fmt.Errorf("figma: empty ref")
	}
	if strings.Contains(ref, "://") || strings.HasPrefix(ref, "figma.com/") || strings.HasPrefix(ref, "www.figma.com/") {
		if !strings.Contains(ref, "://") {
			ref = "https://" + ref
		}
		fileKey, nodeID, err = parseFigmaURL(ref)
		if err != nil {
			return "", "", err
		}
	} else {
		fileKey, err = cleanFileKey(ref)
		if err != nil {
			return "", "", err
		}
	}
	if extra := strings.TrimSpace(node); extra != "" {
		nodeID, err = normalizeNodeID(extra)
		if err != nil {
			return "", "", err
		}
	}
	return fileKey, nodeID, nil
}

func parseFigmaURL(raw string) (fileKey, nodeID string, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", "", fmt.Errorf("figma: invalid url")
	}
	host := strings.ToLower(u.Hostname())
	if host != "figma.com" && host != "www.figma.com" {
		return "", "", fmt.Errorf("figma: invalid url")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return "", "", fmt.Errorf("figma: invalid url")
	}
	switch strings.ToLower(parts[0]) {
	case "design", "file", "proto":
	case "board", "figjam":
		return "", "", fmt.Errorf("figma: FigJam files are not supported")
	case "slides", "deck":
		return "", "", fmt.Errorf("figma: Slides files are not supported")
	default:
		return "", "", fmt.Errorf("figma: unsupported file type %q", parts[0])
	}
	fileKey, err = cleanFileKey(parts[1])
	if err != nil {
		return "", "", err
	}
	nodeID, err = normalizeNodeID(u.Query().Get("node-id"))
	if err != nil {
		return "", "", err
	}
	return fileKey, nodeID, nil
}

func cleanFileKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 128 {
		return "", fmt.Errorf("figma: invalid file key")
	}
	for _, r := range key {
		if r > unicode.MaxASCII || !isFileKeyChar(r) {
			return "", fmt.Errorf("figma: invalid file key")
		}
	}
	return key, nil
}

func isFileKeyChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func normalizeNodeID(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if decoded, err := url.QueryUnescape(s); err == nil {
		s = decoded
	}
	s = strings.ReplaceAll(s, "-", ":")
	if len(s) > 128 {
		return "", fmt.Errorf("figma: invalid node id")
	}
	for _, r := range s {
		if r > unicode.MaxASCII || !isNodeChar(r) {
			return "", fmt.Errorf("figma: invalid node id")
		}
	}
	return s, nil
}

func isNodeChar(r rune) bool {
	return isFileKeyChar(r) || r == ':' || r == ';' || r == '_'
}
