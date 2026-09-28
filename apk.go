package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// apkFacts is everything the index needs to know about the APK. It is read
// from the APK itself, so versionCode and versionName live in one place
// (android/app/build.gradle) and cannot drift away from the index.
type apkFacts struct {
	packageName string
	versionCode int64
	versionName string
	minSdk      int
	targetSdk   int
	permissions []string
	nativeCode  []string
	// signer is the sha256 of the signing certificate, empty when it could not
	// be read. The client only uses it to notice a signature change.
	signer string
}

var (
	packageRE     = regexp.MustCompile(`^package: name='([^']+)' versionCode='([^']+)'(?: versionName='([^']*)')?`)
	permissionRE  = regexp.MustCompile(`^uses-permission: name='([^']+)'`)
	nativeCodeRE  = regexp.MustCompile(`^native-code: (.+)$`)
	sdkVersionRE  = regexp.MustCompile(`'([0-9]+)'`)
	certSHA256RE  = regexp.MustCompile(`certificate SHA-256 digest: ([0-9a-fA-F]+)`)
	buildToolsVer = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)$`)
)

// androidTools are the SDK build-tools the command runs: aapt2 reads the facts
// out of the APK and apksigner reads its signing certificate.
type androidTools struct {
	aapt2     string
	apksigner string
}

// readAPK runs aapt2 and apksigner over the APK and collects its facts.
func readAPK(ctx context.Context, tools *androidTools, path string) (*apkFacts, error) {
	badging, err := runCommand(ctx, tools.aapt2, "dump", "badging", path)
	if err != nil {
		return nil, err
	}
	facts := &apkFacts{}
	for line := range strings.Lines(badging) {
		line = strings.TrimSpace(line)
		switch {
		case packageRE.MatchString(line):
			match := packageRE.FindStringSubmatch(line)
			facts.packageName = match[1]
			facts.versionName = match[3]
			code, parseErr := strconv.ParseInt(match[2], 10, 64)
			if parseErr != nil {
				return nil, fmt.Errorf("failed to parse the versionCode %q: %w", match[2], parseErr)
			}
			facts.versionCode = code
		// aapt2 prints minSdkVersion for the minimum and targetSdkVersion for
		// the target; older versions printed a bare sdkVersion.
		case strings.HasPrefix(line, "minSdkVersion:"), strings.HasPrefix(line, "sdkVersion:"):
			facts.minSdk = parseSdk(line)
		case strings.HasPrefix(line, "targetSdkVersion:"):
			facts.targetSdk = parseSdk(line)
		case strings.HasPrefix(line, "uses-permission: name='"):
			facts.permissions = append(facts.permissions, permissionRE.FindStringSubmatch(line)[1])
		case nativeCodeRE.MatchString(line):
			facts.nativeCode = parseQuoted(nativeCodeRE.FindStringSubmatch(line)[1])
		}
	}
	if facts.packageName == "" {
		return nil, fmt.Errorf("failed to read %s: aapt2 reported no package name", path)
	}
	// A missing apksigner must not fail the publish: the certificate is only a
	// hint for the client, while the APK carries its own signature.
	if signer, signErr := readSigner(ctx, tools, path); signErr == nil {
		facts.signer = signer
	}
	return facts, nil
}

// readSigner returns the sha256 of the APK signing certificate.
func readSigner(ctx context.Context, tools *androidTools, path string) (string, error) {
	out, err := runCommand(ctx, tools.apksigner, "verify", "--print-certs", path)
	if err != nil {
		return "", err
	}
	match := certSHA256RE.FindStringSubmatch(out)
	if match == nil {
		return "", fmt.Errorf("failed to read the signing certificate of %s", path)
	}
	return strings.ToLower(match[1]), nil
}

// parseQuoted turns aapt2's space separated 'quoted' list into strings.
func parseQuoted(line string) []string {
	var values []string
	for field := range strings.FieldsSeq(line) {
		values = append(values, strings.Trim(field, `'`))
	}
	return values
}

// parseSdk reads the number out of aapt2's sdkVersion:'30' style line.
func parseSdk(line string) int {
	match := sdkVersionRE.FindStringSubmatch(line)
	if match == nil {
		return 0
	}
	value, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return value
}

// findAndroidTools locates aapt2 and apksigner in the newest build-tools of the
// SDK the project already builds with.
func findAndroidTools() (*androidTools, error) {
	sdk := os.Getenv("ANDROID_HOME")
	if sdk == "" {
		sdk = os.Getenv("ANDROID_SDK_ROOT")
	}
	if sdk == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to locate the Android SDK: %w", err)
		}
		sdk = filepath.Join(home, "Android", "Sdk")
	}
	versions, err := filepath.Glob(filepath.Join(sdk, "build-tools", "*"))
	if err != nil {
		return nil, fmt.Errorf("failed to list the build-tools of %s: %w", sdk, err)
	}
	slices.SortFunc(versions, compareBuildTools)
	for _, dir := range slices.Backward(versions) {
		tools := &androidTools{
			aapt2:     filepath.Join(dir, "aapt2"),
			apksigner: filepath.Join(dir, "apksigner"),
		}
		if isExecutable(tools.aapt2) && isExecutable(tools.apksigner) {
			return tools, nil
		}
	}
	return nil, fmt.Errorf("failed to find aapt2 and apksigner in %s", filepath.Join(sdk, "build-tools"))
}

// compareBuildTools orders build-tools versions numerically, so 36.1.0 comes
// after 34.0.0 instead of before it.
func compareBuildTools(a, b string) int {
	left, right := buildToolsVer.FindStringSubmatch(filepath.Base(a)), buildToolsVer.FindStringSubmatch(filepath.Base(b))
	if left == nil || right == nil {
		return strings.Compare(filepath.Base(a), filepath.Base(b))
	}
	for i := range 3 {
		li, _ := strconv.Atoi(left[i+1])
		ri, _ := strconv.Atoi(right[i+1])
		if li != ri {
			return li - ri
		}
	}
	return 0
}

// isExecutable reports whether the path is a regular executable file.
func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// runCommand runs a build tool and returns its standard output.
func runCommand(ctx context.Context, name string, args ...string) (string, error) {
	return runCommandIn(ctx, "", name, args...)
}

// runCommandIn runs a build tool in the given directory; an empty directory
// means the working directory of the command itself.
func runCommandIn(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the tool paths are resolved from the Android SDK and the JDK, the arguments are files of this project
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", fmt.Errorf("failed to run %s: %w: %s", name, err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("failed to run %s: %w", name, err)
	}
	return string(out), nil
}
