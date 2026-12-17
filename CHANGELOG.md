# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [v0.2.0] - 2026-12-17

### Added

- Public repositories: omitting `BASIC_USER` and `BASIC_PASS` from the publish
  file makes reads anonymous, `-check` expects open reads, `-qr` draws codes
  without credentials and `-serve` drops its Basic auth; writes still require
  `ADMIN_TOKEN`, and setting only one reader key is rejected.

## [v0.1.1] - 2026-09-28

### Added

- `AGENTS.md` documents where each fact lives in both indexes — `apps[].localized`
  against `packages` in v1, `metadata` against `versions` in v2 — because reading
  `whatsNew` from the wrong place looks exactly like a publish that lost the
  changelog of a new version.

## [v0.1.0] - 2026-09-28

### Added

- The command itself, extracted from the Go module of Ghost Messenger, where it
  lived as `ghost/cmd/fdroidrepo`: it builds, signs and publishes a private
  F-Droid repository for one Android app.
- `-root`, `-config`, `-apk`, `-build-cmd`, `-build-dir`, `-keystore`,
  `-listing`, `-out`, `-env` and `-max-upload` replace the paths the tool used
  to assume, so it publishes for any Gradle project instead of one.
- Its own small logger: the application logger of the app has a user interface
  leg, a throttle and hashed records, none of which a one-shot command needs.
  The command no longer imports the module of the app it publishes for.
- `-check` and `-qr` work without the project: they need the published
  repository and the keystore only.
- The APK is looked up under the root (`<module>/build/outputs/apk/release`) and
  the build is a command the caller passes, so no build system is baked in.
