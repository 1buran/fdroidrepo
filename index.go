package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

const (
	// indexVersion is the value fdroidserver writes into both index formats.
	// The client stores it as the version of the repository index.
	indexVersion = 20002
	// newIndexVersion is the same value kept as a number for the v2 entry.
	newIndexVersion = indexVersion
	// indexV1Name is both the file inside index-v1.jar and the file the v1
	// repository publishes next to it.
	indexV1Name = "index-v1.json"
	// indexV2Name is the index entry.json points at.
	indexV2Name = "index-v2.json"
	// entryName is the file inside entry.jar.
	entryName = "entry.json"
	// indexV1JarName is the signed v1 index. The client refuses an unsigned
	// index, so this is the file a v1-only client reads.
	indexV1JarName = "index-v1.jar"
	// entryJarName is the signed v2 entry point, the file a v2 client reads
	// first.
	entryJarName = "entry.jar"
)

// fileV2 is a file the index refers to: the client builds its URL from the
// name and checks the download against the sha256 and the size.
type fileV2 struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// indexV2 is index-v2.json, the format the current F-Droid client prefers.
type indexV2 struct {
	Repo     repoV2               `json:"repo"`
	Packages map[string]packageV2 `json:"packages"`
}

type repoV2 struct {
	Name        map[string]string     `json:"name"`
	Description map[string]string     `json:"description"`
	Icon        map[string]fileV2     `json:"icon"`
	Address     string                `json:"address"`
	Timestamp   int64                 `json:"timestamp"`
	Categories  map[string]categoryV2 `json:"categories,omitempty"`
}

type categoryV2 struct {
	Name        map[string]string `json:"name"`
	Description map[string]string `json:"description,omitempty"`
}

type packageV2 struct {
	Metadata metadataV2                  `json:"metadata"`
	Versions map[string]packageVersionV2 `json:"versions"`
}

type metadataV2 struct {
	Added           int64             `json:"added"`
	LastUpdated     int64             `json:"lastUpdated"`
	Categories      []string          `json:"categories,omitempty"`
	License         string            `json:"license"`
	SourceCode      string            `json:"sourceCode,omitempty"`
	IssueTracker    string            `json:"issueTracker,omitempty"`
	Name            map[string]string `json:"name"`
	Summary         map[string]string `json:"summary"`
	Description     map[string]string `json:"description,omitempty"`
	Icon            map[string]fileV2 `json:"icon,omitempty"`
	Screenshots     *screenshotsV2    `json:"screenshots,omitempty"`
	AuthorName      string            `json:"authorName,omitempty"`
	PreferredSigner string            `json:"preferredSigner,omitempty"`
}

type screenshotsV2 struct {
	Phone map[string][]fileV2 `json:"phone,omitempty"`
}

type packageVersionV2 struct {
	Added    int64             `json:"added"`
	File     fileV2            `json:"file"`
	Manifest manifestV2        `json:"manifest"`
	WhatsNew map[string]string `json:"whatsNew,omitempty"`
}

type manifestV2 struct {
	VersionName    string         `json:"versionName"`
	VersionCode    int64          `json:"versionCode"`
	UsesSdk        *usesSDKV2     `json:"usesSdk,omitempty"`
	Signer         *signerV2      `json:"signer,omitempty"`
	UsesPermission []permissionV2 `json:"usesPermission,omitempty"`
	NativeCode     []string       `json:"nativecode,omitempty"`
}

type usesSDKV2 struct {
	MinSdkVersion    int `json:"minSdkVersion"`
	TargetSdkVersion int `json:"targetSdkVersion"`
}

type signerV2 struct {
	SHA256 []string `json:"sha256"`
}

type permissionV2 struct {
	Name string `json:"name"`
}

