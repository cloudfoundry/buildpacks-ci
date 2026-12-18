package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudfoundry/buildpacks-ci/internal/manifest"
)

func fixtureParam(v *manifest.Value) string {
	if v == nil || v.IsNull() {
		return ""
	}
	return v.String()
}

func TestGoldenFixtures(t *testing.T) {
	fixtureRoot := filepath.Join("..", "..", "testdata", "run")
	entries, err := os.ReadDir(fixtureRoot)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join("..", "..", "pipelines", "dependency-builds", "config.yml")
	var scenarios []string
	for _, e := range entries {
		if e.IsDir() {
			scenarios = append(scenarios, e.Name())
		}
	}
	sort.Strings(scenarios)
	if len(scenarios) == 0 {
		t.Fatal("no golden fixtures found")
	}

	for _, name := range scenarios {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(fixtureRoot, name)
			paramsBytes, err := os.ReadFile(filepath.Join(dir, "params.yml"))
			if err != nil {
				t.Fatal(err)
			}
			paramsRoot, err := manifest.ParseYAMLValue(paramsBytes)
			if err != nil {
				t.Fatal(err)
			}
			inputDir := filepath.Join(dir, "input")
			opts := Options{
				WorkDir:    inputDir,
				ConfigPath: configPath,
				Params: Params{
					VersionLine:      fixtureParam(paramsRoot.Get("VERSION_LINE")),
					VersionLineType:  fixtureParam(paramsRoot.Get("VERSION_LINE_TYPE")),
					RemovalStrategy:  fixtureParam(paramsRoot.Get("REMOVAL_STRATEGY")),
					DeprecationDate:  fixtureParam(paramsRoot.Get("DEPRECATION_DATE")),
					DeprecationLink:  fixtureParam(paramsRoot.Get("DEPRECATION_LINK")),
					DeprecationMatch: fixtureParam(paramsRoot.Get("DEPRECATION_MATCH")),
				},
			}
			if modulesPath := filepath.Join(inputDir, "fetch_modules.txt"); fileExists(modulesPath) {
				opts.FetchModules = func(url string) ([]string, error) {
					data, err := os.ReadFile(modulesPath)
					if err != nil {
						return nil, err
					}
					var mods []string
					for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
						if line != "" {
							mods = append(mods, line)
						}
					}
					return mods, nil
				}
			}

			res, err := Run(opts)
			if err != nil {
				t.Fatal(err)
			}

			expectedDir := filepath.Join(dir, "expected")
			if skipPath := filepath.Join(expectedDir, "skip.txt"); fileExists(skipPath) {
				wantSkip, err := os.ReadFile(skipPath)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.TrimSpace(res.Skip); got != strings.TrimSpace(string(wantSkip)) {
					t.Fatalf("skip = %q, want %q", res.Skip, string(wantSkip))
				}
				if res.Manifest != nil {
					t.Fatal("skip result should not include a manifest")
				}
				return
			}
			if res.Skip != "" {
				t.Fatalf("unexpected skip: %s", res.Skip)
			}

			wantManifest, err := os.ReadFile(filepath.Join(expectedDir, "manifest.yml"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(res.Manifest, wantManifest) {
				t.Fatalf("manifest mismatch\n--- got ---\n%s\n--- want ---\n%s", res.Manifest, wantManifest)
			}

			wantCommit, err := os.ReadFile(filepath.Join(expectedDir, "commit.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if res.CommitMessage != string(wantCommit) {
				t.Fatalf("commit message = %q, want %q", res.CommitMessage, string(wantCommit))
			}

			wantExtra := map[string][]byte{}
			extraDir := filepath.Join(expectedDir, "extra")
			if fileExists(extraDir) {
				err := filepath.Walk(extraDir, func(path string, info os.FileInfo, err error) error {
					if err != nil || info.IsDir() {
						return err
					}
					rel, err := filepath.Rel(extraDir, path)
					if err != nil {
						return err
					}
					data, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					wantExtra[filepath.ToSlash(rel)] = data
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(res.ExtraFiles) != len(wantExtra) {
				t.Fatalf("extra files = %v, want %v", mapKeys(res.ExtraFiles), mapKeys(wantExtra))
			}
			for path, want := range wantExtra {
				got, ok := res.ExtraFiles[path]
				if !ok {
					t.Errorf("missing extra file %s", path)
				} else if !bytes.Equal(got, want) {
					t.Errorf("extra file %s:\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
				}
			}
		})
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func mapKeys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestPHPModulesFromTar(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	entries := []string{
		"./lib/php/extensions/no-debug-non-zts-20240924/bz2.so",
		"lib/php/extensions/no-debug-non-zts-20240924/curl.so",
		"lib/php/extensions/no-debug-non-zts-20240924/curl.so",
		"lib/php/extensions/no-debug-non-zts-20240924/odbc.so",
		"lib/php/extensions/no-debug-non-zts-20240924/gnupg.so",
		"lib/php/extensions/no-debug-non-zts-20240924/zip.so",
		"other/path/ignored.so",
	}
	for _, entry := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: entry, Mode: 0o644, Size: 4}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("fake")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := phpModulesFromTar(io.Reader(&buf))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"bz2", "curl", "zip"}
	if len(got) != len(want) {
		t.Fatalf("modules = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("modules = %v, want %v", got, want)
		}
	}
}

func TestParseDeprecationDate(t *testing.T) {
	valid := []string{
		"2027-04-30",
		" 2027-04-30 ",
		"2027-4-30",
		"2027/04/30",
		"Apr 30, 2027",
		"April 30, 2027",
		"30 Apr 2027",
		"20270430",
		"2027-04-30T12:00:00Z",
	}
	for _, input := range valid {
		got, err := parseDeprecationDate(input)
		if err != nil {
			t.Errorf("parseDeprecationDate(%q): %v", input, err)
			continue
		}
		if got.Format("2006-01-02") != "2027-04-30" {
			t.Errorf("parseDeprecationDate(%q) = %s", input, got.Format("2006-01-02"))
		}
	}
	for _, input := range []string{"", "null", "not-a-date", "2027-13-40"} {
		if _, err := parseDeprecationDate(input); err == nil {
			t.Errorf("parseDeprecationDate(%q) unexpectedly succeeded", input)
		}
	}
}

func testPHPModuleGzipTar(t *testing.T) []byte {
	t.Helper()
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	for _, entry := range []string{
		"lib/php/extensions/no-debug-non-zts-20240924/sqlite3.so",
		"lib/php/extensions/no-debug-non-zts-20240924/curl.so",
		"lib/php/extensions/no-debug-non-zts-20240924/odbc.so",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: entry, Mode: 0o644, Size: 4}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("fake")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(tarBuf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return gzBuf.Bytes()
}

func TestFetchPHPModulesFromHTTPGzipTar(t *testing.T) {
	archive := testPHPModuleGzipTar(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer server.Close()

	got, err := fetchPHPModules(server.URL + "/php-artifact.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"curl", "sqlite3"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("modules = %v, want %v", got, want)
	}
}

func TestFetchPHPModulesRetriesTransientFailure(t *testing.T) {
	archive := testPHPModuleGzipTar(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			http.Error(w, "temporary", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()

	got, err := fetchPHPModulesWithRetry(&http.Client{Timeout: time.Second}, server.URL+"/php-artifact.tar.gz", 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}
	want := []string{"curl", "sqlite3"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("modules = %v, want %v", got, want)
	}
}

func TestFetchPHPModulesRetriesTruncatedGzipHeader(t *testing.T) {
	archive := testPHPModuleGzipTar(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			_, _ = w.Write([]byte{0x1f, 0x8b})
			return
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()

	got, err := fetchPHPModulesWithRetry(&http.Client{Timeout: time.Second}, server.URL+"/php-artifact.tar.gz", 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}
	want := []string{"curl", "sqlite3"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("modules = %v, want %v", got, want)
	}
}

func TestFetchPHPModulesDoesNotRetryInvalidGzipHeader(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte{0x1f, 0x8b, 0x00, 0, 0, 0, 0, 0, 0, 0})
	}))
	defer server.Close()

	_, err := fetchPHPModulesWithRetry(&http.Client{Timeout: time.Second}, server.URL+"/php-artifact.tar.gz", 3, 0)
	if err == nil {
		t.Fatal("expected invalid gzip header error")
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestFetchPHPModulesTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	_, err := fetchPHPModulesWithRetry(&http.Client{Timeout: 25 * time.Millisecond}, server.URL+"/php-artifact.tar.gz", 2, 0)
	if err == nil {
		t.Fatal("expected timeout error")
	}
}
