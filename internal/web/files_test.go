package web

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/filestore"
)

// storageServer is the auth-on fixture with the storage feature enabled and a
// bucket linked (service-account key set, so env assertions exercise the
// credentials path), plus a scripted gcs runner. Calls are recorded so tests
// can assert exactly what reached the gcloud boundary.
func storageServer(t *testing.T) (*Server, *config.Config, *[][]string) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.Storage = true
	if err := cfg.SetProjectStorageGCS("proj", "test-bucket", "pre", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	srv.gcsRunner = func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
		if name != "gcloud" {
			t.Errorf("runner name = %q, want gcloud", name)
		}
		// The configured key must reach every gcloud invocation as env.
		if !slices.Contains(env, "CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE=/etc/keys/svc.json") {
			t.Errorf("env = %v, missing credential override", env)
		}
		calls = append(calls, args)
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "storage ls --json"):
			return []byte(`[
				{"url":"gs://test-bucket/pre/report.pdf","type":"cloud_object","metadata":{"name":"pre/report.pdf","size":"2048","updated":"2026-08-01T10:00:00Z","contentType":"application/pdf"}},
				{"url":"gs://test-bucket/pre/sub/","type":"prefix"}
			]`), nil
		case strings.HasPrefix(joined, "storage objects describe"):
			return nil, fmt.Errorf("gcloud storage objects describe: not found: 404")
		case strings.HasPrefix(joined, "storage cp"), strings.HasPrefix(joined, "storage rm"):
			return nil, nil
		}
		return nil, fmt.Errorf("unexpected gcloud args: %s", joined)
	}
	return srv, cfg, &calls
}

// writeTestFile stands in for gcloud cp writing the downloaded object.
func writeTestFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}

// fakeFilesBackend records List/Upload/Delete/Describe/Download for Drive tests.
type fakeFilesBackend struct {
	mu        sync.Mutex
	lists     []filestore.Target
	listPaths []string
	uploads   []struct {
		t         filestore.Target
		object    string
		overwrite bool
	}
	deletes   []string
	describes []string
	// listEntries returned by List (nil → empty).
	listEntries []filestore.Entry
	// describe returns this when object matches describeObject.
	describeObject string
	describeEntry  filestore.Entry
	describeOK     bool
	downloadBody   []byte
	// folderOpenURL is the current-folder Google URL List returns (Drive only).
	folderOpenURL string
}

func (f *fakeFilesBackend) List(_ context.Context, t filestore.Target, subPath string) (filestore.Listing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists = append(f.lists, t)
	f.listPaths = append(f.listPaths, subPath)
	return filestore.Listing{FolderOpenURL: f.folderOpenURL, Entries: slices.Clone(f.listEntries)}, nil
}
func (f *fakeFilesBackend) Describe(_ context.Context, _ filestore.Target, object string) (filestore.Entry, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.describes = append(f.describes, object)
	if f.describeObject != "" && object == f.describeObject {
		return f.describeEntry, f.describeOK, nil
	}
	return filestore.Entry{}, false, nil
}
func (f *fakeFilesBackend) Upload(_ context.Context, _ string, t filestore.Target, object string, overwrite bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploads = append(f.uploads, struct {
		t         filestore.Target
		object    string
		overwrite bool
	}{t, object, overwrite})
	return nil
}
func (f *fakeFilesBackend) Download(_ context.Context, _ filestore.Target, object, destPath string) error {
	f.mu.Lock()
	body := f.downloadBody
	f.mu.Unlock()
	if body == nil {
		body = []byte("DRIVE-" + object)
	}
	return os.WriteFile(destPath, body, 0o600)
}
func (f *fakeFilesBackend) Delete(_ context.Context, _ filestore.Target, object string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, object)
	return nil
}

func driveStorageServer(t *testing.T) (*Server, *config.Config, *fakeFilesBackend) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.Storage = true
	if err := cfg.SetProjectStorageDrive("proj", "0ABcdEfghIjKlMnOp", "/etc/keys/drive.json"); err != nil {
		t.Fatal(err)
	}
	fake := &fakeFilesBackend{
		folderOpenURL: "https://drive.google.com/drive/folders/0ABcdEfghIjKlMnOp",
		listEntries: []filestore.Entry{
			{Name: "brief.pdf", Size: 4096, Updated: time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC), OpenURL: "https://drive.google.com/file/d/fileBrief/view"},
			{Name: "docs", IsDir: true, OpenURL: "https://drive.google.com/drive/folders/folderDocs"},
		},
	}
	srv.filesBackendFn = func(t filestore.Target) (filestore.Backend, error) {
		if t.Backend != filestore.BackendGDrive {
			return nil, fmt.Errorf("test fake: unexpected backend %q", t.Backend)
		}
		return fake, nil
	}
	return srv, cfg, fake
}

