// Package git ports the subset of lib/git-client.rb used by the dependency
// update task.
package git

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// SetGlobalConfig sets a global git config option.
func SetGlobalConfig(option, value string) error {
	cmd := exec.Command("git", "config", "--global", option, value)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("could not set global config %s to %s: %v: %s", option, value, err, out)
	}
	return nil
}

// AddFile stages one file in the current repository.
func AddFile(filename string) error {
	cmd := exec.Command("git", "add", filename)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("could not add file %s: %v: %s", filename, err, out)
	}
	return nil
}

// SafeCommit commits only when there are staged changes.
func SafeCommit(message string) error {
	diff := exec.Command("git", "diff", "--cached", "--exit-code")
	_, err := diff.CombinedOutput()
	if err == nil {
		fmt.Println("No staged changes were available to commit, doing nothing.")
		return nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		return fmt.Errorf("could not check staged changes: %w", err)
	}
	cmd := exec.Command("git", "commit", "-m", message)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("commit failed: %v: %s", err, out)
	}
	return nil
}

// SetGPGConfig configures and imports the signing key when the task supplies
// both GPG_SIGNING_KEY_ID and GPG_SIGNING_KEY.
func SetGPGConfig() {
	keyID, idSet := os.LookupEnv("GPG_SIGNING_KEY_ID")
	key, keySet := os.LookupEnv("GPG_SIGNING_KEY")
	if !idSet || !keySet {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Println("ERROR: could not determine home directory:", err)
		return
	}
	gnupgDir := filepath.Join(home, ".gnupg")
	_ = os.MkdirAll(gnupgDir, 0o700)
	_ = os.Chmod(gnupgDir, 0o700)
	_ = os.WriteFile(filepath.Join(gnupgDir, "gpg.conf"),
		[]byte("use-agent\npinentry-mode loopback\nbatch\nno-tty\nquiet\n"), 0o600)

	keyContent := strings.TrimSpace(key)
	var keyBytes []byte
	if strings.Contains(keyContent, "-----BEGIN PGP PRIVATE KEY BLOCK-----") {
		keyBytes = []byte(keyContent)
	} else {
		decoded, err := base64.StdEncoding.DecodeString(keyContent)
		if err != nil {
			clean := strings.Join(strings.Fields(keyContent), "")
			decoded, err = base64.StdEncoding.DecodeString(clean)
		}
		if err != nil {
			fmt.Println("ERROR: Failed to process GPG key.")
			return
		}
		keyBytes = decoded
	}
	privateKeyPath := filepath.Join(gnupgDir, "private.key")
	if err := os.WriteFile(privateKeyPath, keyBytes, 0o600); err != nil {
		fmt.Println("ERROR: Failed to write GPG key:", err)
		return
	}
	defer os.Remove(privateKeyPath)

	importCmd := exec.Command("gpg", "--batch", "--import", privateKeyPath)
	if err := importCmd.Run(); err != nil {
		importCmd = exec.Command("gpg", "--batch", "--allow-secret-key-import", "--import", privateKeyPath)
		if err := importCmd.Run(); err != nil {
			fmt.Println("ERROR: Failed to import GPG key")
			return
		}
	}
	ownertrust := exec.Command("gpg", "--batch", "--import-ownertrust")
	ownertrust.Stdin = bytes.NewBufferString(keyID + ":6:\n")
	_ = ownertrust.Run()

	_ = SetGlobalConfig("user.signingkey", keyID)
	_ = SetGlobalConfig("commit.gpgsign", "true")
	_ = SetGlobalConfig("gpg.program", "gpg")
}
