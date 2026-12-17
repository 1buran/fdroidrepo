package main

import (
	"net/url"
	"strings"
	"testing"
)

func TestBuildQRCodesEscapesTheCredentials(t *testing.T) {
	// A password that carries everything the userinfo cannot: a colon, an at
	// sign, a slash and a question mark.
	cfg := &publishConfig{
		repoURL:   "https://ghost-fdroid.example.workers.dev/repo",
		basicUser: "ghost",
		basicPass: `p@ss:word/with?all#of.it`,
	}
	codes, err := buildQRCodes(cfg, "8F9356E32B6E36EC20E202C74209E7DCE1AEC51209A67E942B2CE19B825ADD4F")
	if err != nil {
		t.Fatalf("failed to build the codes: %v", err)
	}

	parsed, err := url.Parse(codes.withFingerprint)
	if err != nil {
		t.Fatalf("the client could not parse the code: %v", err)
	}
	if parsed.Scheme != qrSchemeSecure {
		t.Errorf("scheme is %q, want %q", parsed.Scheme, qrSchemeSecure)
	}
	if parsed.Host != "ghost-fdroid.example.workers.dev" {
		t.Errorf("host is %q", parsed.Host)
	}
	if parsed.Path != "/repo" {
		t.Errorf("path is %q", parsed.Path)
	}
	if got := parsed.Query().Get("fingerprint"); got != "8F9356E32B6E36EC20E202C74209E7DCE1AEC51209A67E942B2CE19B825ADD4F" {
		t.Errorf("fingerprint is %q", got)
	}
	if parsed.User.Username() != "ghost" {
		t.Errorf("username is %q", parsed.User.Username())
	}
	if password, _ := parsed.User.Password(); password != cfg.basicPass {
		t.Errorf("password came back as %q, want %q", password, cfg.basicPass)
	}
}

func TestBuildQRCodesKeepsTheAddressClean(t *testing.T) {
	cfg := &publishConfig{
		repoURL:   "https://ghost-fdroid.example.workers.dev/repo",
		basicUser: "ghost",
		basicPass: "reader-password",
	}
	codes, err := buildQRCodes(cfg, strings.Repeat("A", 64))
	if err != nil {
		t.Fatalf("failed to build the codes: %v", err)
	}
	if codes.address != cfg.repoURL {
		t.Errorf("address is %q, want %q", codes.address, cfg.repoURL)
	}
	if strings.Contains(codes.address, "reader-password") || strings.Contains(codes.address, "ghost@") {
		t.Error("the plain code carries the credentials")
	}
	if !strings.Contains(codes.withFingerprint, "reader-password@") {
		t.Error("the credentials code is missing the credentials")
	}
}

func TestBuildQRCodesEscapesWhatTheUserinfoCannotCarry(t *testing.T) {
	// A password with a colon, an at sign, a slash and a question mark must not
	// break the URI the client parses.
	cfg := &publishConfig{
		repoURL:   "https://ghost-fdroid.example.workers.dev/repo",
		basicUser: "ghost",
		basicPass: `p@ss:word/with?all#of.it`,
	}
	codes, err := buildQRCodes(cfg, strings.Repeat("A", 64))
	if err != nil {
		t.Fatalf("failed to build the codes: %v", err)
	}
	if strings.Contains(codes.withFingerprint, cfg.basicPass) {
		t.Errorf("the raw password reached the code: %s", codes.withFingerprint)
	}

	parsed, err := url.Parse(codes.withFingerprint)
	if err != nil {
		t.Fatalf("the client could not parse the code: %v", err)
	}
	if password, _ := parsed.User.Password(); password != cfg.basicPass {
		t.Errorf("password came back as %q, want %q", password, cfg.basicPass)
	}
	if parsed.Path != "/repo" || parsed.Query().Get("fingerprint") != strings.Repeat("A", 64) {
		t.Errorf("the address or the fingerprint got mangled: %s", codes.withFingerprint)
	}
}

func TestBuildQRCodesFollowsTheScheme(t *testing.T) {
	// A local dry run serves plain http, and the client has a scheme for that.
	codes, err := buildQRCodes(&publishConfig{
		repoURL:   "http://localhost:8080/repo",
		basicUser: "ghost",
		basicPass: "pass",
	}, strings.Repeat("A", 64))
	if err != nil {
		t.Fatalf("failed to build the codes: %v", err)
	}
	if !strings.HasPrefix(codes.withFingerprint, qrSchemePlain+"://") {
		t.Errorf("the http repository got %q", codes.withFingerprint)
	}
}

func TestBuildQRCodesRejectsAnAddressWithoutAHost(t *testing.T) {
	_, err := buildQRCodes(&publishConfig{repoURL: "https:///repo", basicUser: "ghost"}, strings.Repeat("A", 64))
	if err == nil || !strings.Contains(err.Error(), "host") {
		t.Fatalf("an address without a host was accepted: %v", err)
	}
}

func TestBuildQRCodesForAPublicRepository(t *testing.T) {
	cfg := &publishConfig{repoURL: "https://ghost-fdroid-public.example.workers.dev/repo"}
	fingerprint := strings.Repeat("A", 64)
	codes, err := buildQRCodes(cfg, fingerprint)
	if err != nil {
		t.Fatalf("failed to build the codes: %v", err)
	}

	parsed, err := url.Parse(codes.withFingerprint)
	if err != nil {
		t.Fatalf("the client could not parse the code: %v", err)
	}
	if parsed.User != nil {
		t.Errorf("the public code carries credentials: %s", codes.withFingerprint)
	}
	if parsed.Scheme != qrSchemeSecure || parsed.Host != "ghost-fdroid-public.example.workers.dev" || parsed.Path != "/repo" {
		t.Errorf("the address got mangled: %s", codes.withFingerprint)
	}
	if got := parsed.Query().Get("fingerprint"); got != fingerprint {
		t.Errorf("fingerprint is %q, want %q", got, fingerprint)
	}
	if codes.address != cfg.repoURL {
		t.Errorf("address is %q, want %q", codes.address, cfg.repoURL)
	}
}

func TestIndexFingerprintNormalizesKeytoolOutput(t *testing.T) {
	// keytool prints the digest with colons, in the locale of the machine.
	out := "\t SHA1: FD:8E:B7:3D:9E:FA:91:7C:EE:F3:97:1D:EF:70:2F:9F:C6:08:27:57\n" +
		"\t SHA256: 8F:93:56:E3:2B:6E:36:EC:20:E2:02:C7:42:09:E7:DC:E1:AE:C5:12:09:A6:7E:94:2B:2C:E1:9B:82:5A:DD:4F\n"

	match := keystoreFingerprintRE.FindStringSubmatch(out)
	if match == nil {
		t.Fatal("the SHA-256 line was not found")
	}
	got := strings.ToUpper(strings.ReplaceAll(match[1], ":", ""))
	want := "8F9356E32B6E36EC20E202C74209E7DCE1AEC51209A67E942B2CE19B825ADD4F"
	if got != want {
		t.Errorf("fingerprint is %q, want %q", got, want)
	}
	if len(got) != 64 {
		t.Errorf("fingerprint is %d characters, want 64", len(got))
	}
}
