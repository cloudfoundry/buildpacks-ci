package watchers

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/cloudfoundry/buildpacks-ci/depwatcher-go/pkg/base"
)

type PHPWatcher struct {
	client base.HTTPClient
}

type phpJSONRelease struct {
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
}

type phpVersionData struct {
	Source []phpJSONRelease `json:"source"`
}

func NewPHPWatcher(client base.HTTPClient) *PHPWatcher {
	return &PHPWatcher{client: client}
}

func (w *PHPWatcher) Check(versionFilter string) ([]base.Internal, error) {
	if versionFilter == "" {
		latestVersion, err := w.getLatestSupportedVersion()
		if err != nil {
			return nil, fmt.Errorf("getting latest supported version: %w", err)
		}
		versionFilter = latestVersion
	}

	parts := strings.Split(versionFilter, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("version_filter must be in format 'major.minor', got: %s", versionFilter)
	}

	major, minor := parts[0], parts[1]

	// Try php.net JSON API first: it is the authoritative upstream and is
	// updated at release time. php.watch (tried next) is a third-party
	// aggregator that lags php.net by hours on release day — and because it
	// always returns the historical versions, a non-empty-but-stale response
	// would short-circuit this check and hide a just-published release.
	versions, err := w.getReleasesFromJSON(major, minor)
	if err == nil && len(versions) > 0 {
		return w.sortAndDedupe(versions), nil
	}

	// Fallback to php.watch.
	phpwatchVersions, err := w.getReleasesFromPHPWatch(major, minor)
	if err == nil && len(phpwatchVersions) > 0 {
		return w.sortAndDedupe(phpwatchVersions), nil
	}

	// Final fallback to php.net HTML scraping
	versions, err = w.getReleasesFromHTML()
	if err != nil {
		return nil, err
	}

	var filtered []base.Internal
	for _, v := range versions {
		vParts := strings.Split(v.Ref, ".")
		if len(vParts) >= 2 && vParts[0] == major && vParts[1] == minor {
			filtered = append(filtered, v)
		}
	}

	return w.sortAndDedupe(filtered), nil
}

func (w *PHPWatcher) In(ref string) (base.Release, error) {
	url := fmt.Sprintf("https://php.net/distributions/php-%s.tar.gz", ref)

	parts := strings.Split(ref, ".")
	if len(parts) < 2 {
		return base.Release{}, fmt.Errorf("invalid version format: %s", ref)
	}
	major, minor := parts[0], parts[1]

	sha256, err := w.getSHA256FromJSON(ref, major, minor)
	if err == nil && sha256 != "" {
		return base.Release{
			Ref:    ref,
			URL:    url,
			SHA256: sha256,
		}, nil
	}

	sha256, err = base.GetSHA256(w.client, url)
	if err != nil {
		return base.Release{}, fmt.Errorf("calculating SHA256: %w", err)
	}

	return base.Release{
		Ref:    ref,
		URL:    url,
		SHA256: sha256,
	}, nil
}

func (w *PHPWatcher) getReleasesFromPHPWatch(major, minor string) ([]base.Internal, error) {
	url := fmt.Sprintf("https://php.watch/versions/%s.%s/releases.xml", major, minor)
	resp, err := w.client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	body := string(bodyBytes)
	titleRegex := regexp.MustCompile(`<title>PHP (\d+\.\d+\.\d+)</title>`)
	matches := titleRegex.FindAllStringSubmatch(body, -1)

	var versions []base.Internal
	for _, match := range matches {
		if len(match) > 1 {
			version := match[1]
			if !strings.Contains(version, "alpha") && !strings.Contains(version, "beta") && !strings.Contains(version, "RC") {
				versions = append(versions, base.Internal{Ref: version})
			}
		}
	}

	return versions, nil
}

func (w *PHPWatcher) getLatestSupportedVersion() (string, error) {
	versions, err := w.getReleasesFromHTML()
	if err != nil {
		return "", err
	}

	if len(versions) == 0 {
		return "", fmt.Errorf("no PHP versions found")
	}

	sorted := w.sortAndDedupe(versions)
	latest := sorted[len(sorted)-1]
	parts := strings.Split(latest.Ref, ".")
	if len(parts) < 2 {
		return "", fmt.Errorf("invalid version format: %s", latest.Ref)
	}

	return fmt.Sprintf("%s.%s", parts[0], parts[1]), nil
}

// phpReleasesURL adds a timestamp, because php.net's CDN caches each URL for up
// to 30 days and would hide releases published since then.
func phpReleasesURL(major, minor string) string {
	return fmt.Sprintf("https://www.php.net/releases/index.php?json&version=%s.%s&max=1000&t=%d", major, minor, time.Now().Unix())
}

func (w *PHPWatcher) getReleasesFromJSON(major, minor string) ([]base.Internal, error) {
	url := phpReleasesURL(major, minor)
	resp, err := w.client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("fetching PHP releases JSON: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	var data map[string]phpVersionData
	if err := json.Unmarshal(bodyBytes, &data); err != nil {
		return nil, fmt.Errorf("decoding JSON: %w", err)
	}

	var versions []base.Internal
	for version := range data {
		if !strings.Contains(version, "alpha") && !strings.Contains(version, "beta") && !strings.Contains(version, "RC") {
			versions = append(versions, base.Internal{Ref: version})
		}
	}

	return versions, nil
}

func (w *PHPWatcher) getSHA256FromJSON(ref, major, minor string) (string, error) {
	url := phpReleasesURL(major, minor)
	resp, err := w.client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var data map[string]phpVersionData
	if err := json.Unmarshal(bodyBytes, &data); err != nil {
		return "", err
	}

	versionData, ok := data[ref]
	if !ok {
		return "", fmt.Errorf("version %s not found", ref)
	}

	filename := fmt.Sprintf("php-%s.tar.gz", ref)
	for _, source := range versionData.Source {
		if source.Filename == filename {
			return source.SHA256, nil
		}
	}

	return "", fmt.Errorf("tar.gz source not found for version %s", ref)
}

func (w *PHPWatcher) getReleasesFromHTML() ([]base.Internal, error) {
	resp, err := w.client.Get("https://secure.php.net/releases/")
	if err != nil {
		return nil, fmt.Errorf("fetching releases page: %w", err)
	}
	defer resp.Body.Close()

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("parsing HTML: %w", err)
	}

	versionRegex := regexp.MustCompile(`^(\d+\.\d+\.\d+)`)
	var versions []base.Internal

	doc.Find("h2").Each(func(i int, s *goquery.Selection) {
		text := strings.TrimSpace(s.Text())
		matches := versionRegex.FindStringSubmatch(text)
		if len(matches) > 1 {
			version := matches[1]
			versions = append(versions, base.Internal{Ref: version})
		}
	})

	return versions, nil
}

func (w *PHPWatcher) sortAndDedupe(versions []base.Internal) []base.Internal {
	seen := make(map[string]bool)
	var unique []base.Internal

	for _, v := range versions {
		if !seen[v.Ref] {
			seen[v.Ref] = true
			unique = append(unique, v)
		}
	}

	return base.SortVersions(unique)
}
