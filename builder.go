package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// repoBuilder writes the repository files and reports the name, the sha256 and
// the size every index entry carries for them: the digest is computed once,
// while the file is written.
type repoBuilder struct {
	dir string
}

// newRepoBuilder creates the output directory of the repository.
func newRepoBuilder(dir string) (*repoBuilder, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("failed to create %s: %w", dir, err)
	}
	return &repoBuilder{dir: dir}, nil
}

// add writes data as a repository file.
func (b *repoBuilder) add(name string, data []byte) (fileV2, error) {
	dest, err := b.path(name)
	if err != nil {
		return fileV2{}, err
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil { //nolint:gosec // the repository files are published on purpose
		return fileV2{}, fmt.Errorf("failed to write %s: %w", name, err)
	}
	sum := sha256.Sum256(data)
	return newFile(name, hex.EncodeToString(sum[:]), int64(len(data))), nil
}

// copy copies an existing file into the repository, hashing it while it
// streams, so a fifty megabyte APK is read only once.
func (b *repoBuilder) copy(name, src string) (fileV2, error) {
	dest, err := b.path(name)
	if err != nil {
		return fileV2{}, err
	}
	source, err := os.Open(src) //nolint:gosec // the source is an APK or an icon the repository publishes
	if err != nil {
		return fileV2{}, fmt.Errorf("failed to open %s: %w", src, err)
	}
	defer func() { _ = source.Close() }()

	target, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644) //nolint:gosec // the repository is published on purpose
	if err != nil {
		return fileV2{}, fmt.Errorf("failed to create %s: %w", name, err)
	}
	digest := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(target, digest), source)
	closeErr := target.Close()
	if copyErr != nil {
		return fileV2{}, fmt.Errorf("failed to copy %s into %s: %w", src, name, copyErr)
	}
	if closeErr != nil {
		return fileV2{}, fmt.Errorf("failed to write %s: %w", name, closeErr)
	}
	return newFile(name, hex.EncodeToString(digest.Sum(nil)), size), nil
}

// path resolves a repository name and keeps the writes inside the output
// directory.
func (b *repoBuilder) path(name string) (string, error) {
	clean := path.Clean(name)
	if clean != name || clean == "." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return "", fmt.Errorf("failed to use %q as a repository name", name)
	}
	dest := filepath.Join(b.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return "", fmt.Errorf("failed to create %s: %w", filepath.Dir(dest), err)
	}
	return dest, nil
}

// newFile describes a repository file the way both index formats refer to it.
func newFile(name, sum string, size int64) fileV2 {
	return fileV2{Name: "/" + name, SHA256: sum, Size: size}
}

// iconBaseName strips the directory from a repository name. The v1 index
// builds its owns paths from the bare file name.
func iconBaseName(name string) string {
	return path.Base(name)
}
