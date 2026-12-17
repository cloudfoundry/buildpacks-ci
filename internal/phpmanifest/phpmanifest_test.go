package phpmanifest

import (
	"testing"

	"github.com/cloudfoundry/buildpacks-ci/internal/manifest"
)

func defaultsValue(t *testing.T, yaml string) *manifest.Value {
	t.Helper()
	v, err := manifest.ParseYAMLValue([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func defaultVersions(v *manifest.Value) []string {
	var out []string
	for _, entry := range v.Get("default_versions").Seq {
		out = append(out, entry.Get("name").String()+"="+entry.Get("version").String())
	}
	return out
}

func TestUpdateDefaultsNonNginx(t *testing.T) {
	doc := defaultsValue(t, "default_versions:\n- name: php\n  version: 8.4.x\n- name: composer\n  version: 2.8.x\n")
	if !UpdateDefaults(doc, "php", "8.5.1") {
		t.Fatal("expected change")
	}
	got := defaultVersions(doc)
	want := []string{"php=8.5.1", "composer=2.8.x"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("defaults = %v, want %v", got, want)
	}
}

func TestUpdateDefaultsNginxOnlyMainline(t *testing.T) {
	doc := defaultsValue(t, "default_versions:\n- name: nginx\n  version: 1.28.x\n")
	if UpdateDefaults(doc, "nginx", "1.28.1") {
		t.Fatal("even minor should not update nginx default")
	}
	if got := defaultVersions(doc); got[0] != "nginx=1.28.x" {
		t.Fatalf("defaults = %v", got)
	}
	if !UpdateDefaults(doc, "nginx", "1.29.2") {
		t.Fatal("odd minor should update nginx default")
	}
	if got := defaultVersions(doc); got[0] != "nginx=1.29.2" {
		t.Fatalf("defaults = %v", got)
	}
}

func TestUpdateDefaultsNoMatch(t *testing.T) {
	doc := defaultsValue(t, "default_versions:\n- name: php\n  version: 8.4.x\n")
	if UpdateDefaults(doc, "nginx", "1.29.2") {
		t.Fatal("unexpected change")
	}
	if UpdateDefaults(doc, "php", "8.5.0") != true {
		t.Fatal("expected php change")
	}
	empty := defaultsValue(t, "language: php\n")
	if UpdateDefaults(empty, "php", "8.5.0") {
		t.Fatal("unexpected change on missing defaults")
	}
}
