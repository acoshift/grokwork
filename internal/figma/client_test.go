package figma

import (
	"bytes"
	jsonv1 "encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseRef(t *testing.T) {
	t.Parallel()
	key, node, err := ParseRef("https://www.figma.com/design/AbC123/Button?node-id=12-34", "")
	if err != nil || key != "AbC123" || node != "12:34" {
		t.Fatalf("design: key=%q node=%q err=%v", key, node, err)
	}
	key, node, err = ParseRef("https://figma.com/file/AbC123/Name", "9-8")
	if err != nil || key != "AbC123" || node != "9:8" {
		t.Fatalf("override: key=%q node=%q err=%v", key, node, err)
	}
	key, node, err = ParseRef("AbC123", "I1:2;3:4")
	if err != nil || key != "AbC123" || node != "I1:2;3:4" {
		t.Fatalf("bare: key=%q node=%q err=%v", key, node, err)
	}
	if _, _, err := ParseRef("https://www.figma.com/board/AbC123/Jam", ""); err == nil || !strings.Contains(err.Error(), "FigJam") {
		t.Fatalf("figjam: %v", err)
	}
	if _, _, err := ParseRef("https://www.figma.com/slides/AbC123/Deck", ""); err == nil || !strings.Contains(err.Error(), "Slides") {
		t.Fatalf("slides: %v", err)
	}
	if _, _, err := ParseRef("https://evil.example/design/AbC123/x", ""); err == nil {
		t.Fatal("foreign host")
	}
	if _, _, err := ParseRef("", ""); err == nil {
		t.Fatal("empty")
	}
}

func TestOutlineTrimsNode(t *testing.T) {
	t.Parallel()
	const token = "figd_super_secret"
	var gotIDs, gotDepth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Figma-Token") != token {
			t.Errorf("token header=%q", r.Header.Get("X-Figma-Token"))
		}
		if strings.Contains(r.URL.Path, "/nodes") {
			gotIDs = r.URL.Query().Get("ids")
			_, _ = io.WriteString(w, `{
				"name": "File",
				"editorType": "figma",
				"nodes": {
					"12:34": {
						"document": {
							"id": "12:34",
							"name": "Button",
							"type": "INSTANCE",
							"componentId": "c1",
							"characters": "`+strings.Repeat("x", 500)+`",
							"absoluteBoundingBox": {"x": 1, "y": 2, "width": 10, "height": 20},
							"fills": [{"type": "SOLID", "color": {"r": 1, "g": 0, "b": 0, "a": 1}}],
							"children": []
						},
						"components": {"c1": {"name": "Button/Primary"}}
					}
				}
			}`)
			return
		}
		gotDepth = r.URL.Query().Get("depth")
		_, _ = io.WriteString(w, `{"name":"File","editorType":"figjam","document":{"id":"0:0","name":"Page","type":"CANVAS"}}`)
	}))
	defer srv.Close()

	c := New(token)
	c.Endpoint = srv.URL
	c.HTTP = srv.Client()

	key, node, err := ParseRef("https://www.figma.com/design/AbC123/Button?node-id=12-34", "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Outline(t.Context(), key, node)
	if err != nil {
		t.Fatal(err)
	}
	if gotIDs != "12:34" {
		t.Fatalf("ids=%q", gotIDs)
	}
	if out.FileKey != "AbC123" || out.Node == nil || out.Node.Name != "Button" || out.Node.Fill != "#FF0000" || out.Node.Component != "Button/Primary" {
		t.Fatalf("%+v", out)
	}
	if out.Node.Bounds == nil || out.Node.Bounds.Width != 10 {
		t.Fatalf("bounds=%+v", out.Node.Bounds)
	}
	if !out.Truncated || !strings.HasSuffix(out.Node.Text, "…") || len([]rune(strings.TrimSuffix(out.Node.Text, "…"))) != maxTextRunes {
		t.Fatalf("text trim truncated=%v text=%q", out.Truncated, out.Node.Text)
	}

	_, err = c.Outline(t.Context(), "AbC123", "")
	if err == nil || !strings.Contains(err.Error(), "FigJam") || strings.Contains(err.Error(), token) {
		t.Fatalf("figjam: %v", err)
	}
	if gotDepth != "2" {
		t.Fatalf("depth=%q", gotDepth)
	}
}

