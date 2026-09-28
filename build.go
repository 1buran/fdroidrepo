package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"
)

// upload is one repository file to publish: its name inside the repository and
// its size, kept so the stored file can be verified after the upload.
type upload struct {
	name string
	size int64
}

// task is one publishing run: what to build, where to build it and which keys
// to sign it with.
type task struct {
	root       string
	listingDir string
	outDir     string
	apkPath    string
	apkName    string
	address    string
	repo       *repoConfig
	keystore   *keystoreConfig
}

// build writes a complete repository into the output directory and returns its
// files in the order they must be published: the assets first and the signed
// entry last, because entry.jar is the file the client fetches first and it
// must never point at something that is not there yet.
func (t *task) build(ctx context.Context) ([]upload, error) {
	tools, err := findAndroidTools()
	if err != nil {
		return nil, err
	}
	app, err := readAPK(ctx, tools, t.apkPath)
	if err != nil {
		return nil, err
	}
	release, err := readListing(t.listingDir, t.repo.Locale, app.versionCode)
	if err != nil {
		return nil, err
	}
	added, err := t.repo.addedAt()
	if err != nil {
		return nil, err
	}
	builder, err := newRepoBuilder(t.outDir)
	if err != nil {
		return nil, err
	}

	timestamp := time.Now().UnixMilli()
	in := &indexInput{
		address:     t.address,
		repo:        t.repo,
		app:         app,
		name:        firstNonEmpty(release.name, t.repo.Name),
		summary:     firstNonEmpty(release.summary, t.repo.Description),
		description: firstNonEmpty(release.description, t.repo.Description),
		whatsNew:    release.whatsNew,
		added:       added,
		timestamp:   timestamp,
	}

	files := make([]upload, 0, len(release.screenshots)+5)
	apk, err := builder.copy(t.apkName, t.apkPath)
	if err != nil {
		return nil, err
	}
	in.apk = apk
	files = append(files, upload{name: t.apkName, size: apk.Size})

	repoIcon, err := builder.copy(path.Join("icons", "icon.png"), filepath.Join(t.root, t.repo.RepoIcon))
	if err != nil {
		return nil, err
	}
	in.repoIcon = repoIcon
	files = append(files, upload{name: path.Join("icons", "icon.png"), size: repoIcon.Size})

	appIconPath := filepath.Join(t.root, t.repo.AppIcon)
	if _, statErr := os.Stat(appIconPath); statErr == nil {
		appIcon, copyErr := builder.copy(path.Join("icons", app.packageName+".png"), appIconPath)
		if copyErr != nil {
			return nil, copyErr
		}
		in.appIcon = &appIcon
		files = append(files, upload{name: path.Join("icons", app.packageName+".png"), size: appIcon.Size})
	}

	for i, screenshot := range release.screenshots {
		name := path.Join(app.packageName, t.repo.Locale, "phoneScreenshots", fmt.Sprintf("%d.png", i+1))
		shot, copyErr := builder.copy(name, screenshot)
		if copyErr != nil {
			return nil, copyErr
		}
		in.screenshots = append(in.screenshots, shot)
		files = append(files, upload{name: name, size: shot.Size})
	}

	indexV2, err := buildIndexV2(in)
	if err != nil {
		return nil, err
	}
	indexFile, err := builder.add(indexV2Name, indexV2)
	if err != nil {
		return nil, err
	}
	// The repository publishes a single app, so entry.json reports one package.
	// It goes up next to entry.jar: the client reads the signed jar, but the
	// plain file is what makes a broken publish readable by eye.
	entryJSON, err := buildEntry(indexFile, 1, timestamp)
	if err != nil {
		return nil, err
	}
	entryFile, err := builder.add(entryName, entryJSON)
	if err != nil {
		return nil, err
	}
	indexV1, err := buildIndexV1(in)
	if err != nil {
		return nil, err
	}
	indexV1File, err := builder.add(indexV1Name, indexV1)
	if err != nil {
		return nil, err
	}

	// Both jars are signed with the index alias; the client verifies the
	// signature before it trusts anything inside them.
	entryJarPath := filepath.Join(t.outDir, entryJarName)
	if err := writeSignedJar(ctx, entryJarPath, entryName, entryJSON, t.keystore, t.keystore.indexAlias); err != nil {
		return nil, err
	}
	indexV1JarPath := filepath.Join(t.outDir, indexV1JarName)
	if err := writeSignedJar(ctx, indexV1JarPath, indexV1Name, indexV1, t.keystore, t.keystore.indexAlias); err != nil {
		return nil, err
	}
	entryJar, err := statUpload(entryJarName, entryJarPath)
	if err != nil {
		return nil, err
	}
	indexV1Jar, err := statUpload(indexV1JarName, indexV1JarPath)
	if err != nil {
		return nil, err
	}

	files = append(files,
		upload{name: indexV2Name, size: indexFile.Size},
		upload{name: entryName, size: entryFile.Size},
		upload{name: indexV1Name, size: indexV1File.Size},
		indexV1Jar,
		entryJar,
	)
	return files, nil
}

// statUpload describes a file the command wrote directly, without the builder.
func statUpload(name, path string) (upload, error) {
	info, err := os.Stat(path)
	if err != nil {
		return upload{}, fmt.Errorf("failed to stat %s: %w", path, err)
	}
	return upload{name: name, size: info.Size()}, nil
}

// firstNonEmpty returns the first non-empty value, so a missing listing file
// falls back to the repository description.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
