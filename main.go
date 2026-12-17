package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	// logComponent is the name the command prints in the console log column.
	logComponent = "fdroidrepo"
	// defaultIndexAlias signs the repository index.
	defaultIndexAlias = "fdroid"
	// defaultAPKName is the name the APK carries inside the repository. It is
	// stable, so every release replaces the previous file instead of piling up.
	defaultAPKName = "app-release.apk"
	// defaultConfig is the repository description, relative to the root: the
	// repository directory fdroidserver uses.
	defaultConfig = "fdroid/repo.json"
	// defaultListing is the F-Droid fastlane listing, relative to the root.
	defaultListing = "fastlane/metadata/android"
	// keystoreAndroid and keystoreRoot are the two places a Gradle project
	// keeps its signing properties: the android/ module of a multi-module
	// project of this repository's own layout, or the root of a plain one.
	keystoreAndroid = "android/keystore.properties"
	keystoreRoot    = "keystore.properties"
)

func main() {
	os.Exit(run())
}

// flags is the command line of one run.
type flags struct {
	root      string
	config    string
	apk       string
	buildCmd  string
	buildDir  string
	keystore  string
	listing   string
	out       string
	env       string
	serve     string
	maxUpload int64
	check     bool
	qr        bool
	noBuild   bool
	noPublish bool
}

// parseFlags reads the command line. Every input has a default that fits a
// Gradle project, so pointing the command at one needs at most -root.
func parseFlags() (*flags, error) {
	f := &flags{}
	fs := flag.NewFlagSet(logComponent, flag.ContinueOnError)
	fs.StringVar(&f.root, "root", "", "project root: where the APK, the listing and the keystore live (default: the working directory)")
	fs.StringVar(&f.config, "config", "", "repository description file (default: "+defaultConfig+" under the root)")
	fs.StringVar(&f.apk, "apk", "", "signed release APK (default: the release APK found under the root)")
	fs.StringVar(&f.buildCmd, "build-cmd", "", "command that builds the release APK, run with sh -c (default: none, the APK must exist already)")
	fs.StringVar(&f.buildDir, "build-dir", "", "directory the build command runs in (default: the root)")
	fs.StringVar(&f.keystore, "keystore", "", "keystore properties file (default: "+keystoreAndroid+", else "+keystoreRoot+", under the root)")
	fs.StringVar(&f.listing, "listing", "", "listing directory with one subdirectory per locale (default: "+defaultListing+" under the root)")
	fs.StringVar(&f.out, "out", "", "repository output directory (default: ~/.cache/"+logComponent+"/repo)")
	fs.StringVar(&f.env, "env", "", "publish environment file (default: ~/.config/"+logComponent+"/publish.env)")
	fs.StringVar(&f.serve, "serve", "", "after building, serve the repository on this address, for example :8080")
	fs.Int64Var(&f.maxUpload, "max-upload", defaultMaxUpload, "refuse to upload a file bigger than this many bytes, 0 for no limit")
	fs.BoolVar(&f.check, "check", false, "check the published repository through its host and exit")
	fs.BoolVar(&f.qr, "qr", false, "draw the QR codes that add the repository to a phone and exit")
	fs.BoolVar(&f.noBuild, "no-build", false, "do not run the build command")
	fs.BoolVar(&f.noPublish, "no-publish", false, "build the repository locally and stop before the upload")
	if err := fs.Parse(os.Args[1:]); err != nil {
		return nil, err
	}
	return f, nil
}

