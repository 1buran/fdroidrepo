package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// uploadTimeout is generous: the APK is tens of megabytes.
const uploadTimeout = 15 * time.Minute

// defaultMaxUpload is the request body limit of the Cloudflare plan the
// reference host runs on: a bigger file is refused there with 413 before it
// reaches the bucket, so the command explains the size budget instead of
// reporting a status code alone. Another host may have another limit, which is
// why the value is a flag.
const defaultMaxUpload = 100 << 20

// publisher uploads the built repository to the host that serves it. The host
// accepts writes only with the admin token, so the credentials the phone
// carries cannot change the repository. The check afterwards reads the way the
// phone does: with the Basic credentials for a private repository, anonymously
// for a public one.
type publisher struct {
	client     *http.Client
	baseURL    string
	adminToken string
	basicUser  string
	basicPass  string
	public     bool
	maxUpload  int64
	log        *Logger
}

// newPublisher returns a publisher for the given repository. A maxUpload of
// zero means the host has no request body limit worth checking.
func newPublisher(cfg *publishConfig, log *Logger, maxUpload int64) *publisher {
	return &publisher{
		client:     &http.Client{Timeout: uploadTimeout},
		baseURL:    cfg.repoURL,
		adminToken: cfg.adminToken,
		basicUser:  cfg.basicUser,
		basicPass:  cfg.basicPass,
		public:     cfg.public(),
		maxUpload:  maxUpload,
		log:        log,
	}
}

// put uploads one repository file.
func (p *publisher) put(ctx context.Context, file upload, dir string) error {
	if p.maxUpload > 0 && file.size > p.maxUpload {
		return fmt.Errorf("failed to upload %s: %d bytes is over the %d byte limit of the host, raise -max-upload or upload that file by other means",
			file.name, file.size, p.maxUpload)
	}
	path := filepath.Join(dir, filepath.FromSlash(file.name))
	source, err := os.Open(path) //nolint:gosec // the path is inside the repository the command just built
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", path, err)
	}
	defer func() { _ = source.Close() }()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, p.baseURL+"/"+file.name, source)
	if err != nil {
		return fmt.Errorf("failed to build the request for %s: %w", file.name, err)
	}
	req.Header.Set("Authorization", "Bearer "+p.adminToken)
	req.ContentLength = file.size

	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to upload %s: %w", file.name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusForbidden {
		// The host answers 403 when ADMIN_TOKEN does not match, which is what a
		// value wrapped in quotes, escaped by a shell or left with a stray
		// character looks like from here.
		return fmt.Errorf("failed to upload %s: the host refused the admin token: check ADMIN_TOKEN in the publish file (the value is read literally, so it must not be wrapped in quotes or escaped)", file.name)
	}
	if resp.StatusCode != http.StatusCreated {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("failed to upload %s: %s: %s", file.name, resp.Status, strings.TrimSpace(string(detail)))
	}
	p.log.Success("uploaded", "file", file.name, "size", file.size)
	return nil
}

// verify checks the stored size, so a truncated upload is noticed before an
// index goes out that points at it. It reads the way the phone will: with the
// Basic credentials for a private repository, anonymously for a public one.
func (p *publisher) verify(ctx context.Context, file upload) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, p.baseURL+"/"+file.name, http.NoBody)
	if err != nil {
		return fmt.Errorf("failed to build the request for %s: %w", file.name, err)
	}
	if !p.public {
		req.SetBasicAuth(p.basicUser, p.basicPass)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to verify %s: %w", file.name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to verify %s: %s", file.name, resp.Status)
	}
	if resp.ContentLength != file.size {
		return fmt.Errorf("failed to verify %s: stored %d bytes, uploaded %d", file.name, resp.ContentLength, file.size)
	}
	return nil
}
