# fdroidrepo

Build, sign and publish a private or public [F-Droid](https://f-droid.org)
repository for one Android app, from the command line.

The command reads the release APK — `versionCode`, `versionName`, the package
name, the permissions, the native code and the signing certificate all come out
of the APK itself, so the index cannot drift away from the app — and writes
`index-v1.json`, `index-v2.json`, `entry.json` and the two signed jars around
it. Then it uploads them: the assets first, `entry.jar` last, so a client never
reads an index that points at a file that is not there yet.

It is one Go module with no dependencies beyond the standard library, and it is
written against the F-Droid client's rules rather than against one particular
host: the publishing side is plain HTTP, and any web server that follows the
contract below can carry the repository.

## Install

```sh
go install github.com/1buran/fdroidrepo@latest
```

## Requirements

- Go 1.27 to build the command (or a released binary).
- Android SDK build-tools: `aapt2` reads the APK and `apksigner` reads its
  certificate. The newest build-tools of `$ANDROID_HOME` are used.
- A JDK: `jarsigner` signs the index jars.
- `qrencode`, only for the QR codes.

## Tasks

These are tasks of [xc](https://github.com/joerdav/xc) runner.

### build

```sh
go build ./...
```

### test

```sh
go test ./...
```

### lint

```sh
golangci-lint run --fix
```

## Usage

```sh
fdroidrepo -root ~/src/my-app -build-cmd "./gradlew --quiet assembleRelease" -build-dir android
```

Every input has a default that fits a Gradle project, so the command above is
the whole setup when the project keeps its APK in `app/`, its listing in
`fastlane/metadata/android/` and its repository description in
`fdroid/repo.json`.

| Flag            | Meaning                                                                                                                                |
| --------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `-root`         | Project root: where the APK, the listing and the keystore live. Default: the working directory.                                        |
| `-config`       | Repository description file. Default: `fdroid/repo.json` under the root.                                                               |
| `-apk`          | Signed release APK. Default: the release APK found under the root.                                                                     |
| `-build-cmd`    | Command that builds the release APK, run with `sh -c`. Default: none, the APK must exist already.                                      |
| `-build-dir`    | Directory the build command runs in. Default: the root.                                                                                |
| `-keystore`     | Keystore properties file. Default: `android/keystore.properties`, else `keystore.properties`, under the root.                          |
| `-listing`      | Listing directory with one subdirectory per locale. Default: `fastlane/metadata/android` under the root.                               |
| `-out`          | Repository output directory. Default: `~/.cache/fdroidrepo/repo`.                                                                      |
| `-env`          | Publish environment file. Default: `~/.config/fdroidrepo/publish.env`.                                                                 |
| `-max-upload`   | Refuse to upload a file bigger than this many bytes, `0` for no limit. Default: 100 MiB, the request body limit of the reference host. |
| `-no-build`     | Do not run the build command.                                                                                                          |
| `-no-publish`   | Build the repository locally and stop before the upload.                                                                               |
| `-serve <addr>` | After building, serve the repository on this address, for example `:8080`.                                                             |
| `-check`        | Check the published repository through its host and exit.                                                                              |
| `-qr`           | Draw the QR codes that add the repository to a phone and exit.                                                                         |

The APK search looks for `<module>/build/outputs/apk/release/*.apk`, the layout
the Android Gradle plugin writes, and skips `unsigned` files. Pass `-apk` when
the project builds its APK somewhere else.

`-check` and `-qr` need no project at all: they talk to the published
repository, so `fdroidrepo -check -env /path/to/publish.env` works from any
directory, and the QR codes can be drawn on the machine that holds the keystore
but not the sources.

## The repository description

`fdroid/repo.json` carries what the APK and the listing cannot say:

```json
{
  "name": "Ghost Messenger",
  "description": "Personal builds of Ghost Messenger",
  "license": "MIT",
  "authorName": "Andrew Burdyug",
  "sourceCode": "https://github.com/1buran/ghost-messenger",
  "issueTracker": "https://github.com/1buran/ghost-messenger/issues",
  "categories": ["Internet", "Security"],
  "locale": "en-US",
  "added": "2026-09-27T00:00:00Z",
  "repoIcon": "fdroid/icon.png",
  "appIcon": "fdroid/icon.png"
}
```

`added` is the timestamp the app was first published at: the index carries it
forever, so it lives in the repository instead of being reset on every run.
`repoIcon` and `appIcon` are paths relative to the root; a 1024×1024 PNG is what
the client asks for. A missing app icon is not an error — the listing simply
carries no icon of its own.

## Secrets

Everything that must not be in a repository lives outside of it. The signing
keys are in a keystore, and `keystore.properties` (gitignored) points at it:

```properties
storeFile=/home/<user>/.config/<app>/release.keystore
storePassword=<password>
keyAlias=<app key alias>
keyPassword=<password>
indexKeyAlias=fdroid
```

The first four keys are the ones Gradle reads, so the app build and this command
share one file. `indexKeyAlias` is the alias that signs the index jars and
defaults to `fdroid`; both aliases may live in one keystore, which is what makes
the setup a single file.

The publishing credentials are `~/.config/fdroidrepo/publish.env`:

```properties
REPO_URL=https://<host>/repo
BASIC_USER=<reader name>
BASIC_PASS=<long password>
ADMIN_TOKEN=<second long random value>
```

The values are read literally: nothing is expanded, `$` and `\` included, and
only quotes that wrap the whole value are dropped, so a secret must be written
exactly as the host holds it. The file is the only place the address of the
repository and its credentials are configured; `REPO_URL` is what the index
carries as the address the phone should use.

A public repository omits `BASIC_USER` and `BASIC_PASS`: reads are then served
without credentials, `-check` expects anonymous reads and `-qr` draws codes
without credentials. `ADMIN_TOKEN` is required either way and is the only key
that can change a public repository. The two reader keys must be set together,
never one without the other.

## The host

The command only needs a host that answers:

| Request                                                        | Answer                                                                 |
| -------------------------------------------------------------- | ---------------------------------------------------------------------- |
| `GET`/`HEAD <repo>/<file>`                                     | `200` and the bytes; `401` without HTTP Basic for a private repository |
| `PUT <repo>/<file>` with `Authorization: Bearer <ADMIN_TOKEN>` | `201` after storing the body                                           |
| `DELETE <repo>/<file>` with the same header                    | `204`                                                                  |

A private repository is locked by the password: the F-Droid client speaks HTTP
Basic and nothing else, and it does not follow redirects, so the host has to
stream the bytes itself. A public repository serves reads anonymously. In both
cases the signed index is what protects the phone from a swapped APK, and the
admin token is what keeps the stored repository from being changed.

The reference host is a Cloudflare Worker in front of an R2 bucket; it is not
part of this repository, but `fdroid/worker.js` of
[ghost-messenger](https://github.com/1buran/ghost-messenger) implements exactly
the contract above and is small enough to read in one sitting. Cloudflare pages
cannot host the APK (25 MiB per file) and GitHub Pages cannot ask for a
password, which is why the bytes go through a Worker.

## The listing

The listing is the F-Droid [fastlane
layout](https://f-droid.org/en/docs/All_About_Descriptions_Graphics_and_Screenshots/),
so the same files can feed the Play Store:

```
fastlane/metadata/android/<locale>/
├── title.txt
├── short_description.txt
├── full_description.txt
├── changelogs/<versionCode>.txt
└── images/phoneScreenshots/*.png
```

Every file is optional. The changelog is named after the `versionCode`, so a new
release needs a new file, or the client keeps showing the previous notes.

## What the F-Droid client requires

These rules come out of the client's source and are the reason the tool exists:

- **v1 field order.** The client parses `index-v1.json` with a streaming parser
  that requires the order `repo`, `requests`, `apps`, `packages`.
- **Paths.** In the v1 index `apkName` is a bare file name and both icons resolve
  to `/icons/<name>`; in the v2 index every `name` is rooted
  (`/app-release.apk`). A leading slash in the v1 `apkName` makes the client ask
  for `//app-release.apk`.
- **Signatures.** Both jars are signed with the index alias. The client wants
  exactly one code signer with exactly one certificate and refuses `MD5-Digest`
  and `SHA1-Digest` attributes, which is why the command signs with
  `SHA256withRSA` and `-digestalg SHA-256`, and why the signature files are
  `META-INF/FDROID.SF`/`.RSA` (the alias in upper case, the way `jarsigner`
  writes it).
- **Publish order.** `entry.jar` is the commit point: the assets and the index
  go up first, `entry.jar` last.
- **Upload size.** A host in front of a bucket usually has a request body limit;
  a bigger file has to go up by other means, which is what `-max-upload` warns
  about before the upload starts.

## Checking a published repository

```sh
fdroidrepo -check
```

The check walks the deployed repository the way a client does: it wants a `401`
without a password for a private repository (or anonymous reads for a public
one), `entry.json`, the digest of the index it names, the size of every file the
index lists, and it writes and deletes a probe object with the admin token. A
wrong password, an open private repository, a locked public one, a rotated
token, a missing bucket binding or a half-finished upload is reported by name.
It is the phone-free answer to "did the publish land?" and it is worth running
after every publish.

## Where it comes from

The command used to live inside the Go module of
[Ghost Messenger](https://github.com/1buran/ghost-messenger) as
`ghost/cmd/fdroidrepo`, the publisher of that app's private repository. It was
split out because it is infrastructure rather than the app: it knows the
F-Droid client's rules and the Android Gradle layout, and nothing about a
particular project, so it can publish for anyone. Ghost Messenger remains the
reference consumer — it installs this command with `go install`, runs the
installed binary from its tasks, and `fdroid/worker.js` of that repository is a
readable implementation of the host contract above.

## License

MIT, see [LICENSE](LICENSE).
