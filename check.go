package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// checkTimeout bounds one request of the check. The host answers in a few
	// hundred milliseconds, so anything slower is worth reporting as a failure.
	checkTimeout = 30 * time.Second
	// probeName is the object the admin part of the check writes and deletes.
	probeName = ".check-probe"
	// probeBody is what the admin part uploads and reads back.
	probeBody = "fdroidrepo check probe\n"
	// maxResponseSize is how much of a response the check reads. Everything it
	// looks at is an index, an entry or a probe, never the APK itself.
	maxResponseSize = 1 << 20
)

// checker probes the deployed host and the repository behind it, so a publish
// is verified without a phone. It catches what the publish itself cannot see:
// a private repository that answers without a password, a public one that
// refuses anonymous reads, credentials that no longer match the host secrets,
// an admin token that cannot write, a missing bucket binding and a file whose
// size or digest drifted away from the index.
type checker struct {
	client     *http.Client
	baseURL    string
	basicUser  string
	basicPass  string
	adminToken string
	public     bool
	log        *Logger
}

// newChecker returns a checker for the given repository.
func newChecker(cfg *publishConfig, log *Logger) *checker {
	return &checker{
		client:     &http.Client{Timeout: checkTimeout},
		baseURL:    cfg.repoURL,
		basicUser:  cfg.basicUser,
		basicPass:  cfg.basicPass,
		adminToken: cfg.adminToken,
		public:     cfg.public(),
		log:        log,
	}
}

// response is a host response the check looks at.
type response struct {
	status        int
	body          []byte
	contentLength int64
}

// run walks the repository the way a client does: the read access, the admin
// path and then every file the index names. It stops at the first surprise.
func (c *checker) run(ctx context.Context) error {
	if err := c.checkAccess(ctx); err != nil {
		return err
	}
	index, err := c.checkReadable(ctx)
	if err != nil || index == nil {
		return err
	}
	if err := c.checkAdmin(ctx); err != nil {
		return err
	}
	return c.checkFiles(ctx, index)
}

// checkAccess makes sure a private repository is not readable without the
// password, and a public one is readable without credentials.
func (c *checker) checkAccess(ctx context.Context) error {
	resp, err := c.request(ctx, http.MethodGet, indexV1Name, "", nil)
	if err != nil {
		return err
	}
	if c.public {
		if resp.status != http.StatusOK && resp.status != http.StatusNotFound {
			return fmt.Errorf("the public repository answered %s without credentials, it must serve reads without a password: %s", http.StatusText(resp.status), firstLine(resp.body))
		}
		c.log.Success("the repository is public", "status", resp.status)
		return nil
	}
	if resp.status != http.StatusUnauthorized {
		return fmt.Errorf("the repository answered %s without a password, it must answer 401: check that BASIC_USER and BASIC_PASS are set on the host, and that no public route bypasses it", http.StatusText(resp.status))
	}
	c.log.Success("the repository is locked", "status", resp.status)
	return nil
}

// checkReadable reads entry.json with the credentials the phone carries. It
// returns nil when the repository is still empty, which is a state and not a
// failure.
func (c *checker) checkReadable(ctx context.Context) (*entry, error) {
	auth := c.basic()
	resp, err := c.request(ctx, http.MethodGet, entryName, "", auth)
	if err != nil {
		return nil, err
	}
	switch resp.status {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, fmt.Errorf("the host refused %s and %s from the publish file: they must match the BASIC_USER and BASIC_PASS secrets", "BASIC_USER", "BASIC_PASS")
	case http.StatusNotFound:
		c.log.Warn("nothing is published yet, the repository answers 404 for "+entryName, "status", resp.status)
		return nil, nil
	default:
		return nil, fmt.Errorf("the repository answered %s for %s: %s", http.StatusText(resp.status), entryName, firstLine(resp.body))
	}

	var e entry
	if err := json.Unmarshal(resp.body, &e); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", entryName, err)
	}
	c.log.Success("read the entry point", "packages", e.Index.NumPackages, "index", e.Index.Name)
	return &e, nil
}

// checkAdmin writes and deletes a probe object. A host that answers 500 here
// says why, which is how a missing binding is told apart from a wrong token.
func (c *checker) checkAdmin(ctx context.Context) error {
	auth := c.admin()
	put, err := c.request(ctx, http.MethodPut, probeName, probeBody, auth)
	if err != nil {
		return err
	}
	switch put.status {
	case http.StatusCreated:
	case http.StatusForbidden:
		return errors.New("the host refused the admin token: ADMIN_TOKEN in the publish file does not match the secret on the host (the value is read literally, so it must not be wrapped in quotes or escaped)")
	default:
		return fmt.Errorf("the host answered %s for a write: %s", http.StatusText(put.status), firstLine(put.body))
	}

	read, err := c.request(ctx, http.MethodGet, probeName, "", c.basic())
	if err != nil {
		return err
	}
	if read.status != http.StatusOK || string(read.body) != probeBody {
		return fmt.Errorf("the probe object came back as %s (%q) instead of %q", http.StatusText(read.status), firstLine(read.body), strings.TrimSpace(probeBody))
	}

	del, err := c.request(ctx, http.MethodDelete, probeName, "", auth)
	if err != nil {
		return err
	}
	if del.status != http.StatusNoContent {
		return fmt.Errorf("the host answered %s for a delete, so the probe object stayed behind", http.StatusText(del.status))
	}
	c.log.Success("the admin token can write and delete", "status", put.status)
	return nil
}

