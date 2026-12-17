package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

const (
	// qrSchemeSecure and qrSchemePlain are the client's own schemes: it parses
	// the first as https and the second as http, which is what keeps a private
	// repository with credentials inside a single scanned code.
	qrSchemeSecure = "fdroidrepos"
	qrSchemePlain  = "fdroidrepo"
	// qrLevel and qrMargin shape a code that is scanned off a screen: medium
	// error correction and the four module quiet zone the standard asks for.
	qrLevel  = "M"
	qrMargin = "4"
)

// keystoreFingerprintRE reads the SHA-256 line of keytool -list -v.
var keystoreFingerprintRE = regexp.MustCompile(`SHA256: ([0-9A-Fa-f:]+)`)

// qrCodes are the two URIs the F-Droid client accepts.
type qrCodes struct {
	// withFingerprint carries the repository address, the fingerprint and, for
	// a private repository, the reader credentials, so one scan sets the
	// repository up without typing anything.
	withFingerprint string
	// address carries neither: it is the code without the fingerprint and it
	// is safe to keep around.
	address string
}

// buildQRCodes assembles the URIs. The client moves the userinfo of such a URI
// into its username and password fields, and compares the fingerprint with the
// certificate that signed the index; with it in place the client asks for no
// confirmation.
func buildQRCodes(cfg *publishConfig, fingerprint string) (qrCodes, error) {
	address, err := url.Parse(cfg.repoURL)
	if err != nil {
		return qrCodes{}, fmt.Errorf("failed to parse the repository address %q: %w", cfg.repoURL, err)
	}
	if address.Host == "" {
		return qrCodes{}, fmt.Errorf("the repository address %q has no host", cfg.repoURL)
	}

	withFingerprint := *address
	switch address.Scheme {
	case "https":
		withFingerprint.Scheme = qrSchemeSecure
	case "http":
		withFingerprint.Scheme = qrSchemePlain
	default:
		return qrCodes{}, fmt.Errorf("the repository address %q is neither http nor https", cfg.repoURL)
	}
	// url.UserPassword escapes what the userinfo cannot carry, so a password
	// with a colon, an at sign or a slash still scans.
	if !cfg.public() {
		withFingerprint.User = url.UserPassword(cfg.basicUser, cfg.basicPass)
	}
	withFingerprint.RawQuery = url.Values{"fingerprint": {fingerprint}}.Encode()

	return qrCodes{withFingerprint: withFingerprint.String(), address: address.String()}, nil
}

// indexFingerprint returns the SHA-256 of the certificate that signs the index,
// which is the fingerprint a client shows and verifies.
func indexFingerprint(ctx context.Context, keystore *keystoreConfig) (string, error) {
	out, err := runCommand(ctx, "keytool", "-list", "-v",
		"-keystore", keystore.storeFile,
		"-storepass", keystore.storePass,
		"-alias", keystore.indexAlias,
	)
	if err != nil {
		return "", err
	}
	match := keystoreFingerprintRE.FindStringSubmatch(out)
	if match == nil {
		return "", fmt.Errorf("failed to read the certificate of the %s alias out of the keystore", keystore.indexAlias)
	}
	// keytool prints the digest with colons; the client expects plain hex.
	return strings.ToUpper(strings.ReplaceAll(match[1], ":", "")), nil
}

// printQRCodesFor draws the codes of one repository in the terminal. The
// fingerprint comes out of the keystore, so the code always matches the index
// the client will verify.
func printQRCodesFor(ctx context.Context, cfg *publishConfig, keystore *keystoreConfig, log *Logger) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	fingerprint, err := indexFingerprint(ctx, keystore)
	if err != nil {
		return err
	}
	codes, err := buildQRCodes(cfg, fingerprint)
	if err != nil {
		return err
	}
	if err := printQRCodes(ctx, codes, cfg.public()); err != nil {
		return err
	}

	log.Success("scan a code from the phone and compare the fingerprint", "address", codes.address, "fingerprint", fingerprint)
	return nil
}

// printQRCodes draws both codes in the terminal, the one with the fingerprint
// first. They are a picture rather than a log record: a level prefix and quoted
// attributes would break the quiet zone around them, so they go to stdout as
// they are.
func printQRCodes(ctx context.Context, codes qrCodes, public bool) error {
	if _, err := exec.LookPath("qrencode"); err != nil {
		return errors.New("failed to find qrencode, which draws the codes: install it, for example with pacman -S qrencode")
	}

	first := "scan this one: it carries the credentials and the fingerprint"
	second := "or this one, and let the phone ask for the credentials"
	if public {
		first = "scan this one: it carries the fingerprint"
		second = "or this one: the address alone, without the fingerprint"
	}
	wanted := []struct {
		caption string
		payload string
	}{
		{caption: first, payload: codes.withFingerprint},
		{caption: second, payload: codes.address},
	}
	for _, code := range wanted {
		// ANSIUTF8 draws the code with half blocks and colour, which is what a
		// camera behind the screen reads.
		drawn, err := runCommand(ctx, "qrencode", "-l", qrLevel, "-t", "ANSIUTF8", "-m", qrMargin, code.payload)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(os.Stdout, "\n%s\n%s", code.caption, drawn); err != nil {
			return fmt.Errorf("failed to draw the code for %s: %w", codes.address, err)
		}
	}
	return nil
}
