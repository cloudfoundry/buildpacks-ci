// Package update ports tasks/update-buildpack-dependency/run.rb.
package update

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cloudfoundry/buildpacks-ci/internal/dependencies"
	"github.com/cloudfoundry/buildpacks-ci/internal/manifest"
	"github.com/cloudfoundry/buildpacks-ci/internal/phpmanifest"
	"github.com/cloudfoundry/buildpacks-ci/internal/version"
)

// Params are the task environment parameters.
type Params struct {
	VersionLine      string
	VersionLineType  string
	RemovalStrategy  string
	DeprecationDate  string
	DeprecationLink  string
	DeprecationMatch string
}

// Options configures a run. FetchModules is injectable for tests; the default
// downloads and extracts the PHP artifact.
type Options struct {
	WorkDir      string
	ConfigPath   string
	Params       Params
	FetchModules func(url string) ([]string, error)
}

// Result is the outcome of a run. A non-empty Skip means the Ruby task would
// print the message and exit 0 without writing or committing anything.
type Result struct {
	Skip          string
	Manifest      []byte
	ExtraFiles    map[string][]byte
	CommitMessage string
	Added         []string
	Removed       []string
	Rebuilt       bool
}

type build struct {
	version      string
	hasVersion   bool
	url          string
	hasURL       bool
	sha256       string
	hasSHA256    bool
	sourceURL    string
	hasSourceURL bool
	sourceSHA256 string
	subDeps      *manifest.Value
}

type sourceData struct {
	sourceName      string
	resourceVersion string
	versionFilter   *manifest.Value
}

