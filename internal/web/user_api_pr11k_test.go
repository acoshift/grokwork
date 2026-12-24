package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/filestore"
)

func TestUserAPIFilesListIncludesStorageSourceAndRowMeta(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectStorageDrive("proj", "0ABcdEfghIjKlMnOp", "/etc/keys/drive.json"); err != nil {
		t.Fatal(err)
	}
	const fileURL = "https://drive.google.com/file/d/fileNotes/view"
	const formURL = "https://docs.google.com/forms/d/fileIntake/edit"
	fake := &fakeFilesBackend{
		folderOpenURL: "https://drive.google.com/drive/folders/0ABcdEfghIjKlMnOp",
		listEntries: []filestore.Entry{
			{Name: "notes.txt", Size: 12, ContentType: "text/plain", OpenURL: fileURL},
			{Name: "Intake", Size: 0, ContentType: "application/vnd.google-apps.form", OpenURL: formURL},
		},
	}
	f.srv.filesBackendFn = func(filestore.Target) (filestore.Backend, error) { return fake, nil }

	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["storageBackend"] != "gdrive" || out["storageDriveFolderId"] != "0ABcdEfghIjKlMnOp" {
		t.Fatalf("drive source=%v", out)
	}
	if out["storageInherited"] != false || out["storageDisabled"] != false || out["storageNotConfigured"] != false {
		t.Fatalf("drive flags=%v", out)
	}
	if strings.Contains(got.Body.String(), "/etc/keys/drive.json") {
		t.Fatalf("list leaked credentials path: %s", got.Body.String())
	}
	files, _ := out["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("files=%v", out["files"])
	}
	notes, _ := files[0].(map[string]any)
	if notes["openURL"] != fileURL || notes["kindLabel"] != "TXT" || notes["cannotDownload"] == true {
		t.Fatalf("notes row=%v", notes)
	}
	form, _ := files[1].(map[string]any)
	if form["openURL"] != formURL || form["kindLabel"] != "Google file" || form["cannotDownload"] != true {
		t.Fatalf("form row=%v", form)
	}
}

func TestUserAPIFilesListGCSIncludesBucketAndInherited(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetGlobalStorageGCS("company-bucket", "gw", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	fake := &fakeFilesBackend{listEntries: []filestore.Entry{{Name: "notes.txt", Size: 4, ContentType: "text/plain"}}}
	f.srv.filesBackendFn = func(filestore.Target) (filestore.Backend, error) { return fake, nil }

	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["storageBackend"] != "gcs" || out["storageBucket"] != "company-bucket" || out["storagePrefix"] != "gw/proj" {
		t.Fatalf("gcs source=%v", out)
	}
	if out["storageInherited"] != true {
		t.Fatalf("inherited=%v", out["storageInherited"])
	}
	if strings.Contains(got.Body.String(), "folderOpenURL") || strings.Contains(got.Body.String(), `"openURL"`) {
		t.Fatalf("GCS list included Drive URLs: %s", got.Body.String())
	}
}

func TestUserAPIFilesListDistinguishesDisabledAndUnconfigured(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Storage = true
	})
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)

	none := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", member, "", "")
	if none.Code != http.StatusOK {
		t.Fatalf("unconfigured status=%d body=%s", none.Code, none.Body.String())
	}
	nout := userAPIDecodeMap(t, none.Body)
	if nout["configured"] != false || nout["storageNotConfigured"] != true || nout["storageDisabled"] != false {
		t.Fatalf("unconfigured=%v", nout)
	}

	if err := f.cfg.SetGlobalStorageGCS("company-bucket", "gw", "/etc/keys/svc.json"); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectStorageDisabled("proj"); err != nil {
		t.Fatal(err)
	}
	off := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/files", member, "", "")
	if off.Code != http.StatusOK {
		t.Fatalf("disabled status=%d body=%s", off.Code, off.Body.String())
	}
	oout := userAPIDecodeMap(t, off.Body)
	if oout["configured"] != false || oout["storageDisabled"] != true || oout["storageNotConfigured"] != false {
		t.Fatalf("disabled=%v", oout)
	}
}