// run parses the flags, builds the repository and publishes it. It returns the
// process exit code.
func run() int {
	log := New(logComponent)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	f, err := parseFlags()
	if err != nil {
		return 2
	}

	// The repository address lives in the publish file, because the index
	// carries it; the reader credentials are for a private repository only, and
	// the admin token is needed to upload, to check and to write a probe.
	publish, err := readPublish(envOrDefault(f.env, ".config", logComponent, "publish.env"))
	if err != nil {
		log.Fail("failed to publish", "error", err)
		return 1
	}
	// The check and the QR codes talk to the published repository, so they work
	// without the project it was built from.
	if f.check {
		if err := publish.validate(); err != nil {
			log.Fail("failed to check", "error", err)
			return 1
		}
		if err := newChecker(publish, log).run(ctx); err != nil {
			log.Fail("failed to check", "error", err)
			return 1
		}
		log.Success("the repository is installable", "url", publish.repoURL)
		return 0
	}

	root, err := resolveDir(f.root)
	if err != nil {
		log.Fail("failed to publish", "error", err)
		return 1
	}
	keystore, err := readKeystore(f.keystore, root)
	if err != nil {
		log.Fail("failed to publish", "error", err)
		return 1
	}
	if f.qr {
		if err := printQRCodesFor(ctx, publish, keystore, log); err != nil {
			log.Fail("failed to build the QR codes", "error", err)
			return 1
		}
		return 0
	}
	if !f.noPublish || f.serve != "" {
		if err := publish.validate(); err != nil {
			log.Fail("failed to publish", "error", err)
			return 1
		}
	}

	configPath := f.config
	if configPath == "" {
		configPath = filepath.Join(root, defaultConfig)
	}
	repo, err := readRepoConfig(configPath)
	if err != nil {
		log.Fail("failed to publish", "error", err)
		return 1
	}

	if !f.noBuild {
		dir := f.buildDir
		if dir == "" {
			dir = root
		}
		buildDir, err := resolveDir(dir)
		if err != nil {
			log.Fail("failed to publish", "error", err)
			return 1
		}
		if err := runBuild(ctx, buildDir, f.buildCmd, log); err != nil {
			log.Fail("failed to publish", "error", err)
			return 1
		}
	}
	apkPath, err := resolveAPK(f.apk, root, log)
	if err != nil {
		log.Fail("failed to publish", "error", err)
		return 1
	}

	listing := f.listing
	if listing == "" {
		listing = filepath.Join(root, defaultListing)
	}
	task := &task{
		root:       root,
		listingDir: listing,
		outDir:     envOrDefault(f.out, cacheDir(), logComponent, "repo"),
		apkPath:    apkPath,
		apkName:    defaultAPKName,
		address:    publish.repoURL,
		repo:       repo,
		keystore:   keystore,
	}
	files, err := task.build(ctx)
	if err != nil {
		log.Fail("failed to publish", "error", err)
		return 1
	}
	log.Success("built the repository", "dir", task.outDir, "files", len(files))

	if !f.noPublish {
		pub := newPublisher(publish, log, f.maxUpload)
		for _, file := range files {
			if err := pub.put(ctx, file, task.outDir); err != nil {
				log.Fail("failed to publish", "error", err)
				return 1
			}
		}
		for _, file := range files {
			if err := pub.verify(ctx, file); err != nil {
				log.Fail("failed to publish", "error", err)
				return 1
			}
		}
		log.Success("published the repository", "url", publish.repoURL, "files", len(files))
	}

	if f.serve != "" {
		if err := serveRepository(ctx, f.serve, task.outDir, publish, log); err != nil {
			log.Fail("failed to publish", "error", err)
			return 1
		}
	}
	return 0
}

// runBuild runs the release build command of the project. Nothing is built by
// default: the command publishes for whatever project it is pointed at, and
// guessing that project's build system is not its business.
func runBuild(ctx context.Context, dir, command string, log *Logger) error {
	if command == "" {
		return nil
	}
	//nolint:gosec // the command is the caller's own build command
	script := exec.CommandContext(ctx, "sh", "-c", command)
	script.Dir = dir
	script.Stdout = os.Stderr
	script.Stderr = os.Stderr
	if err := script.Run(); err != nil {
		return fmt.Errorf("failed to run %q: %w", command, err)
	}
	log.Success("built the release APK", "command", command)
	return nil
}

// resolveAPK returns the APK to publish: the one the caller named, or the
// release APK of the project, found the way Gradle leaves it.
func resolveAPK(path, root string, log *Logger) (string, error) {
	if path != "" {
		return path, nil
	}
	candidates, err := findReleaseAPKs(root)
	if err != nil {
		return "", err
	}
	switch len(candidates) {
	case 0:
		return "", fmt.Errorf("failed to find a release APK under %s: pass -apk", root)
	case 1:
		log.Success("found the release APK", "apk", candidates[0])
	default:
		log.Warn("more than one release APK found, publishing the first", "apk", candidates[0], "candidates", len(candidates))
	}
	return candidates[0], nil
}

// findReleaseAPKs lists the release APKs of the project under root, skipping
// the directories no Android module lives in. The layout it knows is the one
// the Android Gradle plugin writes: <module>/build/outputs/apk/release/*.apk.
func findReleaseAPKs(root string) ([]string, error) {
	var found []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			name := entry.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".apk") || strings.Contains(filepath.Base(path), "unsigned") {
			return nil
		}
		if strings.HasSuffix(filepath.ToSlash(filepath.Dir(path)), "build/outputs/apk/release") {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to look for a release APK under %s: %w", root, err)
	}
	slices.Sort(found)
	return found, nil
}

// resolveDir returns the absolute path of a directory the flags point at; an
// empty value means the working directory.
func resolveDir(dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("failed to resolve %s: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("failed to read %s: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("failed to read %s: not a directory", abs)
	}
	return abs, nil
}

// envOrDefault returns the flag value when it is set and a path below the home
// directory otherwise. An absolute first part is joined as it is, so a cache
// directory stays where the platform put it instead of moving under the home
// directory.
func envOrDefault(value string, parts ...string) string {
	if value != "" {
		return value
	}
	if len(parts) > 0 && filepath.IsAbs(parts[0]) {
		return filepath.Join(parts...)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(parts...)
	}
	return filepath.Join(append([]string{home}, parts...)...)
}

// cacheDir returns the user cache directory, or the temporary directory when
// the platform has none.
func cacheDir() string {
	if dir, err := os.UserCacheDir(); err == nil {
		return dir
	}
	return os.TempDir()
}