func TestFilePreviewKind(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, ctype, want string
	}{
		{"a.png", "image/png", "image"},
		{"a.jpg", "image/jpeg", "image"},
		{"a.pdf", "application/pdf", "pdf"},
		{"a.pdf", "", "pdf"},
		{"a.bin", "application/octet-stream", ""},
		{"a.svg", "image/svg+xml", ""},
		{"a.html", "text/html", ""},
		{"Sheet", "application/vnd.google-apps.spreadsheet", "pdf"},
		{"Doc", "application/vnd.google-apps.document", "pdf"},
		{"Form", "application/vnd.google-apps.form", ""},
		{"photo.png", "text/html", ""},
	}
	for _, tc := range cases {
		if got := filePreviewKind(tc.name, tc.ctype); got != tc.want {
			t.Errorf("filePreviewKind(%q, %q)=%q want %q", tc.name, tc.ctype, got, tc.want)
		}
	}
}

func TestDriveExportsPDF(t *testing.T) {
	t.Parallel()
	if driveExportsPDF(filestore.BackendGCS, "application/vnd.google-apps.document") {
		t.Fatal("GCS must not claim Drive PDF export")
	}
	if !driveExportsPDF(filestore.BackendGDrive, "application/vnd.google-apps.document") {
		t.Fatal("Drive Doc must export as PDF")
	}
	if driveExportsPDF(filestore.BackendGDrive, "application/vnd.google-apps.form") {
		t.Fatal("Drive Form must not export as PDF")
	}
}

func TestWithPDFExt(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"Sheet", "Sheet.pdf"},
		{"Sheet.pdf", "Sheet.pdf"},
		{"Sheet.PDF", "Sheet.PDF"},
		{"", "file.pdf"},
		{"  Q3 Plan  ", "Q3 Plan.pdf"},
	}
	for _, tc := range cases {
		if got := withPDFExt(tc.in); got != tc.want {
			t.Errorf("withPDFExt(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestFileIconKind(t *testing.T) {
	cases := []struct {
		name, ctype string
		dir         bool
		icon, label string
	}{
		{"docs", "", true, "folder", "Folder"},
		{"report.pdf", "application/pdf", false, "pdf", "PDF"},
		{"scan", "application/pdf; charset=binary", false, "pdf", "PDF"},
		{"photo.png", "image/png", false, "image", "PNG image"},
		{"photo.jpeg", "", false, "image", "JPEG image"},
		{"Sheet", "application/vnd.google-apps.spreadsheet", false, "gsheet", "Google Sheet"},
		{"Doc", "application/vnd.google-apps.document", false, "gdoc", "Google Doc"},
		{"Deck", "application/vnd.google-apps.presentation", false, "gslides", "Google Slides"},
		{"Sketch", "application/vnd.google-apps.drawing", false, "gdoc", "Google Drawing"},
		{"Form", "application/vnd.google-apps.form", false, "gdoc", "Google file"},
		{"notes.txt", "text/plain", false, "text", "TXT"},
		{"README", "text/markdown", false, "text", "Text"},
		{"main.go", "", false, "code", "GO"},
		{"bundle.tar.gz", "application/gzip", false, "archive", "Archive"},
		{"clip.mp4", "video/mp4", false, "video", "Video"},
		{"song.mp3", "", false, "audio", "Audio"},
		{"budget.xlsx", "", false, "gsheet", "XLSX"},
		{"blob.bin", "application/octet-stream", false, "file", "BIN"},
		{"noext", "", false, "file", "File"},
		{"weird.verylongext", "", false, "file", "File"},
	}
	for _, tc := range cases {
		icon, label := fileIconKind(tc.name, tc.ctype, tc.dir)
		if icon != tc.icon || label != tc.label {
			t.Errorf("fileIconKind(%q,%q,%v) = (%q,%q), want (%q,%q)", tc.name, tc.ctype, tc.dir, icon, label, tc.icon, tc.label)
		}
	}
}
