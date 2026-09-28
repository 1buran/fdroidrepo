package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto"
	"fmt"
	"os"
)

// writeSignedJar packs one JSON file into a JAR and signs it with jarsigner,
// which ships with the JDK the Android build already needs. The signature is a
// JAR signature, not a GPG one: that is what fdroidserver produces when the
// configuration names a keystore, and what the client verifies.
func writeSignedJar(ctx context.Context, path, name string, data []byte, ks *keystoreConfig, alias string) error {
	if err := writeJar(path, name, data); err != nil {
		return err
	}
	args := []string{
		"-keystore", ks.storeFile,
		"-storepass", ks.storePass,
		"-keypass", ks.keyPass,
		// SHA-256 only: the client refuses index jars that carry MD5 or SHA-1
		// digests.
		"-sigalg", "SHA256withRSA",
		"-digestalg", crypto.SHA256.String(),
		path, alias,
	}
	if _, err := runCommand(ctx, "jarsigner", args...); err != nil {
		return err
	}
	return nil
}

// writeJar packs one file into a JAR: a zip holding the file at its root, the
// layout fdroidserver hands to the signer.
func writeJar(path, name string, data []byte) error {
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	entry, err := writer.Create(name)
	if err != nil {
		return fmt.Errorf("failed to add %s to %s: %w", name, path, err)
	}
	if _, err := entry.Write(data); err != nil {
		return fmt.Errorf("failed to write %s: %w", name, err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("failed to pack %s: %w", path, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil { //nolint:gosec // the repository is published on purpose
		return fmt.Errorf("failed to write %s: %w", path, err)
	}
	return nil
}
