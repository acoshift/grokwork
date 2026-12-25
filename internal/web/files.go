package web

import (
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/filestore"
	"github.com/acoshift/grokwork/internal/gcs"
	"github.com/acoshift/grokwork/internal/gdrive"
)

const (
	// maxFileUploadBytes caps a single Files-page upload (multipart field).
	maxFileUploadBytes = 50 << 20
	// maxFileDownloadBytes refuses proxying objects larger than this.
	maxFileDownloadBytes = 100 << 20
	// filesListCap bounds rows shown on one page ("bounded and printed").
	filesListCap = 200
)

// gcsRun returns the injected runner, or nil so gcs ops use the default.
func (s *Server) gcsRun() gcs.Runner {
	if s != nil && s.gcsRunner != nil {
		return s.gcsRunner
	}
	return nil
}

// driveTokenSource returns the injected auth, or a JWT bearer for the key path.
func (s *Server) driveTokenSource(creds string) gdrive.TokenSource {
	if s != nil && s.driveAuth != nil {
		return s.driveAuth
	}
	var httpClient *http.Client
	if s != nil {
		httpClient = s.driveHTTP
	}
	return &gdrive.JWTBearer{CredentialsFile: creds, HTTP: httpClient}
}

// filesBackend returns the storage backend for the resolved target.
func (s *Server) filesBackend(t filestore.Target) (filestore.Backend, error) {
	if s != nil && s.filesBackendFn != nil {
		return s.filesBackendFn(t)
	}
	backend := strings.TrimSpace(strings.ToLower(t.Backend))
	switch backend {
	case "", filestore.BackendGCS:
		return filestore.GCS{Run: s.gcsRun()}, nil
	case filestore.BackendGDrive:
		return filestore.GDrive{Client: &gdrive.Client{
			Auth: s.driveTokenSource(t.CredentialsFile),
			HTTP: s.driveHTTP,
		}}, nil
	default:
		return nil, fmt.Errorf("unknown storage backend %q", t.Backend)
	}
}

// storageTarget maps config storage onto the filestore boundary type.
func storageTarget(st *config.StorageConfig) filestore.Target {
	if st == nil {
		return filestore.Target{}
	}
	backend := strings.TrimSpace(strings.ToLower(st.Backend))
	if backend == "" {
		if strings.TrimSpace(st.DriveFolderID) != "" {
			backend = filestore.BackendGDrive
		} else {
			backend = filestore.BackendGCS
		}
	}
	return filestore.Target{
		Backend:          backend,
		Bucket:           st.GCSBucket,
		Prefix:           st.Prefix,
		FolderID:         st.DriveFolderID,
		IsolationSegment: st.IsolationSegment,
		CredentialsFile:  st.CredentialsFile,
	}
}

// storageAuditDetail builds upload/delete audit fields (never credentials path).
func storageAuditDetail(st *config.StorageConfig, project, object string, size int64, withSize bool) map[string]any {
	detail := map[string]any{
		"project": project,
		"object":  object,
	}
	if withSize {
		detail["size"] = size
	}
	if st == nil {
		return detail
	}
	detail["backend"] = st.Backend
	switch strings.TrimSpace(strings.ToLower(st.Backend)) {
	case config.StorageBackendGDrive:
		detail["folderId"] = st.DriveFolderID
		if st.IsolationSegment != "" {
			detail["isolation"] = st.IsolationSegment
		}
	default:
		detail["bucket"] = st.GCSBucket
	}
	return detail
}

