package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test User")
	return dir
}

func inDir(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func TestAddFileAndSafeCommit(t *testing.T) {
	dir := initRepo(t)
	inDir(t, dir)

	if err := os.WriteFile("manifest.yml", []byte("language: nodejs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	message := "Add node 22.23.5\n\nfor stack(s) cflinuxfs4, cflinuxfs5"
	if err := AddFile("manifest.yml"); err != nil {
		t.Fatal(err)
	}
	if err := SafeCommit(message); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimRight(runGit(t, dir, "log", "-1", "--format=%B"), "\n"); got != message {
		t.Fatalf("commit message = %q, want %q", got, message)
	}
	if got := strings.TrimSpace(runGit(t, dir, "show", "--name-only", "--format=", "HEAD")); got != "manifest.yml" {
		t.Fatalf("committed files = %q", got)
	}
}

func TestSafeCommitNoStagedChangesIsNoop(t *testing.T) {
	dir := initRepo(t)
	inDir(t, dir)
	if err := os.WriteFile("file.txt", []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AddFile("file.txt"); err != nil {
		t.Fatal(err)
	}
	if err := SafeCommit("first"); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	if err := SafeCommit("second"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD")); got != head {
		t.Fatalf("no-op commit moved HEAD from %s to %s", head, got)
	}
}

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	old, ok := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if ok {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func TestSetGPGConfigSkippedWithoutEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	unsetEnv(t, "GPG_SIGNING_KEY_ID")
	unsetEnv(t, "GPG_SIGNING_KEY")
	SetGPGConfig()
	if _, err := os.Stat(filepath.Join(home, ".gnupg")); !os.IsNotExist(err) {
		t.Fatalf("expected no ~/.gnupg, stat err = %v", err)
	}
}

func TestSetGPGConfigImportsKey(t *testing.T) {
	home := t.TempDir()
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "gpg.log")
	script := "#!/bin/sh\necho \"$@\" >> " + logPath + "\ncat >> " + logPath + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gpg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GPG_SIGNING_KEY_ID", "KEYID123")
	t.Setenv("GPG_SIGNING_KEY", "-----BEGIN PGP PRIVATE KEY BLOCK-----\nfake\n-----END PGP PRIVATE KEY BLOCK-----")

	SetGPGConfig()

	conf, err := os.ReadFile(filepath.Join(home, ".gnupg", "gpg.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"use-agent", "pinentry-mode loopback", "batch", "no-tty", "quiet"} {
		if !strings.Contains(string(conf), line+"\n") {
			t.Errorf("gpg.conf missing %q:\n%s", line, conf)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".gnupg", "private.key")); !os.IsNotExist(err) {
		t.Fatalf("private key was not cleaned up: %v", err)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "--batch --import") || !strings.Contains(string(log), "KEYID123:6:") {
		t.Fatalf("unexpected gpg calls:\n%s", log)
	}
	gitconfig, err := os.ReadFile(filepath.Join(home, ".gitconfig"))
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{"signingkey = KEYID123", "gpgsign = true", "program = gpg"} {
		if !strings.Contains(string(gitconfig), setting) {
			t.Errorf(".gitconfig missing %q:\n%s", setting, gitconfig)
		}
	}
}

func TestSetGlobalConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	if err := SetGlobalConfig("user.email", "a@example.com"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".gitconfig"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "email = a@example.com") {
		t.Fatalf("unexpected config:\n%s", data)
	}
}