func TestOutlineCapsDepthAndChildren(t *testing.T) {
	t.Parallel()
	children := make([]any, 50)
	for i := range children {
		children[i] = map[string]any{"id": "2:1", "name": "kid", "type": "RECTANGLE"}
	}
	var deep any = map[string]any{"id": "9:9", "name": "bottom", "type": "TEXT", "characters": "leaf"}
	for range 8 {
		deep = map[string]any{
			"id": "1:1", "name": "nest", "type": "FRAME",
			"children": []any{deep},
		}
	}
	body, err := jsonv1.Marshal(map[string]any{
		"name": "File", "editorType": "figma",
		"document": map[string]any{
			"id": "0:0", "name": "Doc", "type": "DOCUMENT",
			"children": []any{
				map[string]any{"id": "0:1", "name": "Wide", "type": "FRAME", "children": children},
				deep,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := decodeOutline(body, "AbC123", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Node == nil || len(out.Node.Children) != 2 {
		t.Fatalf("top=%+v", out.Node)
	}
	wideNode := out.Node.Children[0]
	if len(wideNode.Children) != maxOutlineChildren || wideNode.OmittedChildren != 10 {
		t.Fatalf("wide children=%d omitted=%d", len(wideNode.Children), wideNode.OmittedChildren)
	}
	n := &out.Node.Children[1]
	nodes := 1
	for len(n.Children) > 0 {
		next := n.Children[0]
		n = &next
		nodes++
	}
	if nodes != maxOutlineDepth || n.OmittedChildren != 1 || n.Name == "bottom" {
		t.Fatalf("nodes=%d last=%+v", nodes, n)
	}
	if !out.Truncated {
		t.Fatal("expected truncated")
	}
}

func TestRenderPNG(t *testing.T) {
	t.Parallel()
	const token = "figd_super_secret"
	var pngBytes []byte
	{
		var buf bytes.Buffer
		img := image.NewNRGBA(image.Rect(0, 0, 2, 3))
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		pngBytes = buf.Bytes()
	}
	var imageAuth string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/v1/images/") && r.URL.Query().Get("ids") == "1:2":
			if r.Header.Get("X-Figma-Token") != token {
				t.Errorf("api token=%q", r.Header.Get("X-Figma-Token"))
			}
			if r.URL.Query().Get("scale") != "1" || r.URL.Query().Get("format") != "png" {
				t.Errorf("query=%s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"err":null,"images":{"1:2":"`+srv.URL+`/render"}}`)
		case strings.Contains(r.URL.Path, "/v1/images/") && r.URL.Query().Get("ids") == "9:9":
			_, _ = io.WriteString(w, `{"err":null,"images":{"9:9":"http://127.0.0.1:1/secret"}}`)
		case strings.Contains(r.URL.Path, "/v1/images/") && r.URL.Query().Get("ids") == "8:8":
			_, _ = io.WriteString(w, `{"err":null,"images":{"8:8":"`+srv.URL+`/hop"}}`)
		case strings.Contains(r.URL.Path, "/v1/images/") && r.URL.Query().Get("ids") == "7:7":
			_, _ = io.WriteString(w, `{"err":null,"images":{"7:7":"`+srv.URL+`/big"}}`)
		case r.URL.Path == "/render":
			imageAuth = r.Header.Get("X-Figma-Token")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case r.URL.Path == "/hop":
			http.Redirect(w, r, "http://127.0.0.1:1/nope", http.StatusFound)
		case r.URL.Path == "/big":
			_, _ = w.Write(bytes.Repeat([]byte("x"), maxPNGBytes+8))
		case strings.Contains(r.URL.Path, "/v1/files/"):
			http.Error(w, "nope "+token, http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(token)
	c.Endpoint = srv.URL
	c.HTTP = srv.Client()

	render, err := c.RenderPNG(t.Context(), "AbC123", "1:2")
	got, w, h := render.PNG, render.Width, render.Height
	if err != nil {
		t.Fatal(err)
	}
	if w != 2 || h != 3 || !bytes.Equal(got, pngBytes) {
		t.Fatalf("png %dx%d len=%d", w, h, len(got))
	}
	if imageAuth != "" {
		t.Fatalf("image request carried token %q", imageAuth)
	}

	_, err = c.RenderPNG(t.Context(), "AbC123", "9:9")
	if err == nil || !strings.Contains(err.Error(), "rejected") || strings.Contains(err.Error(), token) {
		t.Fatalf("private url: %v", err)
	}
	_, err = c.RenderPNG(t.Context(), "AbC123", "8:8")
	if err == nil || !strings.Contains(err.Error(), "rejected") || strings.Contains(err.Error(), token) {
		t.Fatalf("redirect: %v", err)
	}
	_, err = c.RenderPNG(t.Context(), "AbC123", "7:7")
	if err == nil || !strings.Contains(err.Error(), "too large") || strings.Contains(err.Error(), token) {
		t.Fatalf("big: %v", err)
	}

	_, err = c.Outline(t.Context(), "AbC123", "1:2")
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), token) {
		t.Fatalf("scrub: %v", err)
	}
}

func TestMissingTokenDoesNotCall(t *testing.T) {
	t.Parallel()
	hits := 0
	c := New("")
	c.HTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		return nil, io.EOF
	})}
	if _, err := c.Outline(t.Context(), "AbC123", "1:2"); err == nil || !strings.Contains(err.Error(), "missing API token") {
		t.Fatalf("outline: %v", err)
	}
	if _, err := c.RenderPNG(t.Context(), "AbC123", "1:2"); err == nil || !strings.Contains(err.Error(), "missing API token") {
		t.Fatalf("render: %v", err)
	}
	if hits != 0 {
		t.Fatalf("http hits=%d", hits)
	}
}

func TestAPIRedirectDoesNotForwardToken(t *testing.T) {
	t.Parallel()
	const token = "figd_super_secret"
	var stolen string
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stolen = r.Header.Get("X-Figma-Token")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(evil.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	c := New(token)
	c.Endpoint = srv.URL
	c.HTTP = srv.Client()
	_, err := c.Outline(t.Context(), "AbC123", "1:2")
	if err == nil || !strings.Contains(err.Error(), "refused redirect") || strings.Contains(err.Error(), token) {
		t.Fatalf("redirect: %v", err)
	}
	if stolen != "" {
		t.Fatalf("token forwarded on redirect: %q", stolen)
	}
}

func TestRateLimitIsNotRetried(t *testing.T) {
	t.Parallel()
	const token = "figd_super_secret"
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "slow down "+token, http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := New(token)
	c.Endpoint = srv.URL
	c.HTTP = srv.Client()
	_, err := c.Outline(t.Context(), "AbC123", "1:2")
	if err == nil || !strings.Contains(err.Error(), "429") || strings.Contains(err.Error(), token) {
		t.Fatalf("429: %v", err)
	}
	if hits != 1 {
		t.Fatalf("hits=%d", hits)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
