package agentapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/figma"
)

func attachFigma(svc *Service, srv *httptest.Server, keyFor func(string) string) {
	svc.FigmaEnabled = func(string) bool { return true }
	svc.FigmaAPIKey = keyFor
	svc.FigmaNew = func(key string) *figma.Client {
		c := figma.New(key)
		c.Endpoint = srv.URL
		c.HTTP = srv.Client()
		return c
	}
}

func TestGetFigmaUsesCredProjectToken(t *testing.T) {
	t.Parallel()
	var gotToken string
	var gotProject string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Figma-Token")
		if strings.Contains(r.URL.RawQuery, "project=") {
			t.Errorf("tool must not forward a project query: %s", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `{
			"name": "File",
			"editorType": "figma",
			"nodes": {"1:2": {"document": {"id": "1:2", "name": "Card", "type": "FRAME"}}}
		}`)
	}))
	defer srv.Close()

	svc, auth, _, _ := testService(t)
	attachFigma(svc, srv, func(project string) string {
		gotProject = project
		if project == "app" {
			return "token-app"
		}
		return "token-other"
	})
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultShipCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// A project argument on the call cannot exist: GetFigma has no such parameter.
	// Passing one through the URL query must not retarget the account.
	out, err := svc.GetFigma(t.Context(), raw, "https://www.figma.com/design/AbC123/Card?node-id=1-2&project=other", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if gotProject != "app" || gotToken != "token-app" {
		t.Fatalf("project=%q token=%q", gotProject, gotToken)
	}
	if out.Node == nil || out.Node.Name != "Card" || out.FileKey != "AbC123" || out.NodeID != "1:2" {
		t.Fatalf("%+v", out)
	}
	enc, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(enc), "token-app") || strings.Contains(string(enc), "token-other") {
		t.Fatalf("token leaked: %s", enc)
	}

	rawOther, _, err := auth.Mint("t2", "other", "a", "", agentauth.DefaultShipCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetFigma(t.Context(), rawOther, "AbC123", "1:2", false); err != nil {
		t.Fatal(err)
	}
	if gotProject != "other" || gotToken != "token-other" {
		t.Fatalf("other project=%q token=%q", gotProject, gotToken)
	}
}

func TestGetFigmaDisabledNoKeyForbiddenNoHTTP(t *testing.T) {
	t.Parallel()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer srv.Close()
	svc, auth, _, _ := testService(t)
	attachFigma(svc, srv, func(string) string { return "token-app" })
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultShipCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	svc.FigmaEnabled = func(string) bool { return false }
	if _, err := svc.GetFigma(t.Context(), raw, "AbC123", "1:2", false); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("disabled: %v", err)
	}
	svc.FigmaEnabled = func(string) bool { return true }
	svc.FigmaAPIKey = func(string) string { return "" }
	if _, err := svc.GetFigma(t.Context(), raw, "AbC123", "1:2", false); err == nil || !strings.Contains(err.Error(), "no API token") {
		t.Fatalf("nokey: %v", err)
	}
	if _, err := svc.FigmaImage(t.Context(), raw, "AbC123", "1:2", false); err == nil || !strings.Contains(err.Error(), "no API token") {
		t.Fatalf("image nokey: %v", err)
	}
	caps := agentauth.DefaultShipCaps()
	caps.FigmaRead = false
	rawNo, _, err := auth.Mint("t1b", "app", "a", "", caps, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	svc.FigmaAPIKey = func(string) string { return "token-app" }
	if _, err := svc.GetFigma(t.Context(), rawNo, "AbC123", "1:2", false); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("cap: %v", err)
	}
	if _, err := svc.GetFigma(t.Context(), raw, "https://www.figma.com/board/AbC123/Jam", "", false); err == nil || !strings.Contains(err.Error(), "FigJam") {
		t.Fatalf("figjam: %v", err)
	}
	if hits != 0 {
		t.Fatalf("http hits=%d", hits)
	}
}

func TestFigmaImageTooLargeIsText(t *testing.T) {
	t.Parallel()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/v1/images/") {
			_, _ = io.WriteString(w, `{"err":null,"images":{"1:2":"`+srv.URL+`/big"}}`)
			return
		}
		_, _ = w.Write(bytes.Repeat([]byte("x"), 1536*1024+8))
	}))
	defer srv.Close()

	svc, auth, _, _ := testService(t)
	attachFigma(svc, srv, func(string) string { return "token-app" })
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultShipCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	img, err := svc.FigmaImage(t.Context(), raw, "https://www.figma.com/design/AbC123/Card?node-id=1-2", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !img.TooBig || len(img.PNG) != 0 || img.Caption != "render is too large; narrow the node" {
		t.Fatalf("%+v", img)
	}
	if strings.Contains(img.Caption, "token-app") {
		t.Fatal("token leaked")
	}
	blocks := img.ContentBlocks()
	if len(blocks) != 1 || blocks[0]["type"] != "text" {
		t.Fatalf("blocks=%v", blocks)
	}
}
