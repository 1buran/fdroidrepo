package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// testInput is a minimal but complete set of facts the index is built from.
func testInput(t *testing.T) *indexInput {
	t.Helper()
	builder, err := newRepoBuilder(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create the builder: %v", err)
	}
	apk, err := builder.add("app-release.apk", []byte("apk bytes"))
	if err != nil {
		t.Fatalf("failed to add the APK: %v", err)
	}
	icon, err := builder.add("icons/icon.png", []byte("icon bytes"))
	if err != nil {
		t.Fatalf("failed to add the icon: %v", err)
	}
	appIcon, err := builder.add("icons/com.ghost.messenger.png", []byte("app icon"))
	if err != nil {
		t.Fatalf("failed to add the app icon: %v", err)
	}
	shot, err := builder.add("com.ghost.messenger/en-US/phoneScreenshots/1.png", []byte("shot"))
	if err != nil {
		t.Fatalf("failed to add the screenshot: %v", err)
	}
	return &indexInput{
		address:     "https://example.test/repo",
		repo:        &repoConfig{Name: "Example Messenger", Description: "Personal builds", License: "MIT", AuthorName: "Author", SourceCode: "https://example.test/src", IssueTracker: "https://example.test/issues", Categories: []string{"Internet"}, Locale: "en-US"},
		app:         &apkFacts{packageName: "com.ghost.messenger", versionCode: 7, versionName: "1.4", minSdk: 30, targetSdk: 34, permissions: []string{"android.permission.INTERNET"}, nativeCode: []string{"arm64-v8a"}, signer: "abcdef"},
		apk:         apk,
		repoIcon:    icon,
		appIcon:     &appIcon,
		screenshots: []fileV2{shot},
		name:        "Example Messenger",
		summary:     "P2P messenger",
		description: "Long description",
		whatsNew:    "Now with tests",
		added:       1700000000000,
		timestamp:   1800000000000,
	}
}

// TestIndexV1FieldOrder pins the field order the client's streaming parser
// requires: repo, requests, apps, packages.
func TestIndexV1FieldOrder(t *testing.T) {
	index, err := buildIndexV1(testInput(t))
	if err != nil {
		t.Fatalf("failed to build the v1 index: %v", err)
	}
	order := []string{`{"repo":`, `,"requests":`, `,"apps":`, `,"packages":`}
	at := 0
	for _, key := range order {
		next := bytes.Index(index[at:], []byte(key))
		if next < 0 {
			t.Fatalf("the v1 index has no %s after offset %d: %s", key, at, index)
		}
		at += next
	}
}

// TestIndexV1Names checks the paths the v1 index builds for the client: the
// repository icon, the app icon and the APK are resolved by the client itself.
func TestIndexV1Names(t *testing.T) {
	index, err := buildIndexV1(testInput(t))
	if err != nil {
		t.Fatalf("failed to build the v1 index: %v", err)
	}
	var parsed indexV1
	if err := json.Unmarshal(index, &parsed); err != nil {
		t.Fatalf("failed to parse the v1 index: %v", err)
	}
	if parsed.Repo.Icon != "icon.png" {
		t.Errorf("repo icon = %q, want icon.png", parsed.Repo.Icon)
	}
	if parsed.Repo.Address != "https://example.test/repo" {
		t.Errorf("address = %q, want the repository URL", parsed.Repo.Address)
	}
	if len(parsed.Apps) != 1 {
		t.Fatalf("got %d apps, want 1", len(parsed.Apps))
	}
	if parsed.Apps[0].Icon != "com.ghost.messenger.png" {
		t.Errorf("app icon = %q, want the bare file name", parsed.Apps[0].Icon)
	}
	if parsed.Apps[0].SuggestedVersionCode != "7" {
		t.Errorf("suggestedVersionCode = %q, want the version code as a string", parsed.Apps[0].SuggestedVersionCode)
	}
	pkgs := parsed.Packages["com.ghost.messenger"]
	if len(pkgs) != 1 {
		t.Fatalf("got %d packages, want 1", len(pkgs))
	}
	// The v1 index resolves the APK next to itself, so a leading slash would
	// make the client ask for //app-release.apk.
	if pkgs[0].APKName != "app-release.apk" {
		t.Errorf("apkName = %q, want app-release.apk", pkgs[0].APKName)
	}
	if pkgs[0].HashType != "sha256" {
		t.Errorf("hashType = %q, want sha256", pkgs[0].HashType)
	}
	want := sha256.Sum256([]byte("apk bytes"))
	if pkgs[0].Hash != hex.EncodeToString(want[:]) {
		t.Errorf("hash = %q, want the sha256 of the APK", pkgs[0].Hash)
	}
}