// Run reads the task inputs from WorkDir and computes the manifest update.
func Run(opts Options) (*Result, error) {
	if opts.FetchModules == nil {
		opts.FetchModules = fetchPHPModules
	}
	if opts.WorkDir == "" {
		opts.WorkDir = "."
	}
	buildpackDir := filepath.Join(opts.WorkDir, "buildpack")
	manifestPath := filepath.Join(buildpackDir, "manifest.yml")
	latestPath := filepath.Join(opts.WorkDir, "buildpack-latest-released", "manifest.yml")
	sourcePath := filepath.Join(opts.WorkDir, "source", "data.json")
	buildsDir := filepath.Join(opts.WorkDir, "builds", "binary-builds-new")

	configBytes, err := os.ReadFile(opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	config, err := manifest.ParseYAMLValue(configBytes)
	if err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	buildStacks := config.Get("build_stacks").Strings()
	windowsStacks := config.Get("windows_stacks").Strings()
	allStacks := append(append(append([]string{}, buildStacks...), windowsStacks...), "any-stack")

	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	doc, err := manifest.ParseDocument(manifestBytes)
	if err != nil {
		return nil, fmt.Errorf("parsing manifest: %w", err)
	}
	latestBytes, err := os.ReadFile(latestPath)
	if err != nil {
		return nil, err
	}
	latestRoot, err := manifest.ParseYAMLValue(latestBytes)
	if err != nil {
		return nil, fmt.Errorf("parsing latest manifest: %w", err)
	}

	sourceBytes, err := os.ReadFile(sourcePath)
	if err != nil {
		return nil, err
	}
	sourceRoot, err := manifest.ParseYAMLValue(sourceBytes)
	if err != nil {
		return nil, fmt.Errorf("parsing source data: %w", err)
	}
	src := sourceFromValue(sourceRoot)
	manifestName := src.sourceName
	if manifestName == "nginx-static" {
		manifestName = "nginx"
	}
	buildpackName := strings.ToLower(doc.Get("language").String())
	if buildpackName == "" {
		// Ruby calls downcase on the language; fail similarly if absent.
		return nil, fmt.Errorf("manifest is missing language")
	}

	lineType := opts.Params.VersionLineType
	versionLine := normalizeVersionLine(opts.Params.VersionLine)

	buildFiles, err := filepath.Glob(filepath.Join(buildsDir, src.sourceName, src.resourceVersion+"-*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(buildFiles)
	anyStackExists := false
	anyStackPath := filepath.Join(buildsDir, src.sourceName, src.resourceVersion+"-any-stack.json")
	if _, err := os.Stat(anyStackPath); err == nil {
		anyStackExists = true
	}

	var added, removed []string
	var rebuilt []bool
	var totalStacks []string
	builds := map[string]*build{}
	lastVersion := ""
	buildRegex := regexp.MustCompile("^" + regexp.QuoteMeta(src.resourceVersion) + "-(.*)\\.json$")

	for _, buildPath := range buildFiles {
		if anyStackExists && !strings.Contains(buildPath, "any-stack.json") {
			continue
		}
		if err := maybeUpsertDeprecationDate(doc, opts.Params, versionLine, manifestName); err != nil {
			return nil, err
		}
		base := filepath.Base(buildPath)
		m := buildRegex.FindStringSubmatch(base)
		if m == nil {
			continue
		}
		stack := m[1]
		if !containsString(allStacks, stack) {
			continue
		}
		stacks := []string{}
		if stack == "any-stack" {
			stacks = append(stacks, buildStacks...)
		} else {
			stacks = []string{stack}
		}
		skipLines := skipLinesFor(config, src.sourceName)
		for stackName, lines := range skipLines {
			if versionLine != "" && containsString(lines, versionLine) {
				stacks = removeString(stacks, stackName)
			}
		}
		if src.sourceName == "hwc" {
			stacks = append([]string{}, windowsStacks...)
		}
		totalStacks = appendUnion(totalStacks, stacks)

		b, err := readBuild(buildPath)
		if err != nil {
			return nil, err
		}
		builds[stack] = b
		lastVersion = b.version
		if !b.hasVersion {
			continue
		}

		sourceType := "source"
		sourceURL := b.sourceURL
		hasSourceURL := b.hasSourceURL
		sourceSHA256 := b.sourceSHA256
		if src.sourceName == "appdynamics" {
			sourceType = "osl"
			sourceURL = "https://docs.appdynamics.com/display/DASH/Legal+Notices"
			hasSourceURL = true
		} else if strings.Contains(src.sourceName, "miniconda") {
			sourceURL = "https://github.com/conda/conda/archive/" + b.version + ".tar.gz"
			hasSourceURL = true
		}

		cfStacks := make([]*manifest.Value, len(stacks))
		for i, s := range stacks {
			cfStacks[i] = manifest.Str(s)
		}
		dep := manifest.MapValue(
			manifest.Field{Key: "name", Value: manifest.Str(manifestName)},
			manifest.Field{Key: "version", Value: manifest.Str(src.resourceVersion)},
			manifest.Field{Key: "uri", Value: scalarOrNull(b.url, b.hasURL)},
			manifest.Field{Key: "sha256", Value: scalarOrNull(b.sha256, b.hasSHA256)},
			manifest.Field{Key: "cf_stacks", Value: manifest.SeqValue(cfStacks...)},
			manifest.Field{Key: sourceType, Value: scalarOrNull(sourceURL, hasSourceURL)},
			manifest.Field{Key: "source_sha256", Value: manifest.Str(sourceSHA256)},
		)

		depsVal := doc.Get("dependencies")
		oldDeps, err := dependencyList(depsVal)
		if err != nil {
			return nil, err
		}
		oldVersions := versionsFor(oldDeps, manifestName)
		oldStacks := stacksForVersion(oldDeps, manifestName, src.resourceVersion)
		latestDeps, err := dependencyList(latestRoot.Get("dependencies"))
		if err != nil {
			return nil, err
		}
		depMgr, err := dependencies.New(dep, lineType, opts.Params.RemovalStrategy, oldDeps, latestDeps)
		if err != nil {
			return nil, err
		}
		newDeps, err := depMgr.Switch()
		if err != nil {
			return nil, err
		}
		newDepsVal := manifest.SeqValue(newDeps...)
		if !reflect.DeepEqual(depsVal, newDepsVal) {
			doc.Set("dependencies", newDepsVal)
		}
		newVersions := versionsFor(newDeps, manifestName)
		newStacks := stacksForVersion(newDeps, manifestName, src.resourceVersion)

		added = append(added, sortVersions(subtractUnique(newVersions, oldVersions))...)
		removed = append(removed, sortVersions(subtractUnique(oldVersions, newVersions))...)
		rebuilt = append(rebuilt, containsString(oldVersions, src.resourceVersion))
		if !reflect.DeepEqual(sortedCopy(oldStacks), sortedCopy(newStacks)) && len(added) == 0 {
			rebuilt[len(rebuilt)-1] = true
		}
	}

	if len(rebuilt) == 0 {
		return &Result{Skip: "SKIP: No build artifacts found for this version."}, nil
	}
	allRebuilt := true
	for _, r := range rebuilt {
		if !r {
			allRebuilt = false
		}
	}
	if len(added) == 0 && !allRebuilt {
		return &Result{Skip: "SKIP: Built version is not required by buildpack."}, nil
	}

	commitMessage := fmt.Sprintf("Add %s %s", manifestName, src.resourceVersion)
	if allRebuilt {
		commitMessage = fmt.Sprintf("Rebuild %s %s", manifestName, src.resourceVersion)
	}
	if len(removed) > 0 {
		commitMessage = fmt.Sprintf("%s, remove %s %s", commitMessage, manifestName, strings.Join(removed, ", "))
	}
	commitMessage += fmt.Sprintf("\n\nfor stack(s) %s", strings.Join(totalStacks, ", "))

	if !allRebuilt && manifestName == "nginx" && buildpackName == "nginx" {
		var v version.Semver
		ok := false
		if !version.IsDateVersion(src.resourceVersion) {
			v, ok = version.ParseSemver(src.resourceVersion)
		}
		if !ok {
			return nil, fmt.Errorf("Invalid version format: %s", src.resourceVersion)
		}
		if src.versionFilter == nil || src.versionFilter.IsNull() {
			return nil, fmt.Errorf("When setting nginx's version_line, expected to find data['source']['version_filter'], but did not")
		}
		vl := doc.Get("version_lines")
		if vl == nil || vl.Kind != manifest.KindMap {
			return nil, fmt.Errorf("manifest is missing version_lines")
		}
		key := "mainline"
		if v.Minor%2 == 0 {
			key = "stable"
		}
		old := vl.Get(key)
		newVal := manifest.Str(strings.ToLower(src.versionFilter.String()))
		if old == nil || !reflect.DeepEqual(old, newVal) {
			vl.Set(key, newVal)
			doc.Touch("version_lines")
		}
	}

	if !allRebuilt && manifestName != "php" && buildpackName == "php" && doc.Get("default_versions") != nil && !doc.Get("default_versions").IsNull() {
		if phpmanifest.UpdateDefaults(doc.Root(), manifestName, src.resourceVersion) {
			doc.Touch("default_versions")
		}
	}

	if manifestName == "php" && buildpackName == "php" {
		depsVal := doc.Get("dependencies")
		if depsVal != nil && depsVal.Kind == manifest.KindSeq {
			for _, dependency := range depsVal.Seq {
				if dependency.Get("name").String() != "php" || dependency.Get("version").String() != src.resourceVersion {
					continue
				}
				subDeps := (*manifest.Value)(nil)
				if len(totalStacks) > 0 && builds[totalStacks[len(totalStacks)-1]] != nil {
					subDeps = builds[totalStacks[len(totalStacks)-1]].subDeps
				}
				cfStacks := dependency.Get("cf_stacks")
				if cfStacks == nil || len(cfStacks.Strings()) == 0 {
					return nil, fmt.Errorf("php dependency is missing cf_stacks")
				}
				stack := cfStacks.Strings()[0]
				b := builds[stack]
				if b == nil {
					return nil, fmt.Errorf("no build found for stack %s", stack)
				}
				moduleNames, err := opts.FetchModules(b.url)
				if err != nil {
					return nil, err
				}
				modules := make([]*manifest.Value, 0, len(moduleNames))
				for _, moduleName := range moduleNames {
					mod := manifest.MapValue(manifest.Field{Key: "name", Value: manifest.Str(moduleName)})
					if v := metadataVersion(subDeps, moduleName); v != nil {
						mod.Set("version", v)
					}
					modules = append(modules, mod)
				}
				dependency.Set("dependencies", manifest.SeqValue(modules...))
				doc.Touch("dependencies")
			}
		}
	}

	extraFiles := map[string][]byte{}
	if !allRebuilt && manifestName == "jruby" && doc.Get("language").String() == "ruby" {
		jrubyRe := regexp.MustCompile(`9\.4\.\d+\.\d+`)
		if m := jrubyRe.FindString(lastVersion); m != "" {
			relPath := "fixtures/default/sinatra_jruby/Gemfile"
			data, err := os.ReadFile(filepath.Join(buildpackDir, relPath))
			if err != nil {
				return nil, err
			}
			re := regexp.MustCompile(`=> '(9\.4\.\d+\.\d+)'`)
			updated := re.ReplaceAllString(string(data), "=> '"+m+"'")
			extraFiles[relPath] = []byte(updated)
		}
	}

	if buildpackName == "r" {
		for _, stack := range totalStacks {
			b := builds[stack]
			var subDeps *manifest.Value
			if b != nil {
				subDeps = b.subDeps
			}
			messages := subDependencyMessages(subDeps)
			if messages != "" {
				commitMessage += fmt.Sprintf("\nwith dependencies for stack %s: %s", stack, messages)
			}
			depsVal := doc.Get("dependencies")
			if depsVal == nil || depsVal.Kind != manifest.KindSeq {
				continue
			}
			for _, dep := range depsVal.Seq {
				if dep.Get("version").String() != lastVersion {
					continue
				}
				dep.Set("dependencies", subDependencyManifest(subDeps))
				doc.Touch("dependencies")
			}
		}
	}

	if buildpackName == "hwc" {
		newVal := manifest.SeqValue(manifest.MapValue(
			manifest.Field{Key: "name", Value: manifest.Str("hwc")},
			manifest.Field{Key: "version", Value: manifest.Str(src.resourceVersion)},
		))
		if !reflect.DeepEqual(doc.Get("default_versions"), newVal) {
			doc.Set("default_versions", newVal)
		}
	}

	out, err := doc.Bytes()
	if err != nil {
		return nil, err
	}
	return &Result{
		Manifest:      out,
		ExtraFiles:    extraFiles,
		CommitMessage: commitMessage,
		Added:         added,
		Removed:       removed,
		Rebuilt:       allRebuilt,
	}, nil
}

func sourceFromValue(root *manifest.Value) sourceData {
	source := root.Get("source")
	versionNode := root.Get("version")
	var versionFilter *manifest.Value
	if source != nil {
		versionFilter = source.Get("version_filter")
	}
	return sourceData{
		sourceName:      source.Get("name").String(),
		resourceVersion: versionNode.Get("ref").String(),
		versionFilter:   versionFilter,
	}
}

func readBuild(path string) (*build, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	root, err := manifest.ParseYAMLValue(data)
	if err != nil {
		return nil, fmt.Errorf("parsing build %s: %w", path, err)
	}
	b := &build{}
	if v := root.Get("version"); v != nil && !v.IsNull() {
		b.version = v.String()
		b.hasVersion = true
	}
	if v := root.Get("url"); v != nil && !v.IsNull() {
		b.url = v.String()
		b.hasURL = true
	}
	if v := root.Get("sha256"); v != nil && !v.IsNull() {
		b.sha256 = v.String()
		b.hasSHA256 = true
	}
	source := root.Get("source")
	if source != nil {
		if v := source.Get("url"); v != nil && !v.IsNull() {
			b.sourceURL = v.String()
			b.hasSourceURL = true
		}
		if v := source.Get("sha256"); v != nil && !v.IsNull() {
			b.sourceSHA256 = v.String()
		}
	}
	subDeps := root.Get("sub_dependencies")
	if subDeps != nil && subDeps.Kind == manifest.KindMap {
		b.subDeps = subDeps
	}
	return b, nil
}

func maybeUpsertDeprecationDate(doc *manifest.Document, p Params, versionLine, manifestName string) error {
	if isNull(p.DeprecationDate) || isNull(p.DeprecationLink) || versionLine == "" || versionLine == "latest" {
		return nil
	}
	date, err := parseDeprecationDate(p.DeprecationDate)
	if err != nil {
		return fmt.Errorf("parsing deprecation date %q: %w", p.DeprecationDate, err)
	}
	entry := manifest.MapValue(
		manifest.Field{Key: "version_line", Value: manifest.Str(versionLine)},
		manifest.Field{Key: "name", Value: manifest.Str(manifestName)},
		manifest.Field{Key: "date", Value: manifest.TypedScalar(date.Format("2006-01-02"), "!!timestamp")},
		manifest.Field{Key: "link", Value: manifest.Str(p.DeprecationLink)},
	)
	if !isNull(p.DeprecationMatch) {
		entry.Set("match", manifest.Str(p.DeprecationMatch))
	}
	existing := doc.Get("dependency_deprecation_dates")
	var dates []*manifest.Value
	if existing != nil && existing.Kind == manifest.KindSeq {
		dates = append(dates, existing.Seq...)
	}
	filtered := dates[:0]
	for _, d := range dates {
		if d.Get("version_line").String() == versionLine && d.Get("name").String() == manifestName {
			continue
		}
		filtered = append(filtered, d)
	}
	filtered = append(filtered, entry)
	sort.SliceStable(filtered, func(i, j int) bool {
		if a, b := filtered[i].Get("name").String(), filtered[j].Get("name").String(); a != b {
			return a < b
		}
		return filtered[i].Get("version_line").String() < filtered[j].Get("version_line").String()
	})
	newVal := manifest.SeqValue(filtered...)
	if !reflect.DeepEqual(existing, newVal) {
		doc.Set("dependency_deprecation_dates", newVal)
	}
	return nil
}

// parseDeprecationDate accepts the common formats Ruby's Date.parse handles for
// task parameters, while still rejecting garbage.
func parseDeprecationDate(raw string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	layouts := []string{
		"2006-01-02",
		"2006-1-2",
		"2006/01/02",
		"2006/1/2",
		"Jan 2, 2006",
		"January 2, 2006",
		"2 Jan 2006",
		"2 January 2006",
		"20060102",
		time.RFC3339,
	}
	var lastErr error
	for _, layout := range layouts {
		t, err := time.Parse(layout, value)
		if err == nil {
			return t, nil
		}
		lastErr = err
	}
	return time.Time{}, lastErr
}

func dependencyList(v *manifest.Value) ([]*manifest.Value, error) {
	if v == nil || v.Kind == manifest.KindNull {
		return nil, nil
	}
	if v.Kind != manifest.KindSeq {
		return nil, fmt.Errorf("dependencies is not a list")
	}
	out := make([]*manifest.Value, len(v.Seq))
	copy(out, v.Seq)
	return out, nil
}

func versionsFor(deps []*manifest.Value, name string) []string {
	var out []string
	for _, d := range deps {
		if d.Get("name").String() == name {
			out = append(out, d.Get("version").String())
		}
	}
	return out
}

func stacksForVersion(deps []*manifest.Value, name, ver string) []string {
	var out []string
	for _, d := range deps {
		if d.Get("name").String() == name && d.Get("version").String() == ver {
			out = append(out, d.Get("cf_stacks").Strings()...)
		}
	}
	return out
}

func subtractUnique(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range a {
		if seen[s] || containsString(b, s) {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func sortVersions(items []string) []string {
	out := append([]string{}, items...)
	sort.SliceStable(out, func(i, j int) bool {
		return version.Compare(out[i], out[j]) < 0
	})
	return out
}

func sortedCopy(items []string) []string {
	out := append([]string{}, items...)
	sort.Strings(out)
	return out
}

func skipLinesFor(config *manifest.Value, sourceName string) map[string][]string {
	out := map[string][]string{}
	deps := config.Get("dependencies")
	if deps == nil {
		return out
	}
	skip := deps.Get(sourceName).Get("skip_lines")
	if skip == nil || skip.Kind != manifest.KindMap {
		return out
	}
	for _, f := range skip.Map {
		out[f.Key] = f.Value.Strings()
	}
	return out
}

func normalizeVersionLine(raw string) string {
	if isNull(raw) {
		return ""
	}
	return strings.ToLower(raw)
}

func isNull(v string) bool {
	return v == "" || strings.EqualFold(v, "null")
}

func scalarOrNull(s string, ok bool) *manifest.Value {
	if !ok {
		return manifest.Null()
	}
	return manifest.Str(s)
}

func containsString(items []string, s string) bool {
	for _, item := range items {
		if item == s {
			return true
		}
	}
	return false
}

func removeString(items []string, s string) []string {
	out := items[:0]
	for _, item := range items {
		if item != s {
			out = append(out, item)
		}
	}
	return out
}

func appendUnion(dst, src []string) []string {
	for _, s := range src {
		if !containsString(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}

// metadataVersion mirrors the Ruby task's quirky version handling:
// missing/null sub-dependency versions become an explicit nil version, while
// the empty string and the literal "nil" are omitted.
func metadataVersion(subDeps *manifest.Value, moduleName string) *manifest.Value {
	if subDeps == nil {
		return manifest.Null()
	}
	entry := subDeps.Get(moduleName)
	if entry == nil {
		return manifest.Null()
	}
	v := entry.Get("version")
	if v == nil || v.IsNull() {
		return manifest.Null()
	}
	if s := v.String(); s == "" || s == "nil" {
		return nil
	}
	return v.Clone()
}

func subDependencyMessages(subDeps *manifest.Value) string {
	if subDeps == nil || subDeps.Kind != manifest.KindMap {
		return ""
	}
	parts := make([]string, 0, len(subDeps.Map))
	for _, f := range subDeps.Map {
		parts = append(parts, f.Key+" "+f.Value.Get("version").String())
	}
	return strings.Join(parts, ", ")
}

func subDependencyManifest(subDeps *manifest.Value) *manifest.Value {
	var items []*manifest.Value
	if subDeps != nil && subDeps.Kind == manifest.KindMap {
		for _, f := range subDeps.Map {
			versionVal := f.Value.Get("version")
			source := f.Value.Get("source")
			entry := manifest.MapValue(
				manifest.Field{Key: "name", Value: manifest.Str(f.Key)},
				manifest.Field{Key: "version", Value: versionVal.Clone()},
				manifest.Field{Key: "source", Value: source.Get("url").Clone()},
				manifest.Field{Key: "source_sha256", Value: source.Get("sha256").Clone()},
			)
			items = append(items, entry)
		}
	}
	return manifest.SeqValue(items...)
}

const (
	phpModuleFetchTimeout  = 2 * time.Minute
	phpModuleFetchAttempts = 3
	phpModuleRetryDelay    = time.Second
)

func fetchPHPModules(url string) ([]string, error) {
	client := &http.Client{Timeout: phpModuleFetchTimeout}
	return fetchPHPModulesWithRetry(client, url, phpModuleFetchAttempts, phpModuleRetryDelay)
}

func fetchPHPModulesWithRetry(client *http.Client, url string, attempts int, retryDelay time.Duration) ([]string, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		modules, retryable, err := fetchPHPModulesOnce(client, url)
		if err == nil {
			return modules, nil
		}
		lastErr = err
		if !retryable || attempt == attempts {
			return nil, err
		}
		if retryDelay > 0 {
			time.Sleep(retryDelay)
		}
	}
	return nil, lastErr
}

func fetchPHPModulesOnce(client *http.Client, url string) ([]string, bool, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retryable := resp.StatusCode == http.StatusRequestTimeout ||
			resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode >= 500
		return nil, retryable, fmt.Errorf("fetching %s: status %s", url, resp.Status)
	}
	body := bufio.NewReader(resp.Body)
	header, err := body.Peek(2)
	if err != nil && err != io.EOF {
		return nil, true, err
	}
	var reader io.Reader = body
	if len(header) == 2 && header[0] == 0x1f && header[1] == 0x8b {
		gz, err := gzip.NewReader(body)
		if err != nil {
			retryable := !errors.Is(err, gzip.ErrHeader)
			return nil, retryable, fmt.Errorf("decompressing %s: %w", url, err)
		}
		defer gz.Close()
		reader = gz
	} else if strings.HasSuffix(strings.ToLower(url), ".gz") || strings.HasSuffix(strings.ToLower(url), ".tgz") {
		return nil, false, fmt.Errorf("decompressing %s: not gzip data", url)
	}
	modules, err := phpModulesFromTar(reader)
	if err != nil {
		return nil, true, err
	}
	return modules, false, nil
}

var phpModuleTarPattern = regexp.MustCompile(`^(?:\./)?lib/php/extensions/no-debug-non-zts-[^/]+/([^/]+)\.so$`)

func phpModulesFromTar(r io.Reader) ([]string, error) {
	tr := tar.NewReader(r)
	seen := map[string]bool{}
	var modules []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		m := phpModuleTarPattern.FindStringSubmatch(hdr.Name)
		if m == nil {
			continue
		}
		name := m[1]
		if name == "odbc" || name == "gnupg" || seen[name] {
			continue
		}
		seen[name] = true
		modules = append(modules, name)
	}
	sort.Strings(modules)
	return modules, nil
}
