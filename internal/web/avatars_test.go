package web

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/acoshift/grokwork/internal/config"
)

// noPictures is the transport of every test that does not bring its own.
type noPictures struct{}

func (noPictures) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no network in tests")
}

// fakePictures stands in for the providers, by host and path.
type fakePictures struct {
	mu    sync.Mutex
	asked []string
	serve func(r *http.Request) (*http.Response, error)
}

func (f *fakePictures) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.asked = append(f.asked, r.URL.String())
	serve := f.serve
	f.mu.Unlock()
	return serve(r)
}

func (f *fakePictures) set(serve func(r *http.Request) (*http.Response, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.serve = serve
}

func (f *fakePictures) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func pictureReply(code int, body []byte) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
	}
}

func testPicture(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const discordPicture = "https://cdn.discordapp.com/avatars/1/abc.png?size=64"

func testAvatarStore(t *testing.T, f *fakePictures) *avatarStore {
	t.Helper()
	a := newAvatarStore(t.TempDir())
	a.client = newAvatarClient(f)
	return a
}

// waitPictures waits until nothing is being fetched.
func waitPictures(t *testing.T, a *avatarStore) {
	t.Helper()
	for range 500 {
		a.mu.Lock()
		n := len(a.running)
		a.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still fetching")
}

func TestAvatarSourceTakesOnlyTheProviders(t *testing.T) {
	for raw, want := range map[string]string{
		discordPicture: config.ActorKindDiscord,
		"https://avatars.githubusercontent.com/u/999?v=4":    config.ActorKindGitHub,
		"https://lh3.googleusercontent.com/a/abc=s96-c":      config.ActorKindGoogle,
		"http://cdn.discordapp.com/avatars/1/abc.png":        "",
		"https://cdn.discordapp.com:8443/avatars/1/abc.png":  "",
		"https://me@cdn.discordapp.com/avatars/1/abc.png":    "",
		"https://cdn.discordapp.com.example/avatars/1/a.png": "",
		"https://googleusercontent.com/a/abc":                "",
		"https://evilgoogleusercontent.com/a/abc":            "",
		"https://127.0.0.1/a.png":                            "",
		"https://cdn.discordapp.com/embed/avatars/3.png":     "",
		"/a.png": "",
		"":       "",
	} {
		_, provider, ok := avatarSource(raw)
		if ok != (want != "") || ok && provider != want {
			t.Errorf("avatarSource(%q) = %q, %v, want %q", raw, provider, ok, want)
		}
	}
}

func TestAvatarFetchURLAsksForALargerStillPicture(t *testing.T) {
	for raw, want := range map[string]string{
		"https://cdn.discordapp.com/avatars/1/a_bc.gif?size=64": "https://cdn.discordapp.com/avatars/1/a_bc.png?size=256",
		"https://avatars.githubusercontent.com/u/999?v=4":       "https://avatars.githubusercontent.com/u/999?s=256&v=4",
		"https://lh3.googleusercontent.com/a/abc=s96-c":         "https://lh3.googleusercontent.com/a/abc=s256-c",
		"https://lh3.googleusercontent.com/a-/abc":              "https://lh3.googleusercontent.com/a-/abc",
	} {
		u, provider, _ := avatarSource(raw)
		if got := avatarFetchURL(u, provider); got != want {
			t.Errorf("fetch address of %q = %q, want %q", raw, got, want)
		}
	}
}

// Whatever goes wrong with a new picture, the one before it stays.
func TestAvatarKeepsTheOldCopy(t *testing.T) {
	old := testPicture(t, color.Black)
	for name, serve := range map[string]func(*http.Request) (*http.Response, error){
		"redirect": func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "cdn.discordapp.com" || r.URL.Path != "/avatars/1/abc.png" {
				t.Errorf("followed a redirect to %s", r.URL)
			}
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://cdn.discordapp.com/avatars/2/x.png"}}, Body: http.NoBody, Request: r}, nil
		},
		"html":      pictureReply(200, []byte("<!doctype html><script>1</script>")),
		"svg":       pictureReply(200, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`)),
		"empty":     pictureReply(200, nil),
		"too large": pictureReply(200, append(testPicture(t, color.White), make([]byte, avatarMaxBytes)...)),
		"not found": pictureReply(404, testPicture(t, color.White)),
		"no answer": noPictures{}.RoundTrip,
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakePictures{serve: pictureReply(200, old)}
			a := testAvatarStore(t, f)
			a.refresh("1", discordPicture)
			waitPictures(t, a)
			version, rev := a.version("1"), a.rev.Load()
			if version == "" || rev != 1 {
				t.Fatalf("version=%q rev=%d after the first fetch", version, rev)
			}
			f.set(serve)
			a.refresh("1", discordPicture)
			waitPictures(t, a)
			body, ctype, got, err := a.read("1")
			if err != nil || got != version || ctype != "image/png" || !bytes.Equal(body, old) || a.rev.Load() != rev {
				t.Fatalf("version=%q type=%q err=%v rev=%d", got, ctype, err, a.rev.Load())
			}
		})
	}
}

func TestAvatarNewPictureReplacesTheFile(t *testing.T) {
	f := &fakePictures{serve: pictureReply(200, testPicture(t, color.Black))}
	a := testAvatarStore(t, f)
	a.refresh("google:1/../x", discordPicture)
	waitPictures(t, a)
	first := a.version("google:1/../x")

	// The same address can have a new picture.
	f.set(pictureReply(200, testPicture(t, color.White)))
	a.refresh("google:1/../x", discordPicture)
	waitPictures(t, a)
	second := a.version("google:1/../x")
	if second == "" || second == first {
		t.Fatalf("versions %q and %q", first, second)
	}
	files, err := os.ReadDir(a.dir)
	if err != nil || len(files) != 1 || strings.Contains(files[0].Name(), "google") {
		t.Fatalf("files=%v err=%v", files, err)
	}

	again := newAvatarStore(filepath.Dir(a.dir))
	if got := again.version("google:1/../x"); got != second {
		t.Fatalf("version after a restart = %q, want %q", got, second)
	}
}

// A list asks for what is missing each time it is read, so a picture that cannot be
// had must not be asked for each time.
func TestAvatarFailedFetchWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakePictures{serve: pictureReply(500, nil)}
		a := testAvatarStore(t, f)
		for range 3 {
			a.want("1", discordPicture)
			synctest.Wait()
		}
		if got := f.calls(); len(got) != 1 {
			t.Fatalf("asked %d times", len(got))
		}
		time.Sleep(avatarRetry + time.Second)
		f.set(pictureReply(200, testPicture(t, color.Black)))
		for range 3 {
			a.want("1", discordPicture)
			synctest.Wait()
		}
		if got := f.calls(); len(got) != 2 || a.version("1") == "" {
			t.Fatalf("asked %d times, version %q", len(got), a.version("1"))
		}
	})
}

func TestAvatarOneFetchForAnAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		open := make(chan struct{})
		f := &fakePictures{serve: func(r *http.Request) (*http.Response, error) {
			<-open
			return pictureReply(200, testPicture(t, color.Black))(r)
		}}
		a := testAvatarStore(t, f)
		for range 5 {
			a.want("1", discordPicture)
		}
		synctest.Wait()
		if n := len(f.calls()); n != 1 {
			t.Fatalf("%d fetches at the same time", n)
		}
		// Someone signs in with another picture meanwhile.
		a.refresh("1", "https://cdn.discordapp.com/avatars/1/new.png?size=64")
		close(open)
		synctest.Wait()
		if got := f.calls(); len(got) != 2 || !strings.Contains(got[1], "/new.png") || !a.isFrom("1", "https://cdn.discordapp.com/avatars/1/new.png?size=64") {
			t.Fatalf("asked %v", got)
		}
	})
}

// Discord answers after the person is in, or not at all.
func TestSignInDoesNotWaitForThePicture(t *testing.T) {
	f := newAuthFixture(t, nil)
	open, asked := make(chan struct{}), make(chan struct{}, 1)
	picture := testPicture(t, color.Black)
	f.srv.avatars.client = newAvatarClient(&fakePictures{serve: func(r *http.Request) (*http.Response, error) {
		asked <- struct{}{}
		<-open
		return pictureReply(200, picture)(r)
	}})
	w := loginVia(t, f.srv.Handler(), config.ActorKindDiscord, "code-admin", "")
	sid := sessionCookie(w)
	if sid == "" {
		t.Fatalf("no session: status=%d", w.Code)
	}
	<-asked
	c := webAPIClient{srv: f.srv, sid: sid}
	if rows := c.get(t, "/people").want(t, 200).rows("people"); len(rows) != 0 {
		t.Fatalf("people=%v before the picture is here", rows)
	}
	before := f.srv.computeLiveRevs().Config
	close(open)
	waitPictures(t, f.srv.avatars)
	if f.srv.computeLiveRevs().Config == before {
		t.Fatal("open pages do not hear of a new picture")
	}
	rows := c.get(t, "/people").want(t, 200).rows("people")
	if len(rows) != 1 || rows[0]["id"] != "admin-1" || rows[0]["version"] == "" {
		t.Fatalf("people=%v", rows)
	}
	if got := c.get(t, "/account").want(t, 200).body["pictureFrom"]; got != "Discord" {
		t.Fatalf("pictureFrom=%v", got)
	}
	if strings.Contains(c.get(t, "/whoami").want(t, 200).raw, "discordapp") {
		t.Fatal("the browser gets the provider's address")
	}
}

func TestPicturesAreForPeopleOfOneProject(t *testing.T) {
	srv := twoProjectAuthServer(t)
	fake := &fakePictures{serve: pictureReply(200, testPicture(t, color.Black))}
	srv.avatars.client = newAvatarClient(fake)
	linkFixture(t, &authFixture{srv: srv}, map[string]string{"github:999": "member-1"})
	if err := srv.identity.RefreshHandle("github:999", "octo"); err != nil {
		t.Fatal(err)
	}
	if err := srv.cfg.AddProjectAllowedUser("public", "mate-1"); err != nil {
		t.Fatal(err)
	}
	// google:left has signed in once, and is in no project now.
	for _, id := range []string{"member-1", "mate-1", "other-user", "google:left"} {
		if err := srv.webUsers.Upsert(id, id, discordPicture); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.webUsers.Upsert("admin-1", "No picture", ""); err != nil {
		t.Fatal(err)
	}
	admin := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)
	member := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	admin.get(t, "/people").want(t, 200)
	waitPictures(t, srv.avatars)

	ids := func(r webAPIReply) (out []string) {
		for _, row := range r.rows("people") {
			out = append(out, row["id"].(string))
		}
		return out
	}
	if got := ids(admin.get(t, "/people").want(t, 200)); !slices.Equal(got, []string{"google:left", "mate-1", "member-1", "other-user"}) {
		t.Fatalf("admin sees %v", got)
	}
	mine := member.get(t, "/people").want(t, 200)
	if got := ids(mine); !slices.Equal(got, []string{"mate-1", "member-1"}) {
		t.Fatalf("member sees %v", got)
	}
	if got := mine.rows("people")[1]["githubLogin"]; got != "octo" {
		t.Fatalf("githubLogin=%v", got)
	}

	for _, id := range []string{"member-1", "discord:member-1", "github:999", "mate-1"} {
		member.get(t, "/people/"+id+"/picture").want(t, 200)
	}
	// Someone else's, nobody's, and one that is not there cannot be told apart.
	missing := member.get(t, "/people/nobody/picture").want(t, 404).raw
	for _, id := range []string{"other-user", "google:left", "admin-1"} {
		if got := member.get(t, "/people/"+id+"/picture").want(t, 404).raw; got != missing {
			t.Errorf("%s: %s, and of an unknown account %s", id, got, missing)
		}
	}
	if n := len(fake.calls()); n != 4 {
		t.Errorf("%d fetches for 4 pictures", n)
	}

	version := mine.rows("people")[1]["version"].(string)
	for v, want := range map[string]string{version: "private, max-age=31536000, immutable", "old": "private, no-cache", "": "private, no-cache"} {
		w := webAPIReq(t, srv, http.MethodGet, "/people/member-1/picture?v="+v, member.sid, "", "")
		h := w.Header()
		if h.Get("Cache-Control") != want || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("v=%q: headers %v", v, h)
		}
	}
	if w := webAPIReq(t, srv, http.MethodGet, "/people/member-1/picture", "", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", w.Code)
	}
}