// TestIndexV2ReferencedFiles checks that every file the v2 index names exists
// in the repository and carries the right digest and size.
func TestIndexV2ReferencedFiles(t *testing.T) {
	in := testInput(t)
	index, err := buildIndexV2(in)
	if err != nil {
		t.Fatalf("failed to build the v2 index: %v", err)
	}
	var parsed indexV2
	if err := json.Unmarshal(index, &parsed); err != nil {
		t.Fatalf("failed to parse the v2 index: %v", err)
	}
	pkg := parsed.Packages["com.ghost.messenger"]
	version, found := pkg.Versions[in.apk.SHA256]
	if !found {
		t.Fatalf("the version is not keyed by the APK sha256: %v", pkg.Versions)
	}
	if version.File.Name != "/app-release.apk" {
		t.Errorf("file name = %q, want the rooted name", version.File.Name)
	}
	if version.Manifest.VersionCode != 7 || version.Manifest.VersionName != "1.4" {
		t.Errorf("manifest = %+v, want version 7 and 1.4", version.Manifest)
	}
	if version.Manifest.UsesSdk == nil || version.Manifest.UsesSdk.MinSdkVersion != 30 {
		t.Errorf("usesSdk = %+v, want min 30", version.Manifest.UsesSdk)
	}
	if pkg.Metadata.Icon["en-US"].Name != "/icons/com.ghost.messenger.png" {
		t.Errorf("metadata icon = %+v", pkg.Metadata.Icon)
	}
	if pkg.Metadata.Screenshots == nil || len(pkg.Metadata.Screenshots.Phone["en-US"]) != 1 {
		t.Errorf("screenshots = %+v", pkg.Metadata.Screenshots)
	}
	if pkg.Metadata.Added != 1700000000000 {
		t.Errorf("added = %d, want the first publish timestamp", pkg.Metadata.Added)
	}
	if pkg.Metadata.PreferredSigner != "abcdef" {
		t.Errorf("preferredSigner = %q", pkg.Metadata.PreferredSigner)
	}
	for _, category := range pkg.Metadata.Categories {
		if _, found := parsed.Repo.Categories[category]; !found {
			t.Errorf("category %q is used by the app but not defined in the repo", category)
		}
	}
}

// TestIndexV2OmitsUnknownSdk covers the case aapt2 reports no minSdk: the
// client reads usesSdk as a pair, so a half-filled one must not be written.
func TestIndexV2OmitsUnknownSdk(t *testing.T) {
	in := testInput(t)
	in.app.minSdk = 0
	index, err := buildIndexV2(in)
	if err != nil {
		t.Fatalf("failed to build the v2 index: %v", err)
	}
	var parsed indexV2
	if err := json.Unmarshal(index, &parsed); err != nil {
		t.Fatalf("failed to parse the v2 index: %v", err)
	}
	for _, version := range parsed.Packages["com.ghost.messenger"].Versions {
		if version.Manifest.UsesSdk != nil {
			t.Errorf("usesSdk = %+v, want it omitted", version.Manifest.UsesSdk)
		}
	}
}

