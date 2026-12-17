package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	// The check logs every file it verifies; the tests only look at failures,
	// so the console stays quiet.
	SetLevel(9)
	os.Exit(m.Run())
}

// fakeHost behaves like the reference host in front of a bucket: reads need the
// Basic credentials, writes need the admin token, an unknown key is a 404.
type fakeHost struct {
	files      map[string][]byte
	basicUser  string
	basicPass  string
	adminToken string
	// open serves reads without credentials, which is what a host that lost
	// its password check, or one sitting behind a public route, looks like.
	open bool
	// writeStatus and writeBody replace the answer of a write, which is how a
	// missing binding (500) and a wrong token (403) are simulated.
	writeStatus int
	writeBody   string
}

func (f *fakeHost) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		if r.Method == http.MethodPut || r.Method == http.MethodDelete {
			if f.writeStatus != 0 {
				w.WriteHeader(f.writeStatus)
				_, _ = io.WriteString(w, f.writeBody)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+f.adminToken {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, "forbidden\n")
				return
			}
			if r.Method == http.MethodDelete {
				delete(f.files, key)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			body, _ := io.ReadAll(r.Body)
			f.files[key] = body
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, "stored %d bytes\n", len(body))
			return
		}

		// A read is served with the same two credentials the phone carries.
		user, pass, ok := r.BasicAuth()
		if !f.open && (!ok || user != f.basicUser || pass != f.basicPass) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, "unauthorized\n")
			return
		}
		data, found := f.files[key]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "not found\n")
			return
		}
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(data)
	})
}

// publishedHost returns a host that serves a small, consistent repository:
// an entry point, an index that names an APK, an icon and a screenshot, and the
// files themselves.
func publishedHost(t *testing.T) *fakeHost {
	t.Helper()

	index := []byte(`{
  "repo": {"icon": {"en-US": {"name": "/icons/icon.png", "sha256": "", "size": 3}}},
  "packages": {
    "com.ghost.messenger": {
      "metadata": {
        "icon": {"en-US": {"name": "/icons/app.png", "sha256": "", "size": 4}},
        "screenshots": {"phone": {"en-US": [{"name": "/screenshots/one.png", "sha256": "", "size": 5}]}}
      },
      "versions": {"1": {"file": {"name": "/app-release.apk", "sha256": "", "size": 6}}}
    }
  }
}`)
	digest := sha256.Sum256(index)
	entryJSON, err := buildEntry(fileV2{
		Name:   "/" + indexV2Name,
		SHA256: hex.EncodeToString(digest[:]),
		Size:   int64(len(index)),
	}, 1, 1790467200000)
	if err != nil {
		t.Fatalf("failed to build entry.json: %v", err)
	}

	return &fakeHost{
		basicUser:  "ghost",
		basicPass:  "reader-password",
		adminToken: "admin-token",
		files: map[string][]byte{
			entryName:             entryJSON,
			indexV2Name:           index,
			indexV1Name:           []byte(`{"repo":{}}`),
			indexV1JarName:        []byte("signed v1 index"),
			entryJarName:          []byte("signed entry"),
			"app-release.apk":     []byte("apk!!!"),
			"icons/icon.png":      []byte("ico"),
			"icons/app.png":       []byte("icon"),
			"screenshots/one.png": []byte("shot!"),
		},
	}
}

// newTestChecker points a checker at the given host.
func newTestChecker(host *fakeHost, server *httptest.Server) *checker {
	return &checker{
		client:     server.Client(),
		baseURL:    server.URL,
		basicUser:  host.basicUser,
		basicPass:  host.basicPass,
		adminToken: host.adminToken,
		log:        New(logComponent),
	}
}

func TestCheckAcceptsAPublishedRepository(t *testing.T) {
	host := publishedHost(t)
	server := httptest.NewServer(host.handler())
	defer server.Close()

	if err := newTestChecker(host, server).run(context.Background()); err != nil {
		t.Fatalf("the check rejected a healthy repository: %v", err)
	}
	if _, found := host.files[probeName]; found {
		t.Error("the probe object stayed behind in the repository")
	}
}

func TestCheckAcceptsAPublicRepository(t *testing.T) {
	host := publishedHost(t)
	host.open = true
	server := httptest.NewServer(host.handler())
	defer server.Close()

	checker := newTestChecker(host, server)
	checker.public = true
	checker.basicUser = ""
	checker.basicPass = ""
	if err := checker.run(context.Background()); err != nil {
		t.Fatalf("the check rejected a healthy public repository: %v", err)
	}
}