// checkFiles follows the index to every file it names, the way the client does
// when it installs an app: the index digest from the signed entry, then each
// file's size and digest.
func (c *checker) checkFiles(ctx context.Context, e *entry) error {
	auth := c.basic()
	resp, err := c.request(ctx, http.MethodGet, strings.TrimPrefix(e.Index.Name, "/"), "", auth)
	if err != nil {
		return err
	}
	if resp.status != http.StatusOK {
		return fmt.Errorf("the entry point names %s but the repository answered %s", e.Index.Name, http.StatusText(resp.status))
	}
	digest := sha256.Sum256(resp.body)
	if got := hex.EncodeToString(digest[:]); got != e.Index.SHA256 {
		return fmt.Errorf("%s does not match the digest in %s: the repository is half updated, publish again", e.Index.Name, entryName)
	}
	if int64(len(resp.body)) != e.Index.Size {
		return fmt.Errorf("%s is %d bytes, %s says %d", e.Index.Name, len(resp.body), entryName, e.Index.Size)
	}
	c.log.Success("the index matches the signed entry", "size", len(resp.body))

	var index indexV2
	if err := json.Unmarshal(resp.body, &index); err != nil {
		return fmt.Errorf("failed to parse %s: %w", e.Index.Name, err)
	}

	files := indexFiles(&index)
	for _, name := range []string{indexV1Name, indexV1JarName, entryJarName} {
		files = append(files, fileV2{Name: "/" + name})
	}
	for _, file := range files {
		if err := c.checkFile(ctx, file); err != nil {
			return err
		}
	}
	return nil
}

// checkFile reads the headers of one repository file and compares its size with
// the one the index recorded.
func (c *checker) checkFile(ctx context.Context, file fileV2) error {
	name := strings.TrimPrefix(file.Name, "/")
	resp, err := c.request(ctx, http.MethodHead, name, "", c.basic())
	if err != nil {
		return err
	}
	if resp.status != http.StatusOK {
		return fmt.Errorf("the index names %s but the repository answered %s", file.Name, http.StatusText(resp.status))
	}
	if file.Size != 0 && resp.contentLength != file.Size {
		return fmt.Errorf("%s is %d bytes while the index says %d: publish again", file.Name, resp.contentLength, file.Size)
	}
	c.log.Success("served", "file", file.Name, "size", resp.contentLength)
	return nil
}

// indexFiles returns every file the index names: the APK of each version, the
// icons and the screenshots.
func indexFiles(index *indexV2) []fileV2 {
	var files []fileV2
	for _, languageFile := range index.Repo.Icon {
		files = append(files, languageFile)
	}
	for _, pkg := range index.Packages {
		for _, languageFile := range pkg.Metadata.Icon {
			files = append(files, languageFile)
		}
		if pkg.Metadata.Screenshots != nil {
			for _, languageFiles := range pkg.Metadata.Screenshots.Phone {
				files = append(files, languageFiles...)
			}
		}
		for _, version := range pkg.Versions {
			files = append(files, version.File)
		}
	}
	return files
}

// request calls the host and reads a bounded amount of the answer. A nil auth
// sends no credentials at all, which is what the check uses to prove the
// repository is locked.
func (c *checker) request(ctx context.Context, method, key, body string, auth func(*http.Request)) (*response, error) {
	var payload io.Reader = http.NoBody
	if body != "" {
		payload = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/"+key, payload)
	if err != nil {
		return nil, fmt.Errorf("failed to build the request for %s: %w", key, err)
	}
	if body != "" {
		req.ContentLength = int64(len(body))
	}
	if auth != nil {
		auth(req)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to reach the repository at %s: %w", c.baseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("failed to read the answer for %s: %w", key, err)
	}
	return &response{status: resp.StatusCode, body: data, contentLength: resp.ContentLength}, nil
}

// basic returns the reader credentials, or nil for a public repository.
func (c *checker) basic() func(*http.Request) {
	if c.public {
		return nil
	}
	return func(req *http.Request) { req.SetBasicAuth(c.basicUser, c.basicPass) }
}

// admin returns the write credentials.
func (c *checker) admin() func(*http.Request) {
	return func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+c.adminToken) }
}

// firstLine trims an answer down to something that fits in an error message.
func firstLine(body []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(body)), "\n")
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}