// TestEntryPointsAtTheIndex checks the contract the client verifies first: the
// signed entry names the index file with its digest and size.
func TestEntryPointsAtTheIndex(t *testing.T) {
	in := testInput(t)
	builder, err := newRepoBuilder(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create the builder: %v", err)
	}
	index, err := buildIndexV2(in)
	if err != nil {
		t.Fatalf("failed to build the v2 index: %v", err)
	}
	indexFile, err := builder.add(indexV2Name, index)
	if err != nil {
		t.Fatalf("failed to write the index: %v", err)
	}
	entryJSON, err := buildEntry(indexFile, 1, 1800000000000)
	if err != nil {
		t.Fatalf("failed to build the entry: %v", err)
	}
	var parsed entry
	if err := json.Unmarshal(entryJSON, &parsed); err != nil {
		t.Fatalf("failed to parse the entry: %v", err)
	}
	if parsed.Index.Name != "/index-v2.json" {
		t.Errorf("entry index name = %q", parsed.Index.Name)
	}
	if parsed.Index.Size != int64(len(index)) {
		t.Errorf("entry index size = %d, want %d", parsed.Index.Size, len(index))
	}
	sum := sha256.Sum256(index)
	if parsed.Index.SHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("entry index sha256 = %q, want the digest of the file", parsed.Index.SHA256)
	}
	if parsed.Diffs == nil {
		t.Error("diffs must be encoded as an empty object, not null")
	}
	if parsed.Version != indexVersion {
		t.Errorf("entry version = %d, want %d", parsed.Version, indexVersion)
	}
}

// TestRepoBuilderRejectsEscapes keeps a repository name from writing outside
// the output directory.
func TestRepoBuilderRejectsEscapes(t *testing.T) {
	builder, err := newRepoBuilder(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create the builder: %v", err)
	}
	for _, name := range []string{"../escape.json", "/absolute.json", "a/../../escape.json", "."} {
		if _, err := builder.add(name, []byte("x")); err == nil {
			t.Errorf("add(%q) succeeded, want an error", name)
		}
	}
}

// TestReadProperties covers the file format both the keystore properties and
// the publish environment file use.
func TestReadProperties(t *testing.T) {
	path := filepath.Join(t.TempDir(), "publish.env")
	content := "# a comment\n\nREPO_URL = https://example.test/repo \nBASIC_PASS='quoted secret'\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write the file: %v", err)
	}
	values, err := readProperties(path)
	if err != nil {
		t.Fatalf("failed to read the properties: %v", err)
	}
	if values["REPO_URL"] != "https://example.test/repo" {
		t.Errorf("REPO_URL = %q, want it trimmed", values["REPO_URL"])
	}
	if values["BASIC_PASS"] != "quoted secret" {
		t.Errorf("BASIC_PASS = %q, want the quotes stripped", values["BASIC_PASS"])
	}
}

// TestReadPublishRequiresAnAddress keeps a wrong address out of the index: it
// is carried by every release and the client would never find the repository.
func TestReadPublishRequiresAnAddress(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"empty.env":   "BASIC_USER=ghost\n",
		"noturl.env":  "REPO_URL=example.test/repo\n",
		"broken.env":  "REPO_URL\n",
		"without.env": "REPO_URL=https://example.test/repo\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("failed to write %s: %v", name, err)
		}
		cfg, err := readPublish(path)
		if name == "without.env" {
			if err != nil {
				t.Errorf("readPublish(%s) failed: %v", name, err)
			} else if err := cfg.validate(); err == nil {
				t.Errorf("validate(%s) succeeded without credentials", name)
			}
			continue
		}
		if err == nil {
			t.Errorf("readPublish(%s) succeeded, want an error", name)
		}
	}
}