// entryFileV2 is a file listed by entry.json.
type entryFileV2 struct {
	Name        string `json:"name"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	NumPackages int    `json:"numPackages"`
}

// entry is entry.json, the signed entry point of the v2 index: it names the
// index file and its digest, so the client accepts the index only when it
// matches what the signed entry says.
type entry struct {
	Timestamp int64                  `json:"timestamp"`
	Version   int                    `json:"version"`
	Index     entryFileV2            `json:"index"`
	Diffs     map[string]entryFileV2 `json:"diffs"`
}

// indexV1 is index-v1.json. The client parses it with a streaming parser that
// requires exactly this field order, so the fields below must not be reordered.
type indexV1 struct {
	Repo     repoV1                 `json:"repo"`
	Requests requestsV1             `json:"requests"`
	Apps     []appV1                `json:"apps"`
	Packages map[string][]packageV1 `json:"packages"`
}

type repoV1 struct {
	Timestamp   int64  `json:"timestamp"`
	Version     int    `json:"version"`
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	Address     string `json:"address"`
	Description string `json:"description"`
}

type requestsV1 struct {
	Install   []string `json:"install"`
	Uninstall []string `json:"uninstall"`
}

type appV1 struct {
	Categories           []string               `json:"categories,omitempty"`
	Summary              string                 `json:"summary,omitempty"`
	Description          string                 `json:"description,omitempty"`
	IssueTracker         string                 `json:"issueTracker,omitempty"`
	SourceCode           string                 `json:"sourceCode,omitempty"`
	Name                 string                 `json:"name,omitempty"`
	AuthorName           string                 `json:"authorName,omitempty"`
	SuggestedVersionName string                 `json:"suggestedVersionName,omitempty"`
	SuggestedVersionCode string                 `json:"suggestedVersionCode,omitempty"`
	License              string                 `json:"license"`
	PackageName          string                 `json:"packageName"`
	Added                int64                  `json:"added"`
	Icon                 string                 `json:"icon,omitempty"`
	LastUpdated          int64                  `json:"lastUpdated"`
	Localized            map[string]localizedV1 `json:"localized,omitempty"`
}

type localizedV1 struct {
	Description      string   `json:"description,omitempty"`
	Name             string   `json:"name,omitempty"`
	Icon             string   `json:"icon,omitempty"`
	WhatsNew         string   `json:"whatsNew,omitempty"`
	PhoneScreenshots []string `json:"phoneScreenshots,omitempty"`
}

type packageV1 struct {
	Added            int64    `json:"added"`
	APKName          string   `json:"apkName"`
	Hash             string   `json:"hash"`
	HashType         string   `json:"hashType"`
	MinSdkVersion    int      `json:"minSdkVersion,omitempty"`
	TargetSdkVersion int      `json:"targetSdkVersion,omitempty"`
	PackageName      string   `json:"packageName"`
	Signer           string   `json:"signer,omitempty"`
	Size             int64    `json:"size"`
	UsesPermission   [][2]any `json:"uses-permission,omitempty"`
	VersionCode      int64    `json:"versionCode"`
	VersionName      string   `json:"versionName"`
	NativeCode       []string `json:"nativecode,omitempty"`
}

// indexInput is everything both index formats are built from: the release, the
// files already written into the repository and the listing texts.
type indexInput struct {
	address     string
	repo        *repoConfig
	app         *apkFacts
	apk         fileV2
	repoIcon    fileV2
	appIcon     *fileV2
	screenshots []fileV2
	name        string
	summary     string
	description string
	whatsNew    string
	added       int64
	timestamp   int64
}

// buildIndexV2 returns the bytes of index-v2.json.
func buildIndexV2(in *indexInput) ([]byte, error) {
	locale := in.repo.Locale
	categories := make(map[string]categoryV2, len(in.repo.Categories))
	for _, id := range in.repo.Categories {
		categories[id] = categoryV2{Name: map[string]string{locale: id}}
	}
	metadata := metadataV2{
		Added:        in.added,
		LastUpdated:  in.timestamp,
		Categories:   in.repo.Categories,
		License:      in.repo.License,
		SourceCode:   in.repo.SourceCode,
		IssueTracker: in.repo.IssueTracker,
		Name:         map[string]string{locale: in.name},
		Summary:      map[string]string{locale: in.summary},
		Description:  map[string]string{locale: in.description},
		AuthorName:   in.repo.AuthorName,
	}
	if in.appIcon != nil {
		metadata.Icon = map[string]fileV2{locale: *in.appIcon}
	}
	if len(in.screenshots) > 0 {
		metadata.Screenshots = &screenshotsV2{Phone: map[string][]fileV2{locale: in.screenshots}}
	}
	if in.app.signer != "" {
		metadata.PreferredSigner = in.app.signer
	}
	version := packageVersionV2{
		Added: in.timestamp,
		File:  in.apk,
		Manifest: manifestV2{
			VersionName: in.app.versionName,
			VersionCode: in.app.versionCode,
		},
	}
	if in.whatsNew != "" {
		version.WhatsNew = map[string]string{locale: in.whatsNew}
	}
	// usesSdk needs both values: the client reads them as a pair.
	if in.app.minSdk > 0 && in.app.targetSdk > 0 {
		version.Manifest.UsesSdk = &usesSDKV2{
			MinSdkVersion:    in.app.minSdk,
			TargetSdkVersion: in.app.targetSdk,
		}
	}
	if in.app.signer != "" {
		version.Manifest.Signer = &signerV2{SHA256: []string{in.app.signer}}
	}
	for _, permission := range in.app.permissions {
		version.Manifest.UsesPermission = append(version.Manifest.UsesPermission, permissionV2{Name: permission})
	}
	version.Manifest.NativeCode = in.app.nativeCode

	index := indexV2{
		Repo: repoV2{
			Name:        map[string]string{locale: in.repo.Name},
			Description: map[string]string{locale: in.repo.Description},
			Icon:        map[string]fileV2{locale: in.repoIcon},
			Address:     in.address,
			Timestamp:   in.timestamp,
			Categories:  categories,
		},
		Packages: map[string]packageV2{
			in.app.packageName: {Metadata: metadata, Versions: map[string]packageVersionV2{in.apk.SHA256: version}},
		},
	}
	return marshal(index)
}

// buildIndexV1 returns the bytes of index-v1.json.
func buildIndexV1(in *indexInput) ([]byte, error) {
	locale := in.repo.Locale
	app := appV1{
		Categories:           in.repo.Categories,
		Summary:              in.summary,
		Description:          in.description,
		IssueTracker:         in.repo.IssueTracker,
		SourceCode:           in.repo.SourceCode,
		Name:                 in.name,
		AuthorName:           in.repo.AuthorName,
		SuggestedVersionName: in.app.versionName,
		SuggestedVersionCode: strconv.FormatInt(in.app.versionCode, 10),
		License:              in.repo.License,
		PackageName:          in.app.packageName,
		Added:                in.added,
		LastUpdated:          in.timestamp,
	}
	if in.appIcon != nil {
		app.Icon = iconBaseName(in.appIcon.Name)
	}
	localized := localizedV1{
		Description: in.description,
		Name:        in.name,
		WhatsNew:    in.whatsNew,
	}
	for _, shot := range in.screenshots {
		localized.PhoneScreenshots = append(localized.PhoneScreenshots, iconBaseName(shot.Name))
	}
	app.Localized = map[string]localizedV1{locale: localized}

	pkg := packageV1{
		Added: in.timestamp,
		// The v1 index resolves the APK next to itself, so it carries the bare
		// file name while the v2 index carries the rooted one.
		APKName:          iconBaseName(in.apk.Name),
		Hash:             in.apk.SHA256,
		HashType:         "sha256",
		MinSdkVersion:    in.app.minSdk,
		TargetSdkVersion: in.app.targetSdk,
		PackageName:      in.app.packageName,
		Signer:           in.app.signer,
		Size:             in.apk.Size,
		VersionCode:      in.app.versionCode,
		VersionName:      in.app.versionName,
		NativeCode:       in.app.nativeCode,
	}
	for _, permission := range in.app.permissions {
		pkg.UsesPermission = append(pkg.UsesPermission, [2]any{permission, nil})
	}

	index := indexV1{
		Repo: repoV1{
			Timestamp:   in.timestamp,
			Version:     indexVersion,
			Name:        in.repo.Name,
			Icon:        iconBaseName(in.repoIcon.Name),
			Address:     in.address,
			Description: in.repo.Description,
		},
		Requests: requestsV1{Install: []string{}, Uninstall: []string{}},
		Apps:     []appV1{app},
		Packages: map[string][]packageV1{in.app.packageName: {pkg}},
	}
	return marshal(index)
}

// buildEntry returns the bytes of entry.json for the given index file.
func buildEntry(index fileV2, packages int, timestamp int64) ([]byte, error) {
	e := entry{
		Timestamp: timestamp,
		Version:   newIndexVersion,
		Index: entryFileV2{
			Name:        index.Name,
			SHA256:      index.SHA256,
			Size:        index.Size,
			NumPackages: packages,
		},
		Diffs: map[string]entryFileV2{},
	}
	return marshal(e)
}

// marshal encodes the index the way fdroidserver does: compact, with the field
// order of the structs above.
func marshal(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the index: %w", err)
	}
	return raw, nil
}

// parseTimestamp parses an RFC3339 timestamp into the milliseconds the index
// uses.
func parseTimestamp(value string) (int64, error) {
	ts, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return 0, fmt.Errorf("failed to parse %q: %w", value, err)
	}
	return ts.UnixMilli(), nil
}
