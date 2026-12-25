package web

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/filestore"
)

const filesAPI = "/projects/proj/files"

func TestFilesAPIUploadAndDeleteReachTheProjectPrefix(t *testing.T) {
	srv, _, calls := storageServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.post(filesAPI+"/upload", map[string]any{"key": "sub/notes.txt", "content": "hello", "encoding": "text"}).want(http.StatusOK)
	if !slices.ContainsFunc(*calls, func(a []string) bool {
		s := strings.Join(a, " ")
		return strings.HasPrefix(s, "storage cp") && strings.HasSuffix(s, "gs://test-bucket/pre/sub/notes.txt")
	}) {
		t.Fatalf("no cp to the prefixed object: %v", *calls)
	}
	lastAuditRow(t, srv, audit.ActionStorageUpload, true)

	*calls = nil
	c.post(filesAPI+"/delete", map[string]any{"object": "sub/notes.txt"}).want(http.StatusOK)
	if len(*calls) != 1 || strings.Join((*calls)[0], " ") != "storage rm gs://test-bucket/pre/sub/notes.txt" {
		t.Fatalf("rm call = %v", *calls)
	}
	lastAuditRow(t, srv, audit.ActionStorageDelete, true)
}

// Uploading and deleting need the storage capability, not only the role.
func TestFilesAPIWritesNeedTheStorageCapability(t *testing.T) {
	srv, cfg, calls := storageServer(t)
	setCapability(t, cfg, "proj", "member-1", "operator")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	for path, action := range map[string]string{
		"/upload": audit.ActionStorageUpload, "/delete": audit.ActionStorageDelete,
	} {
		c.post(filesAPI+path, map[string]any{"key": "notes.txt", "content": "hello"}).want(http.StatusForbidden)
		if ev := lastAuditRow(t, srv, action, false); ev.Actor != "member-1" {
			t.Fatalf("actor = %q", ev.Actor)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused write reached the bucket: %v", *calls)
	}
}

// The storage feature gates the writes; reading stays open to the project.
func TestFilesAPIFeatureOffRefusesWrites(t *testing.T) {
	srv, cfg, calls := storageServer(t)
	cfg.WebAuth.Features.Storage = false
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.post(filesAPI+"/upload", map[string]any{"key": "a.txt", "content": "x"}).want(http.StatusNotFound)
	c.post(filesAPI+"/delete", map[string]any{"key": "a.txt"}).want(http.StatusNotFound)
	if len(*calls) != 0 {
		t.Fatalf("feature off, but the bucket was reached: %v", *calls)
	}
}

// A name that could leave the prefix, or match more than one object, is refused
// before gcloud runs.
func TestFilesAPIRefusesUnsafeNames(t *testing.T) {
	srv, _, calls := storageServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	for _, name := range []string{"", "../escape", "a/../../escape", "a*", "a?"} {
		if r := c.post(filesAPI+"/upload", map[string]any{"key": name, "content": "x"}); r.Code == http.StatusOK {
			t.Fatalf("upload %q accepted", name)
		}
		if r := c.post(filesAPI+"/delete", map[string]any{"key": name}); r.Code == http.StatusOK {
			t.Fatalf("delete %q accepted", name)
		}
		lastAuditRow(t, srv, audit.ActionStorageDelete, false)
	}
	for _, q := range []string{"", "..%2Fescape", "a%2A"} {
		for _, path := range []string{"/download", "/preview"} {
			if r := c.get(filesAPI + path + "?object=" + q); r.Code == http.StatusOK {
				t.Fatalf("%s %q accepted", path, q)
			}
		}
	}
	if r := c.get(filesAPI + "?path=..%2Fother"); r.Code == http.StatusOK {
		t.Fatalf("listing outside the prefix: %s", r.Body)
	}
	if len(*calls) != 0 {
		t.Fatalf("an unsafe name reached gcloud: %v", *calls)
	}
}

func TestFilesAPIDownload(t *testing.T) {
	srv, _, _ := storageServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.get(filesAPI + "/download?object=gone.txt").want(http.StatusNotFound)

	size := "11"
	srv.gcsRunner = func(_ context.Context, _ string, _ []string, _ string, args ...string) ([]byte, error) {
		switch joined := strings.Join(args, " "); {
		case strings.HasPrefix(joined, "storage objects describe"):
			return []byte(`{"name":"pre/report.pdf","size":"` + size + `","contentType":"application/pdf"}`), nil
		case strings.HasPrefix(joined, "storage cp"):
			return nil, writeTestFile(args[len(args)-1], []byte("PDF-CONTENT"))
		}
		return nil, fmt.Errorf("unexpected gcloud args: %v", args)
	}
	var got struct{ Name, ContentType, Encoding, Content string }
	c.get(filesAPI + "/download?object=report.pdf").want(http.StatusOK).json(&got)
	raw, _ := base64.StdEncoding.DecodeString(got.Content)
	if got.Name != "report.pdf" || got.ContentType != "application/pdf" || string(raw) != "PDF-CONTENT" {
		t.Fatalf("download = %+v", got)
	}

	size = "999999999999"
	c.get(filesAPI+"/download?object=report.pdf").want(http.StatusBadRequest, "max download")
}

func TestFilesAPIListReportsTheProviderError(t *testing.T) {
	srv, _, _ := storageServer(t)
	srv.gcsRunner = func(context.Context, string, []string, string, ...string) ([]byte, error) {
		return nil, fmt.Errorf("gcloud storage ls: You do not currently have an active account selected")
	}
	r := signIn(t, srv, "admin-1", config.WebRoleAdmin).get(filesAPI)
	if !strings.Contains(r.Body, "active account") {
		t.Fatalf("status=%d body=%s", r.Code, r.Body)
	}
}

// Drive exports a native Google file as a PDF, so the saved name must say so.
func TestFilesAPIDriveNativeFiles(t *testing.T) {
	srv, _, fake := driveStorageServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	fake.describeOK = true
	describe := func(name, ctype string) {
		fake.describeObject = name
		fake.describeEntry = filestore.Entry{Name: name, ContentType: ctype}
	}

	describe("Sheet", "application/vnd.google-apps.spreadsheet")
	var got struct{ Name, ContentType, PreviewKind string }
	for _, path := range []string{"/download", "/preview"} {
		c.get(filesAPI + path + "?object=Sheet").want(http.StatusOK).json(&got)
		if got.Name != "Sheet.pdf" || got.ContentType != "application/pdf" {
			t.Fatalf("%s = %+v", path, got)
		}
	}
	if got.PreviewKind != "pdf" {
		t.Fatalf("previewKind = %q", got.PreviewKind)
	}

	describe("Intake", "application/vnd.google-apps.form")
	c.get(filesAPI + "/download?object=Intake").want(http.StatusBadRequest)
	c.get(filesAPI + "/preview?object=Intake").want(http.StatusBadRequest)

	// HTML from storage must never be shown in the page.
	describe("page.html", "text/html")
	c.get(filesAPI + "/preview?object=page.html").want(http.StatusUnsupportedMediaType)
}

// A GCS object can carry a Google MIME type, but only Drive can export it.
func TestFilesAPIGCSNativeTypeIsNotExported(t *testing.T) {
	srv, _, _ := storageServer(t)
	sheet := filestore.Entry{Name: "Sheet", ContentType: "application/vnd.google-apps.spreadsheet"}
	fake := &fakeFilesBackend{
		listEntries: []filestore.Entry{sheet}, describeObject: "Sheet", describeEntry: sheet, describeOK: true,
	}
	srv.filesBackendFn = func(filestore.Target) (filestore.Backend, error) { return fake, nil }
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	var list struct {
		Files []struct {
			Name                         string
			Downloadable, CannotDownload bool
		}
	}
	c.get(filesAPI).want(http.StatusOK).json(&list)
	if len(list.Files) != 1 || list.Files[0].Downloadable || !list.Files[0].CannotDownload {
		t.Fatalf("list = %+v", list)
	}
	c.get(filesAPI + "/download?object=Sheet").want(http.StatusBadRequest)
	c.get(filesAPI + "/preview?object=Sheet").want(http.StatusBadRequest)
}

func TestFilesAPIDriveObjectNames(t *testing.T) {
	srv, _, fake := driveStorageServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.post(filesAPI+"/upload", map[string]any{"key": "docs/notes.txt", "content": "x", "overwrite": true}).want(http.StatusOK)
	c.post(filesAPI+"/upload", map[string]any{"key": "docs/notes.txt", "content": "x"}).want(http.StatusOK)
	if len(fake.uploads) != 2 || fake.uploads[0].object != "docs/notes.txt" || !fake.uploads[0].overwrite || fake.uploads[1].overwrite {
		t.Fatalf("uploads = %+v", fake.uploads)
	}
	c.post(filesAPI+"/delete", map[string]any{"object": "Report [final].pdf"}).want(http.StatusOK)
	if !slices.Equal(fake.deletes, []string{"Report [final].pdf"}) {
		t.Fatalf("deletes = %v", fake.deletes)
	}

	// A folder whose own name holds a slash is one step, not two.
	fake.listEntries = []filestore.Entry{{Name: "Docs/Customer", IsDir: true}}
	var list struct{ Files []struct{ Path string } }
	c.get(filesAPI).want(http.StatusOK).json(&list)
	if len(list.Files) != 1 || list.Files[0].Path != "Docs%2FCustomer" {
		t.Fatalf("list = %+v", list)
	}
	fake.listPaths = nil
	c.get(filesAPI + "?path=Docs%252FCustomer").want(http.StatusOK)
	if !slices.Equal(fake.listPaths, []string{"Docs%2FCustomer"}) {
		t.Fatalf("list path = %v", fake.listPaths)
	}
}

// A project on the shared store sees only its own folder of it.
func TestFilesAPIInheritedStoreIsIsolated(t *testing.T) {
	t.Run("gcs", func(t *testing.T) {
		srv, cfg, calls := storageServer(t)
		if err := cfg.ClearProjectStorage("proj"); err != nil {
			t.Fatal(err)
		}
		if err := cfg.SetGlobalStorageGCS("company-bucket", "gw", "/etc/keys/svc.json"); err != nil {
			t.Fatal(err)
		}
		signIn(t, srv, "admin-1", config.WebRoleAdmin).get(filesAPI).want(http.StatusOK, `"storageInherited":true`)
		if len(*calls) != 1 || !strings.Contains(strings.Join((*calls)[0], " "), "gs://company-bucket/gw/proj/") {
			t.Fatalf("ls = %v", *calls)
		}
	})
	t.Run("drive", func(t *testing.T) {
		srv, cfg, fake := driveStorageServer(t)
		if err := cfg.ClearProjectStorage("proj"); err != nil {
			t.Fatal(err)
		}
		if err := cfg.SetGlobalStorageDrive("0AGlobalRootFolder", "/etc/keys/drive.json"); err != nil {
			t.Fatal(err)
		}
		fake.folderOpenURL = "https://drive.google.com/drive/folders/isoChildProj"
		signIn(t, srv, "admin-1", config.WebRoleAdmin).get(filesAPI).
			want(http.StatusOK, "folders/isoChildProj").wantNot("folders/0AGlobalRootFolder")
		if len(fake.lists) != 1 || fake.lists[0].FolderID != "0AGlobalRootFolder" || fake.lists[0].IsolationSegment != "proj" {
			t.Fatalf("target = %+v", fake.lists)
		}
	})
}

// Disabled wins over the shared store: nothing is listed, read, or written.
func TestFilesAPIDisabledProjectReachesNoStore(t *testing.T) {
	srv, cfg, fake := driveStorageServer(t)
	if err := cfg.SetGlobalStorageDrive("0ABcdEfghIjKlMnOp", "/etc/keys/drive.json"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectStorageDisabled("proj"); err != nil {
		t.Fatal(err)
	}
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.get(filesAPI).want(http.StatusOK, `"storageDisabled":true`)
	c.get(filesAPI + "/download?object=brief.pdf").want(http.StatusBadRequest)
	c.post(filesAPI+"/upload", map[string]any{"key": "a.txt", "content": "x"}).want(http.StatusBadRequest)
	c.post(filesAPI+"/delete", map[string]any{"key": "a.txt"}).want(http.StatusBadRequest)
	if len(fake.lists)+len(fake.describes)+len(fake.uploads)+len(fake.deletes) != 0 {
		t.Fatalf("a disabled project reached the store: %+v", fake)
	}
}

func TestConfigAPIProjectStorage(t *testing.T) {
	srv, cfg, _ := storageServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	save := func(args map[string]any) webReply {
		t.Helper()
		args["project"], args["action"] = "proj", "save"
		return c.post("/config/project-storage", args)
	}
	save(map[string]any{"backend": "gcs", "gcsBucket": "other-bucket", "prefix": "files/", "credentialsFile": "/etc/keys/other.json"}).want(http.StatusOK)
	want := config.StorageConfig{Backend: config.StorageBackendGCS, GCSBucket: "other-bucket", Prefix: "files", CredentialsFile: "/etc/keys/other.json"}
	check := func(step string) {
		t.Helper()
		if st := cfg.ProjectStorage("proj"); st == nil || *st != want {
			t.Fatalf("%s: stored = %+v", step, st)
		}
	}
	check("save")
	for step, args := range map[string]map[string]any{
		"bad bucket":           {"backend": "gcs", "gcsBucket": "Bad*Bucket"},
		"relative credentials": {"backend": "gcs", "credentialsFile": "keys/svc.json"},
		"empty bucket":         {"backend": "gcs", "gcsBucket": ""},
	} {
		save(args).want(http.StatusBadRequest)
		check(step)
		lastAuditRow(t, srv, audit.ActionConfigSetProjectStorage, false)
	}

	// The project's own folder may be the shared one; it still gets a subfolder.
	if err := cfg.SetGlobalStorageDrive("0ABcdEfghIjKlMnOp", "/etc/keys/drive.json"); err != nil {
		t.Fatal(err)
	}
	save(map[string]any{"backend": "gdrive", "driveFolderId": "0ABcdEfghIjKlMnOp", "credentialsFile": ""}).want(http.StatusOK)
	if st := cfg.ProjectStorage("proj"); st == nil || st.IsolationSegment != "" || st.CredentialsFile != "" {
		t.Fatalf("stored = %+v", st)
	}
	if eff := cfg.EffectiveStorage("proj"); eff == nil || eff.IsolationSegment != "proj" || eff.CredentialsFile != "/etc/keys/drive.json" {
		t.Fatalf("effective = %+v", eff)
	}
}

func TestConfigAPIGlobalStorage(t *testing.T) {
	srv, cfg, _ := storageServer(t)
	c := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	c.post("/config/storage", map[string]any{"backend": "gcs", "gcsBucket": "company-bucket", "prefix": "gw", "credentialsFile": "/etc/keys/g.json"}).want(http.StatusOK)

	signIn(t, srv, "member-1", config.WebRoleMember).
		post("/config/storage", map[string]any{"backend": "gcs", "gcsBucket": "evil-bucket"}).want(http.StatusForbidden)
	if st := cfg.GlobalStorage(); st == nil || st.GCSBucket != "company-bucket" || st.Prefix != "gw" {
		t.Fatalf("global = %+v", st)
	}

	// An empty bucket on a Drive save is not a clear.
	c.post("/config/storage", map[string]any{
		"backend": "gdrive", "driveFolderId": "0ABcdEfghIjKlMnOp", "credentialsFile": "/etc/keys/drive.json", "gcsBucket": "", "prefix": "",
	}).want(http.StatusOK)
	if st := cfg.GlobalStorage(); st == nil || st.Backend != config.StorageBackendGDrive || st.DriveFolderID != "0ABcdEfghIjKlMnOp" || st.GCSBucket != "" {
		t.Fatalf("global = %+v", st)
	}
	if ev := lastAuditRow(t, srv, audit.ActionConfigSetGlobalStorage, true); ev.Detail["cleared"] != false {
		t.Fatalf("audit = %+v", ev.Detail)
	}
	c.post("/config/storage", map[string]any{"backend": "", "gcsBucket": "", "prefix": "", "driveFolderId": "", "credentialsFile": ""}).want(http.StatusOK)
	if st := cfg.GlobalStorage(); st != nil {
		t.Fatalf("cleared, but still %+v", st)
	}
}