// TestWriteSignedJar signs a real jar with a throwaway key and verifies it, so
// the one step the client is strict about is covered end to end.
func TestWriteSignedJar(t *testing.T) {
	for _, tool := range []string{"keytool", "jarsigner"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	dir := t.TempDir()
	keystore := filepath.Join(dir, "test.keystore")
	ctx := t.Context()
	_, err := runCommand(ctx, "keytool", "-genkeypair",
		"-keystore", keystore, "-storetype", "PKCS12",
		"-storepass", "secret", "-keypass", "secret",
		"-alias", "fdroid", "-keyalg", "RSA", "-keysize", "2048",
		"-validity", "1", "-dname", "CN=Test Index")
	if err != nil {
		t.Fatalf("failed to generate the key: %v", err)
	}
	ks := &keystoreConfig{storeFile: keystore, storePass: "secret", keyPass: "secret", indexAlias: "fdroid"}
	path := filepath.Join(dir, "entry.jar")
	if err := writeSignedJar(ctx, path, entryName, []byte(`{"timestamp":1}`), ks, ks.indexAlias); err != nil {
		t.Fatalf("failed to sign the jar: %v", err)
	}
	out, err := runCommand(ctx, "jarsigner", "-verify", "-verbose:summary", path)
	if err != nil {
		t.Fatalf("jarsigner rejected the jar: %v: %s", err, out)
	}
	names := jarEntryNames(t, path)
	for _, want := range []string{entryName, "META-INF/MANIFEST.MF"} {
		if !slices.Contains(names, want) {
			t.Errorf("the jar has no %s: %v", want, names)
		}
	}
}

// TestWriteSignedJarRejectsOldDigests keeps SHA-1 and MD5 out of the manifest:
// the client refuses an index that carries them.
func TestWriteSignedJarRejectsOldDigests(t *testing.T) {
	for _, tool := range []string{"keytool", "jarsigner"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	dir := t.TempDir()
	keystore := filepath.Join(dir, "test.keystore")
	ctx := context.Background()
	if _, err := runCommand(ctx, "keytool", "-genkeypair",
		"-keystore", keystore, "-storetype", "PKCS12",
		"-storepass", "secret", "-keypass", "secret",
		"-alias", "fdroid", "-keyalg", "RSA", "-keysize", "2048",
		"-validity", "1", "-dname", "CN=Test Index"); err != nil {
		t.Fatalf("failed to generate the key: %v", err)
	}
	ks := &keystoreConfig{storeFile: keystore, storePass: "secret", keyPass: "secret", indexAlias: "fdroid"}
	path := filepath.Join(dir, "index-v1.jar")
	if err := writeSignedJar(ctx, path, indexV1Name, []byte("{}"), ks, ks.indexAlias); err != nil {
		t.Fatalf("failed to sign the jar: %v", err)
	}
	manifest := jarEntry(t, path, "META-INF/MANIFEST.MF")
	for _, forbidden := range []string{"SHA1-Digest", "MD5-Digest", "SHA-1-Digest"} {
		if bytes.Contains(manifest, []byte(forbidden)) {
			t.Errorf("the manifest carries %s: %s", forbidden, manifest)
		}
	}
	if !bytes.Contains(manifest, []byte("SHA-256-Digest")) {
		t.Errorf("the manifest carries no SHA-256 digest: %s", manifest)
	}
}

// jarEntryNames lists the entries of a jar.
func jarEntryNames(t *testing.T, path string) []string {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("failed to open %s: %v", path, err)
	}
	defer func() { _ = reader.Close() }()
	names := make([]string, 0, len(reader.File))
	for _, file := range reader.File {
		names = append(names, file.Name)
	}
	return names
}

// jarEntry returns the content of one jar entry.
func jarEntry(t *testing.T, path, name string) []byte {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("failed to open %s: %v", path, err)
	}
	defer func() { _ = reader.Close() }()
	for _, file := range reader.File {
		if file.Name != name {
			continue
		}
		content, err := file.Open()
		if err != nil {
			t.Fatalf("failed to open %s: %v", name, err)
		}
		defer func() { _ = content.Close() }()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(content); err != nil {
			t.Fatalf("failed to read %s: %v", name, err)
		}
		return buf.Bytes()
	}
	t.Fatalf("the jar has no %s", name)
	return nil
}
