package manifest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDocumentNoOpPreservesBytes(t *testing.T) {
	input := []byte("---\nlanguage: nodejs\nversion_lines:\n  mainline: 1.28.x\n  stable: 1.29.x\ndependency_deprecation_dates: \ndependencies:\n- name: node\n  version: 22.23.5\n  uri: https://example.com/node.tgz\n  sha256: '09edae1a0b362b67aae8495cdbf030a49e967bfee56ed4979a7cefd24b4db6b6'\n  cf_stacks:\n  - cflinuxfs4\n  - cflinuxfs5\n  source: https://example.com/src.tar.gz\n  source_sha256: 5ae198a2ec0513ea8b7ef28f71094c9a7931a44e4db17b1734d76fe958e0ff36\n")
	doc, err := ParseDocument(input)
	if err != nil {
		t.Fatal(err)
	}
	out, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(input) {
		t.Fatalf("no-op changed bytes:\n--- got ---\n%s\n--- want ---\n%s", out, input)
	}
}

func TestDocumentRendersChangedSectionsAndPreservesOthers(t *testing.T) {
	input := []byte("---\nlanguage: nodejs\ndefault_versions:\n- name: node\n  version: 22.x\ndependencies: []\npre_package: scripts/build.sh\n")
	doc, err := ParseDocument(input)
	if err != nil {
		t.Fatal(err)
	}
	deps := SeqValue(MapValue(
		Field{Key: "name", Value: Str("node")},
		Field{Key: "version", Value: Str("22.23.5")},
		Field{Key: "uri", Value: Str("https://example.com/node.tgz")},
		Field{Key: "sha256", Value: Str("09edae1a0b362b67aae8495cdbf030a49e967bfee56ed4979a7cefd24b4db6b6")},
		Field{Key: "cf_stacks", Value: SeqValue(Str("cflinuxfs4"), Str("cflinuxfs5"))},
	))
	doc.Set("dependencies", deps)
	out, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nlanguage: nodejs\ndefault_versions:\n- name: node\n  version: 22.x\ndependencies:\n- name: node\n  version: 22.23.5\n  uri: https://example.com/node.tgz\n  sha256: '09edae1a0b362b67aae8495cdbf030a49e967bfee56ed4979a7cefd24b4db6b6'\n  cf_stacks:\n  - cflinuxfs4\n  - cflinuxfs5\npre_package: scripts/build.sh\n"
	if string(out) != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", out, want)
	}
}

func TestDocumentIndentsMultilineScalarsByNesting(t *testing.T) {
	input := []byte("---\ndependencies: []\n")
	doc, err := ParseDocument(input)
	if err != nil {
		t.Fatal(err)
	}
	deps := SeqValue(MapValue(
		Field{Key: "name", Value: Str("node")},
		Field{Key: "description", Value: Str("line one\n\nline three")},
	))
	doc.Set("dependencies", deps)
	out, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := "---\ndependencies:\n- name: node\n  description: |-\n    line one\n\n    line three\n"
	if string(out) != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", out, want)
	}
}

// TestAgainstRealManifests runs when TEST_BUILDPACKS_DIR points at a sibling
// checkout of cloudfoundry/buildpacks.
func TestAgainstRealManifests(t *testing.T) {
	dir := os.Getenv("TEST_BUILDPACKS_DIR")
	if dir == "" {
		t.Skip("TEST_BUILDPACKS_DIR not set")
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*", "manifest.yml"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("no manifests found in %s: %v", dir, err)
	}
	for _, path := range matches {
		in, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ParseDocument(in)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out, err := doc.Bytes()
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if string(out) != string(in) {
			t.Errorf("%s: no-op changed bytes", path)
		}
	}
}
