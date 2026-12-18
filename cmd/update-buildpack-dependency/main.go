// Command update-buildpack-dependency is the Go port of
// tasks/update-buildpack-dependency/run.rb.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/cloudfoundry/buildpacks-ci/internal/git"
	"github.com/cloudfoundry/buildpacks-ci/internal/update"
)

func envOrDefault(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	configPath := filepath.Join("buildpacks-ci", "pipelines", "dependency-builds", "config.yml")
	if ciDir := os.Getenv("BUILDPACKS_CI_DIR"); ciDir != "" {
		configPath = filepath.Join(ciDir, "pipelines", "dependency-builds", "config.yml")
	}
	if err := exec.Command("rsync", "-a", "buildpack/", "artifacts/").Run(); err != nil {
		return fmt.Errorf("Could not copy buildpack to artifacts: %w", err)
	}

	res, err := update.Run(update.Options{
		WorkDir:    ".",
		ConfigPath: configPath,
		Params: update.Params{
			VersionLine:      envOrDefault("VERSION_LINE", ""),
			VersionLineType:  envOrDefault("VERSION_LINE_TYPE", ""),
			RemovalStrategy:  envOrDefault("REMOVAL_STRATEGY", ""),
			DeprecationDate:  envOrDefault("DEPRECATION_DATE", ""),
			DeprecationLink:  envOrDefault("DEPRECATION_LINK", ""),
			DeprecationMatch: envOrDefault("DEPRECATION_MATCH", ""),
		},
	})
	if err != nil {
		return err
	}
	if res.Skip != "" {
		fmt.Println(res.Skip)
		return nil
	}
	if res.Rebuilt {
		fmt.Println("REBUILD: skipping most version updating logic")
	}
	if err := os.WriteFile(filepath.Join("artifacts", "manifest.yml"), res.Manifest, 0o644); err != nil {
		return err
	}
	for rel, content := range res.ExtraFiles {
		target := filepath.Join("artifacts", rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, content, 0o644); err != nil {
			return err
		}
	}
	if err := os.Chdir("artifacts"); err != nil {
		return err
	}
	if err := git.SetGlobalConfig("user.email", envOrDefault("GIT_USER_EMAIL", "app-runtime-interfaces@cloudfoundry.org")); err != nil {
		return err
	}
	if err := git.SetGlobalConfig("user.name", envOrDefault("GIT_USER_NAME", "ARI WG Git Bot")); err != nil {
		return err
	}
	git.SetGPGConfig()
	if err := git.AddFile("manifest.yml"); err != nil {
		return err
	}
	for rel := range res.ExtraFiles {
		if err := git.AddFile(rel); err != nil {
			return err
		}
	}
	return git.SafeCommit(res.CommitMessage)
}