// fileIconKind maps a listing entry onto a row glyph and a short type label.
// Icons come from a closed set the web app knows how to draw; anything
// unrecognised is a plain "file", never an empty glyph.
func fileIconKind(name, ctype string, isDir bool) (icon, label string) {
	if isDir {
		return "folder", "Folder"
	}
	ct := strings.ToLower(strings.TrimSpace(ctype))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch ct {
	case "application/vnd.google-apps.document":
		return "gdoc", "Google Doc"
	case "application/vnd.google-apps.spreadsheet":
		return "gsheet", "Google Sheet"
	case "application/vnd.google-apps.presentation":
		return "gslides", "Google Slides"
	case "application/vnd.google-apps.drawing":
		return "gdoc", "Google Drawing"
	}
	if isGoogleNativeMIME(ct) {
		return "gdoc", "Google file"
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	upper := strings.ToUpper(ext)
	switch {
	case ct == "application/pdf" || ext == "pdf":
		return "pdf", "PDF"
	case strings.HasPrefix(ct, "image/"), ext == "png", ext == "jpg", ext == "jpeg", ext == "gif", ext == "webp", ext == "svg", ext == "heic", ext == "bmp", ext == "tiff", ext == "tif":
		if upper == "" {
			return "image", "Image"
		}
		return "image", upper + " image"
	case strings.HasPrefix(ct, "video/"), ext == "mp4", ext == "mov", ext == "webm", ext == "mkv":
		return "video", "Video"
	case strings.HasPrefix(ct, "audio/"), ext == "mp3", ext == "wav", ext == "m4a", ext == "ogg", ext == "flac":
		return "audio", "Audio"
	case ext == "zip", ext == "gz", ext == "tgz", ext == "tar", ext == "7z", ext == "rar", ext == "bz2", ext == "xz",
		ct == "application/zip", ct == "application/gzip", ct == "application/x-tar":
		return "archive", "Archive"
	case ext == "go", ext == "js", ext == "ts", ext == "tsx", ext == "jsx", ext == "py", ext == "rb", ext == "rs",
		ext == "java", ext == "kt", ext == "swift", ext == "c", ext == "h", ext == "cpp", ext == "cs", ext == "sh",
		ext == "sql", ext == "html", ext == "css", ext == "json", ext == "yaml", ext == "yml", ext == "toml", ext == "xml":
		return "code", upper
	case strings.HasPrefix(ct, "text/"), ext == "txt", ext == "md", ext == "csv", ext == "log", ext == "rtf":
		if upper == "" {
			return "text", "Text"
		}
		return "text", upper
	case ext == "doc", ext == "docx", ext == "odt", ext == "pages":
		return "text", upper
	case ext == "xls", ext == "xlsx", ext == "ods", ext == "numbers":
		return "gsheet", upper
	case ext == "ppt", ext == "pptx", ext == "odp", ext == "key":
		return "gslides", upper
	}
	if upper != "" && len(upper) <= 6 {
		return "file", upper
	}
	return "file", "File"
}

const googleAppsFolderMIME = "application/vnd.google-apps.folder"

func isGoogleNativeMIME(m string) bool {
	m = strings.TrimSpace(strings.ToLower(m))
	return strings.HasPrefix(m, "application/vnd.google-apps.") && m != googleAppsFolderMIME
}

func driveExportsPDF(backend, ctype string) bool {
	return backend == filestore.BackendGDrive && gdrive.ExportsAsPDF(ctype)
}

func withPDFExt(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "file.pdf"
	}
	if strings.EqualFold(path.Ext(name), ".pdf") {
		return name
	}
	return name + ".pdf"
}

func filePreviewKind(name, ctype string) string {
	if gdrive.ExportsAsPDF(ctype) {
		return "pdf"
	}
	if isGoogleNativeMIME(ctype) {
		return ""
	}
	ct := strings.ToLower(strings.TrimSpace(ctype))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	if ct == "text/html" || ct == "application/xhtml+xml" || ct == "image/svg+xml" {
		return ""
	}
	switch ct {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return "image"
	case "application/pdf":
		return "pdf"
	}
	if ct == "" || ct == "application/octet-stream" {
		switch strings.ToLower(path.Ext(name)) {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp":
			return "image"
		case ".pdf":
			return "pdf"
		}
	}
	return ""
}

// formatFileBytes is a small local helper (web must not import internal/bot).
func formatFileBytes(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
	)
	switch {
	case n >= mb:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