func TestCheckRejectsAPublicRepositoryThatStillNeedsCredentials(t *testing.T) {
	host := publishedHost(t)
	server := httptest.NewServer(host.handler())
	defer server.Close()

	checker := newTestChecker(host, server)
	checker.public = true
	checker.basicUser = ""
	checker.basicPass = ""
	err := checker.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "without credentials") {
		t.Fatalf("a public repository that refuses anonymous reads was accepted: %v", err)
	}
}

func TestCheckRejectsAnOpenRepository(t *testing.T) {
	host := publishedHost(t)
	// A host that lost its password check answers an anonymous read.
	host.open = true
	server := httptest.NewServer(host.handler())
	defer server.Close()

	err := newTestChecker(host, server).run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "without a password") {
		t.Fatalf("an open repository was accepted: %v", err)
	}
}

func TestCheckRejectsUnknownReadCredentials(t *testing.T) {
	host := publishedHost(t)
	server := httptest.NewServer(host.handler())
	defer server.Close()

	checker := newTestChecker(host, server)
	checker.basicPass = "a password the host does not know"
	err := checker.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "BASIC_USER") {
		t.Fatalf("wrong read credentials were accepted: %v", err)
	}
}

func TestCheckRejectsAnAdminTokenThehostRefuses(t *testing.T) {
	host := publishedHost(t)
	server := httptest.NewServer(host.handler())
	defer server.Close()

	// The publish file carries a token the host does not know.
	checker := newTestChecker(host, server)
	checker.adminToken = "the token from the publish file"
	err := checker.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "ADMIN_TOKEN") {
		t.Fatalf("a refused admin token was accepted: %v", err)
	}
}

func TestCheckPassesOnThehostDiagnostic(t *testing.T) {
	host := publishedHost(t)
	host.writeStatus = http.StatusInternalServerError
	host.writeBody = "configuration error: the REPO bucket binding is missing; env has: BASIC_PASS, BASIC_USER\n"
	server := httptest.NewServer(host.handler())
	defer server.Close()

	err := newTestChecker(host, server).run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "REPO bucket binding is missing") {
		t.Fatalf("the host diagnostic did not reach the error: %v", err)
	}
}

func TestCheckReportsAnEmptyRepository(t *testing.T) {
	host := publishedHost(t)
	host.files = map[string][]byte{}
	server := httptest.NewServer(host.handler())
	defer server.Close()

	if err := newTestChecker(host, server).run(context.Background()); err != nil {
		t.Fatalf("an empty repository must not fail the check: %v", err)
	}
}

func TestCheckReportsASizeThatDrifted(t *testing.T) {
	host := publishedHost(t)
	// The index promises six bytes; the repository serves four.
	host.files["app-release.apk"] = []byte("apk!")
	server := httptest.NewServer(host.handler())
	defer server.Close()

	err := newTestChecker(host, server).run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "remove") && !strings.Contains(err.Error(), "publish again") {
		t.Fatalf("a size mismatch was accepted: %v", err)
	}
}

func TestCheckReportsAnIndexThatDoesNotMatchTheEntry(t *testing.T) {
	host := publishedHost(t)
	host.files[indexV2Name] = []byte(`{"repo":{}}`)
	server := httptest.NewServer(host.handler())
	defer server.Close()

	err := newTestChecker(host, server).run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "half updated") {
		t.Fatalf("an index that contradicts the signed entry was accepted: %v", err)
	}
}

func TestCheckReportsAFileTheRepositoryDoesNotServe(t *testing.T) {
	host := publishedHost(t)
	delete(host.files, "icons/app.png")
	server := httptest.NewServer(host.handler())
	defer server.Close()

	err := newTestChecker(host, server).run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "icons/app.png") {
		t.Fatalf("a missing file was accepted: %v", err)
	}
}

func TestIndexFilesCoversEveryReference(t *testing.T) {
	var index indexV2
	if err := json.Unmarshal([]byte(`{
  "repo": {"icon": {"en-US": {"name": "/icons/icon.png"}}},
  "packages": {"app": {
    "metadata": {
      "icon": {"en-US": {"name": "/icons/app.png"}},
      "screenshots": {"phone": {"en-US": [{"name": "/screenshots/one.png"}, {"name": "/screenshots/two.png"}]}}
    },
    "versions": {"1": {"file": {"name": "/app-release.apk"}}}
  }}
}`), &index); err != nil {
		t.Fatalf("failed to parse the fixture: %v", err)
	}

	got := map[string]bool{}
	for _, file := range indexFiles(&index) {
		got[file.Name] = true
	}
	for _, want := range []string{"/icons/icon.png", "/icons/app.png", "/screenshots/one.png", "/screenshots/two.png", "/app-release.apk"} {
		if !got[want] {
			t.Errorf("indexFiles missed %s", want)
		}
	}
	if len(got) != 5 {
		t.Errorf("indexFiles returned %d files, want 5", len(got))
	}
}
