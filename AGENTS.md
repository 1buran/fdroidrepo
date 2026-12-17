# AGENTS.md

Instructions for AI agents working in this repository.

## Agent-Specific Instructions

- After changes to logic, public API or behaviour, add a note to
  `~/worklogs/fdroidrepo.txt` (the maintainer's local notes, outside the repo)
  describing what changed and why. Write new entries at the beginning of the
  file (newest first) using the `@date`, `@title` and `@pt` markers.
- Update `CHANGELOG.md` under `[Unreleased]` in the same change set for every
  notable change; do not defer changelog assembly to release time.

## Language policy

- All project files: code, comments, README, and this file: English only.

## Why this project exists

The command started as `ghost/cmd/fdroidrepo` inside the Go module of
[Ghost Messenger](https://github.com/1buran/ghost-messenger), the Android
messenger it was written for. It published that app's private F-Droid
repository: the repository index, the two signed jars, the upload and the
checks around them.

It was extracted for two reasons:

1. **It is infrastructure, not the app.** Nothing in it knows about libp2p,
   BadgerDB or the messenger protocol; it knows the F-Droid client's rules and
   the Android Gradle layout. Keeping it inside the app's module meant it
   depended on the app's logger, and it had to be versioned with the app's tags.
2. **It is useful to anyone**, so it is a standalone, public, dependency-free
   command: point it at an Android project and it publishes a private or public
   F-Droid repository for it.

The reference consumer is still Ghost Messenger: that repository does not carry
the publisher any more, it installs this command with `go install` and runs it
as a third-party tool (see "How it is used" below).

## What it does

Reads the signed release APK and, from the APK itself, `versionCode`,
`versionName`, the package name, the minimum and target SDK, the permissions,
the native code and the signing certificate — so the index cannot drift away
from what was actually built. Around it the command writes `index-v1.json`,
`index-v2.json`, `entry.json`, `entry.jar` and `index-v1.jar`, signs the two
jars with the index key, uploads everything (assets first, `entry.jar` last) and
verifies what the host stored.

Everything else comes from the listing (`fastlane/metadata/android/<locale>`)
and from the repository description file (`fdroid/repo.json`).

## The files

| File         | Job                                                                                |
| ------------ | ---------------------------------------------------------------------------------- |
| `main.go`    | The flags, the order of a run, the APK lookup and the build command.               |
| `config.go`  | The repository description, the keystore properties and the publish secrets.       |
| `apk.go`     | `aapt2` and `apksigner` around the APK; the facts the index needs.                 |
| `index.go`   | `index-v1.json` and `index-v2.json`, whose field order the client requires.        |
| `jar.go`     | The signed jars: `jarsigner`, `SHA256withRSA`, `-digestalg SHA-256`.               |
| `builder.go` | The repository directory: one file copied in, its size and hash kept.              |
| `build.go`   | One publishing run: the listing, the icons, the index, the jars, in publish order. |
| `publish.go` | HTTP PUT with the admin token, then a HEAD check of the stored size.               |
| `check.go`   | The phone-free verification of a deployed repository.                              |
| `serve.go`   | The local pre-flight server with the same read access as the host.                 |
| `qr.go`      | The two QR codes that add the repository to a phone.                               |
| `listing.go` | The fastlane listing of one release.                                               |
| `log.go`     | The console logger: level, component, ✓/✕, standard error.                         |

## Design principles

- No third-party dependencies. The module carries the standard library only; a
  tool that publishes other people's builds should be buildable from a Go
  toolchain alone.
- No `fdroidserver`, no Python, no shell wrapper around the work: the index is
  small enough to write ourselves, and every external tool it does need
  (`aapt2`, `apksigner`, `jarsigner`) belongs to a build environment the user
  already has.
- Nothing that belongs to one project: no application id, no path of one
  particular layout, no build system hardcoded. Project-specific input arrives
  through flags (`-root`, `-config`, `-apk`, `-build-cmd`, `-keystore`,
  `-listing`, `-env`) or through the repository description file.
- KISS: one flat `package main`, no layers added for their own sake.
- Errors: lowercase, no trailing punctuation, `failed to X: %w` when a cause is
  wrapped, and the message says what the caller can do about it.
- Log through the tool's own logger (`log.go`): `Success` for a step that
  reached its goal, `Fail` for an operation that did not, `Warn` for an abnormal
  situation the command handled. Do not call `slog.SetDefault`; the rule is
  enforced by `forbidigo`.
- Everything goes to standard error except the QR codes: a drawing is not a log
  line, and a level prefix would break the quiet zone around it.
- Secrets stay outside both the project and this repository: the keystore in
  `~/.config/<app>/`, the publishing credentials in the file `-env` points at.

## Commands

```sh
go build ./...
go test ./...
golangci-lint run --fix                     # .golangci.yml, must report 0 issues before commit
```

`gofmt` and `go vet` are covered by golangci-lint; run them directly only for
spot checks. CI runs the same lint and the tests on pushes and pull requests via
CircleCI (`.circleci/config.yml`).

## How it is used

Ghost Messenger installs this command as a third-party tool and keeps the
version it was tested with:

```sh
go install github.com/1buran/fdroidrepo@v0.1.0
```

and then runs the installed binary from its `xc` tasks, for example:

```sh
fdroidrepo -root . \
    -build-cmd "./gradlew --quiet assembleRelease" -build-dir android \
    -env ~/.config/ghost-messenger/publish.env
```

That repository keeps the Worker, the listing, the repository description and
the icon; this one keeps the publisher. When a change here is needed by that
repository, the flow is: merge, tag, and bump the version in its tasks.

## The host it publishes to

The command only needs a host that answers:

| Request                                                        | Answer                                                                 |
| -------------------------------------------------------------- | ---------------------------------------------------------------------- |
| `GET`/`HEAD <repo>/<file>`                                     | `200` and the bytes; `401` without HTTP Basic for a private repository |
| `PUT <repo>/<file>` with `Authorization: Bearer <ADMIN_TOKEN>` | `201` after storing the body                                           |
| `DELETE <repo>/<file>` with the same header                    | `204`                                                                  |

A publish file without `BASIC_USER` and `BASIC_PASS` describes a public
repository: reads are served without credentials, `-check` expects anonymous
reads and `-qr` omits the credentials. The admin token is required either way.

The reference host is a Cloudflare Worker in front of an R2 bucket; it lives in
the Ghost Messenger repository as `fdroid/worker.js` and implements exactly the
contract above. Cloudflare Pages cannot host the APK (25 MiB per file) and
GitHub Pages cannot ask for a password, which is why the bytes go through a
Worker. For a private repository the read lock is the password — the F-Droid
client speaks HTTP Basic and nothing else, and it does not follow redirects, so
`-max-upload` exists to explain the request body limit of such a host before an
upload starts. A public repository relies on the signed index for integrity and
on the admin token for immutability.

## The repository it publishes

- `versionCode` must strictly increase for every publish; the changelog file of
  the listing is named after it, or the client keeps showing the previous notes.
- The icon is 1024×1024 with transparent corners and carries three roles: the
  repository icon, the listing icon of the app and the source of the launcher
  mipmaps of the app.
- The APK has to stay under the host's request body limit. For Ghost Messenger
  that limit is why only `arm64-v8a` is built and why the Go core is bound with
  `-ldflags="-s -w"`: four ABIs with debug information make a 174 MB APK, which
  cannot be published at all.
- A publish is not done until `-check` passes: it walks the repository the way a
  client does and reports a wrong password, a rotated token, a missing bucket
  binding or a half-finished upload by name.

## Rules that came out of the F-Droid client and must not be broken

- **v1 field order.** The client parses `index-v1.json` with a streaming parser
  that requires the order `repo`, `requests`, `apps`, `packages`. The field order
  of the structs in `index.go` is load-bearing.
- **Paths.** In the v1 index `apkName` is a bare file name and both icons resolve
  to `/icons/<name>`; in the v2 index every `name` is rooted
  (`/app-release.apk`). A leading slash in the v1 `apkName` makes the client ask
  for `//app-release.apk`.
- **Signatures.** Both jars are signed with the index alias of the keystore. The
  client wants exactly one code signer with exactly one certificate and refuses
  `MD5-Digest` and `SHA1-Digest` attributes, which is why the command signs with
  `SHA256withRSA` and `-digestalg SHA-256`. Signature files named
  `META-INF/FDROID.SF`/`.RSA` are what the client expects to find, because
  fdroidserver writes the alias in upper case and `jarsigner` does the same.
- **Publish order.** `entry.jar` is the commit point: assets and the index go up
  first, `entry.jar` last, so a client never reads an index that points at a file
  that is not uploaded yet.
- **Add a rule to `-check` when a publish breaks in a way the check should have
  caught.** The check is the phone-free verification.

## Where each field lives

Both indexes are written from the same listing and the same APK, but they split
the facts differently. When a check comes back empty, look here before
suspecting the publish: the release notes are not stored next to the version.

`index-v1.json`

- `apps[...]` — one record per app: `name`, `summary`, `description`, `license`,
  `categories`, `authorName`, `sourceCode`, `issueTracker`, `icon`,
  `suggestedVersionCode`/`suggestedVersionName`, and `localized`, which carries
  `name`, `summary`, `description` and **`whatsNew`** per locale.
- `packages[...]` — one record per published version: `versionCode`,
  `versionName`, `apkName` (bare, no leading slash), `hash`/`hashType`, `size`,
  `minSdkVersion`, `targetSdkVersion`, `nativecode`, `signer`,
  `uses-permission`.

`index-v2.json`

- `packages[...].metadata` — the same app facts with the text fields as maps
  keyed by locale (`"name": {"en-US": "Ghost Messenger"}`), plus
  `preferredSigner`.
- `packages[...].versions[...]` — one record per published version, keyed by the
  **sha256 of the APK**, not by the version number: `file` (rooted `name`,
  `sha256`, `size`), `manifest` (`versionCode`, `versionName`, `usesSdk`,
  `signer`, `usesPermission`, `nativecode`) and **`whatsNew`** per locale.

So the version of the newest build is `packages[...][0].versionCode` in v1 and
`versions[...].manifest.versionCode` in v2, while its release notes are
`apps[0].localized["en-US"].whatsNew` in v1 and `versions[...].whatsNew.en-US` in
v2. Looking for `whatsNew` inside a v1 `packages` record returns nothing, and
that looks exactly like a publish that dropped the changelog.

## How a refactor is verified

The command was extracted from the app's module without changing what it
produces, and that is the way to check such a change: run the old and the new
version over the same project with `-no-publish`, then compare. The indexes have
to be identical apart from `lastUpdated`/`added`, the copies of the APK and the
icons byte for byte, and `entry.jar` has to keep `META-INF/FDROID.SF`,
`META-INF/FDROID.RSA` and the `SHA-256-Digest` attribute in its manifest.

```sh
fdroidrepo -root <project> -no-publish -out /tmp/repo-new
jq -S 'walk(if type=="object" then del(.lastUpdated,.added) else . end)' /tmp/repo-new/index-v1.json
```

## Out of scope (so far)

- `fdroidserver` compatibility: no `config.yml`, no `metadata/<app>.yml`, no
  archive policy. The input files are this command's own.
- A Maven artifact: consumers build the command with `go install` or download a
  release binary instead.
- Hosts other than the reference Worker: any host that follows the HTTP contract
  works, and a second backend would be a small, self-contained addition.

## Commit & Pull Request Guidelines

- Never commit or push without explicit approval from the user. Prepare the
  changes, show what was done, and wait for the user's go-ahead.
- Before committing Go changes, run `golangci-lint run --fix` and make sure it
  reports 0 issues.
- Commit messages follow [Conventional
  Commits](https://www.conventionalcommits.org/en/v1.0.0/#specification):
  `type: description`, lowercase and imperative.
- Keep the commit subject within 50 characters.
- Wrap the commit body at 72 characters: hard-wrap every line at a word
  boundary, so no body line is longer than 72 characters.

## Changelog & Releases

- `CHANGELOG.md` follows [Keep a
  Changelog](https://keepachangelog.com/en/1.1.0/) and the project follows
  [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
- Keep the `[Unreleased]` section at the top and add entries there as part of
  the change set. Categories, in this order: `Backward Incompatible Changes`,
  `Added`, `Changed`, `Deprecated`, `Removed`, `Fixed`, `Security`.
- Release by moving the `[Unreleased]` entries under a new
  `## [vX.Y.Z] - YYYY-MM-DD` heading, leaving `[Unreleased]` in place and
  tagging `main` with a lightweight tag: `git tag vX.Y.Z`. The module lives at
  the root of the repository, so the plain tag is what the module proxy
  resolves; there is no path-prefixed tag to add. Consumers pin the tag, so an
  already published one is never moved: a fix needs a new patch version.
