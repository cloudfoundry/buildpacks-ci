package dependencies

import (
	"math/rand"
	"reflect"
	"testing"

	"github.com/cloudfoundry/buildpacks-ci/internal/manifest"
)

func makeDep(name, version string, stacks ...string) *manifest.Value {
	uriSuffix := stacks[0]
	if len(stacks) > 1 {
		uriSuffix = "any-stack"
	}
	cfStacks := make([]*manifest.Value, len(stacks))
	for i, s := range stacks {
		cfStacks[i] = manifest.Str(s)
	}
	return manifest.MapValue(
		manifest.Field{Key: "name", Value: manifest.Str(name)},
		manifest.Field{Key: "version", Value: manifest.Str(version)},
		manifest.Field{Key: "uri", Value: manifest.Str("https://buildpacks.cloudfoundry.org/dependencies/" + name + "/" + name + "_" + version + "_linux_noarch_" + uriSuffix + "_abc12345.tgz")},
		manifest.Field{Key: "sha256", Value: manifest.Str("abc12345abc12345abc12345abc12345abc12345abc12345abc12345abc12345")},
		manifest.Field{Key: "cf_stacks", Value: manifest.SeqValue(cfStacks...)},
		manifest.Field{Key: "source", Value: manifest.Str("https://example.com/" + name + "-" + version + ".tar.gz")},
		manifest.Field{Key: "source_sha256", Value: manifest.Str("def67890def67890def67890def67890def67890def67890def67890def67890")},
	)
}

func withFields(dep *manifest.Value, fields ...manifest.Field) *manifest.Value {
	for _, f := range fields {
		dep.Set(f.Key, f.Value)
	}
	return dep
}

func strField(key, value string) manifest.Field {
	return manifest.Field{Key: key, Value: manifest.Str(value)}
}

func switchDeps(t *testing.T, newDep *manifest.Value, existing []*manifest.Value, line, strategy string, latest []*manifest.Value) []*manifest.Value {
	t.Helper()
	d, err := New(newDep, line, strategy, existing, latest)
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.Switch()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func versions(deps []*manifest.Value) []string {
	out := make([]string, len(deps))
	for i, d := range deps {
		out[i] = versionOf(d)
	}
	return out
}

func entriesFor(deps []*manifest.Value, name, version string) []*manifest.Value {
	var out []*manifest.Value
	for _, d := range deps {
		if nameOf(d) == name && versionOf(d) == version {
			out = append(out, d)
		}
	}
	return out
}

func stacksEqual(a []string, b ...string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		if seen[s] == 0 {
			return false
		}
		seen[s]--
	}
	return true
}

func TestAnyStackStackEvolutionHeals(t *testing.T) {
	existing := withFields(makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs3"),
		strField("uri", "https://buildpacks.cloudfoundry.org/dependencies/yarn/yarn_1.22.22_linux_noarch_any-stack_4911d0a6.tgz"))
	newDep := withFields(makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs5"),
		strField("uri", "https://buildpacks.cloudfoundry.org/dependencies/yarn/yarn_1.22.22_linux_noarch_any-stack_df064301.tgz"))
	out := switchDeps(t, newDep, []*manifest.Value{existing}, "", "", nil)
	entries := entriesFor(out, "yarn", "1.22.22")
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if got := stacksOf(entries[0]); !stacksEqual(got, "cflinuxfs4", "cflinuxfs5") {
		t.Fatalf("stacks = %v", got)
	}
	if uriOf(entries[0]) != uriOf(newDep) {
		t.Fatalf("uri = %s, want %s", uriOf(entries[0]), uriOf(newDep))
	}
}

func TestAnyStackRebuildReplacesURIAndSHA(t *testing.T) {
	existing := makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs5")
	newDep := withFields(makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs5"),
		strField("uri", "https://example.com/new.tgz"), strField("sha256", "newsha"),
	)
	out := switchDeps(t, newDep, []*manifest.Value{existing}, "", "", nil)
	if len(out) != 1 {
		t.Fatalf("len = %d", len(out))
	}
	if uriOf(out[0]) != "https://example.com/new.tgz" || out[0].Get("sha256").String() != "newsha" {
		t.Fatalf("rebuild did not replace uri/sha")
	}
}

func TestAnyStackKeepLatestReleased(t *testing.T) {
	v1 := makeDep("yarn", "1.22.20", "cflinuxfs4", "cflinuxfs3")
	v2 := makeDep("yarn", "1.22.21", "cflinuxfs4", "cflinuxfs3")
	newDep := makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs5")
	out := switchDeps(t, newDep, []*manifest.Value{v1, v2}, "", "keep_latest_released", []*manifest.Value{v2})
	got := versions(out)
	want := []string{"1.22.21", "1.22.22"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("versions = %v, want %v", got, want)
	}
}

func TestStackSpecificKeepLatestReleasedTwoStacks(t *testing.T) {
	releasedFS4 := makeDep("ruby", "3.3.10", "cflinuxfs4")
	releasedFS5 := makeDep("ruby", "3.3.11", "cflinuxfs5")
	unreleasedFS4 := makeDep("ruby", "3.3.11", "cflinuxfs4")
	latest := []*manifest.Value{releasedFS4, releasedFS5}
	for _, order := range [][]string{{"cflinuxfs4", "cflinuxfs5"}, {"cflinuxfs5", "cflinuxfs4"}} {
		deps := append(append([]*manifest.Value{}, latest...), unreleasedFS4)
		for _, stack := range order {
			deps = switchDeps(t, makeDep("ruby", "3.3.12", stack), deps, "minor", "keep_latest_released", latest)
		}
		if len(deps) != 4 {
			t.Fatalf("order %v: got %d entries, want 4", order, len(deps))
		}
		for _, want := range append(latest, makeDep("ruby", "3.3.12", "cflinuxfs4"), makeDep("ruby", "3.3.12", "cflinuxfs5")) {
			found := false
			for _, d := range deps {
				if nameOf(d) == nameOf(want) && versionOf(d) == versionOf(want) && reflect.DeepEqual(stacksOf(d), stacksOf(want)) {
					found = true
				}
			}
			if !found {
				t.Fatalf("order %v: missing %s %v", order, versionOf(want), stacksOf(want))
			}
		}
	}
}

func TestStackSpecificAddNewStackAndRebuild(t *testing.T) {
	fs3 := makeDep("node", "22.22.0", "cflinuxfs3")
	fs4 := makeDep("node", "22.22.0", "cflinuxfs4")
	fs5 := makeDep("node", "22.22.0", "cflinuxfs5")
	out := switchDeps(t, fs5, []*manifest.Value{fs3, fs4}, "minor", "", nil)
	if len(entriesFor(out, "node", "22.22.0")) != 3 {
		t.Fatalf("want 3 entries, got %v", versions(out))
	}
	newFS4 := withFields(makeDep("node", "22.22.0", "cflinuxfs4"), strField("uri", "https://example.com/new-fs4.tgz"))
	out = switchDeps(t, newFS4, []*manifest.Value{fs4, fs5}, "minor", "", nil)
	entries := entriesFor(out, "node", "22.22.0")
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	for _, e := range entries {
		if stacksEqual(stacksOf(e), "cflinuxfs4") && uriOf(e) != "https://example.com/new-fs4.tgz" {
			t.Fatal("fs4 not replaced")
		}
		if stacksEqual(stacksOf(e), "cflinuxfs5") && uriOf(e) != uriOf(fs5) {
			t.Fatal("fs5 modified")
		}
	}
}

func TestStackSpecificRaceAndIdempotency(t *testing.T) {
	fs4 := makeDep("node", "22.22.0", "cflinuxfs4")
	fs5 := makeDep("node", "22.22.0", "cflinuxfs5")
	out := switchDeps(t, fs5, []*manifest.Value{fs4}, "minor", "", nil)
	if len(entriesFor(out, "node", "22.22.0")) != 2 {
		t.Fatalf("race produced %d entries", len(entriesFor(out, "node", "22.22.0")))
	}
	out = switchDeps(t, fs5, []*manifest.Value{fs4, fs5}, "minor", "", nil)
	if len(entriesFor(out, "node", "22.22.0")) != 2 {
		t.Fatalf("idempotent run produced %d entries", len(entriesFor(out, "node", "22.22.0")))
	}
}

func TestTwoIterationLoop(t *testing.T) {
	for _, line := range []string{"", "major", "minor"} {
		oldVersion, newVersion := "22.21.0", "22.22.0"
		if line == "minor" {
			oldVersion, newVersion = "3.12.8", "3.12.9"
		}
		name := "python"
		oldFS4 := makeDep(name, oldVersion, "cflinuxfs4")
		oldFS5 := makeDep(name, oldVersion, "cflinuxfs5")
		newFS4 := makeDep(name, newVersion, "cflinuxfs4")
		newFS5 := makeDep(name, newVersion, "cflinuxfs5")
		after1 := switchDeps(t, newFS4, []*manifest.Value{oldFS4, oldFS5}, line, "", nil)
		after2 := switchDeps(t, newFS5, after1, line, "", nil)
		if len(entriesFor(after2, name, oldVersion)) != 0 {
			t.Fatalf("line %q: old version retained: %v", line, versions(after2))
		}
		entries := entriesFor(after2, name, newVersion)
		if len(entries) != 2 || uriOf(entries[0]) != uriOf(newFS4) && uriOf(entries[0]) != uriOf(newFS5) {
			t.Fatalf("line %q: unexpected entries %v", line, versions(after2))
		}
	}
}

func TestSapMachineFourthField(t *testing.T) {
	existing := makeDep("sapmachine", "17.0.20", "cflinuxfs4", "cflinuxfs5")
	newDep := makeDep("sapmachine", "17.0.20.1", "cflinuxfs4", "cflinuxfs5")
	out := switchDeps(t, newDep, []*manifest.Value{existing}, "minor", "", nil)
	if got := versions(out); !reflect.DeepEqual(got, []string{"17.0.20.1"}) {
		t.Fatalf("versions = %v", got)
	}
}

func TestJEP322BuildOrderingPerDependency(t *testing.T) {
	cases := []struct {
		name            string
		newVersion, old string
		want            string
	}{
		{"openjdk", "21.0.12.1+1", "21.0.12+10", "21.0.12.1+1"},
		{"openjdk", "21.0.12+11", "21.0.12+10", "21.0.12+11"},
		{"zulu", "21.0.12+10", "21.0.12+9", "21.0.12+10"},
		{"sapmachine", "21.0.12+9", "21.0.12+10", "21.0.12+10"},
		{"openjdk", "21.0.12+0", "21.0.12", "21.0.12+0"},
		{"openjdk", "21.0.12", "21.0.12+0", "21.0.12+0"},
		{"node", "1.2.3+11", "1.2.3+10", "1.2.3+11"},
		{"node", "1.2.3+0", "1.2.3", "1.2.3+0"},
		{"openresty", "1.29.2.3+1", "1.29.2.3+0", "1.29.2.3+1"},
		{"jruby", "9.4.14.0", "9.4.14", "9.4.14.0"},
		{"openresty", "1.29.2", "1.29.2.3", "1.29.2.3"},
		{"newrelic", "10.21.0.11", "10.21.0", "10.21.0.11"},
		{"appdynamics", "25.5.0-1372", "25.5.0-1371", "25.5.0-1372"},
		{"openjdk", "21.0.12+10b", "21.0.12+9", "21.0.12+9"},
		{"openjdk", "21.0.12.1+2", "21.0.12.1+1", "21.0.12.1+2"},
		{"openjdk", "21.0.12.1+10", "21.0.12.1+9", "21.0.12.1+10"},
		{"openjdk", "21.0.12.1+1", "21.0.12.1+2", "21.0.12.1+2"},
		{"sapmachine", "21.0.10.0.1", "21.0.10", "21.0.10.0.1"},
		{"sapmachine", "21.0.10.1", "21.0.10.0.1", "21.0.10.1"},
		{"sapmachine", "21.0.10.0.1", "21.0.10.1", "21.0.10.1"},
		{"sapmachine", "21.0.10.0.10", "21.0.10.0.9", "21.0.10.0.10"},
		{"openjdk", "21.0.12.1+0", "21.0.12.1", "21.0.12.1+0"},
		{"openjdk", "21.0.12.1", "21.0.12.1+0", "21.0.12.1+0"},
	}
	for _, tc := range cases {
		existing := makeDep(tc.name, tc.old, "cflinuxfs4", "cflinuxfs5")
		newDep := makeDep(tc.name, tc.newVersion, "cflinuxfs4", "cflinuxfs5")
		out := switchDeps(t, newDep, []*manifest.Value{existing}, "major", "", nil)
		if got := versions(out); len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s %s vs %s: got %v, want [%s]", tc.name, tc.newVersion, tc.old, got, tc.want)
		}
	}
}

func TestLibericaReleaseSequence(t *testing.T) {
	manifestDeps := []*manifest.Value{
		makeDep("openjdk", "17.0.20+10", "cflinuxfs4", "cflinuxfs5"),
		makeDep("openjdk", "21.0.11+11", "cflinuxfs4", "cflinuxfs5"),
	}
	seq := [][2]string{
		{"21.0.12+10", "21.0.12+10"},
		{"21.0.12+11", "21.0.12+11"},
		{"21.0.12.1+1", "21.0.12.1+1"},
		{"21.0.12+12", "21.0.12.1+1"},
		{"21.0.12.1+2", "21.0.12.1+2"},
		{"21.0.13+7", "21.0.13+7"},
	}
	for _, step := range seq {
		manifestDeps = switchDeps(t, makeDep("openjdk", step[0], "cflinuxfs4", "cflinuxfs5"), manifestDeps, "major", "remove_all", nil)
		got := versions(manifestDeps)
		if len(got) != 2 || got[0] != "17.0.20+10" || got[1] != step[1] {
			t.Fatalf("after %s: versions = %v, want [17.0.20+10 %s]", step[0], got, step[1])
		}
	}
}

func TestSortingAndLatestReleased(t *testing.T) {
	existing := []*manifest.Value{
		makeDep("openjdk", "21.0.12.1+1", "cflinuxfs4", "cflinuxfs5"),
		makeDep("openjdk", "21.0.12+11", "cflinuxfs4", "cflinuxfs5"),
		makeDep("openjdk", "21.0.12.1", "cflinuxfs4", "cflinuxfs5"),
	}
	newDep := makeDep("openjdk", "21.0.12+10", "cflinuxfs4", "cflinuxfs5")
	out := switchDeps(t, newDep, existing, "major", "keep_all", nil)
	want := []string{"21.0.12+10", "21.0.12+11", "21.0.12.1", "21.0.12.1+1"}
	if got := versions(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted = %v, want %v", got, want)
	}

	released := []*manifest.Value{
		makeDep("openjdk", "21.0.12+10", "cflinuxfs4", "cflinuxfs5"),
		makeDep("openjdk", "21.0.12.1+1", "cflinuxfs4", "cflinuxfs5"),
		makeDep("openjdk", "21.0.12+12", "cflinuxfs4", "cflinuxfs5"),
	}
	out = switchDeps(t, makeDep("openjdk", "21.0.13+7", "cflinuxfs4", "cflinuxfs5"), nil, "major", "keep_latest_released", released)
	if got, want := versions(out), []string{"21.0.12.1+1", "21.0.13+7"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("latest released = %v, want %v", got, want)
	}
}

func TestAnyStackSkipLogic(t *testing.T) {
	version := "2025.9.191"
	oldVersion := "2025.9"
	anyStack := makeDep("your-kit-profiler", version, "cflinuxfs4", "cflinuxfs5")
	fs4 := makeDep("your-kit-profiler", version, "cflinuxfs4")
	fs5 := makeDep("your-kit-profiler", version, "cflinuxfs5")
	starting := []*manifest.Value{
		makeDep("your-kit-profiler", oldVersion, "cflinuxfs4"),
		fs4,
		fs5,
	}
	anyStackExists := true
	deps := starting
	for _, dep := range []*manifest.Value{anyStack, fs4, fs5} {
		if anyStackExists && !reflect.DeepEqual(stacksOf(dep), []string{"cflinuxfs4", "cflinuxfs5"}) {
			continue
		}
		deps = switchDeps(t, dep, deps, "", "", nil)
	}
	if n := len(entriesFor(deps, "your-kit-profiler", version)); n != 1 {
		t.Fatalf("got %d entries for %s", n, version)
	}
}

func TestGeneralInvariants(t *testing.T) {
	existing := []*manifest.Value{
		makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs3"),
		makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs5"),
	}
	newDep := makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs5")
	out := switchDeps(t, newDep, existing, "", "", nil)
	tuples := map[string]int{}
	for _, d := range out {
		key := nameOf(d) + "|" + versionOf(d) + "|" + stringsJoined(stacksOf(d))
		tuples[key]++
		if tuples[key] > 1 {
			t.Fatalf("duplicate invariant violated: %s", key)
		}
	}

	deps := []*manifest.Value{
		makeDep("yarn", "1.22.20", "cflinuxfs4"),
		makeDep("yarn", "1.22.22", "cflinuxfs4"),
	}
	out = switchDeps(t, makeDep("yarn", "1.22.23", "cflinuxfs4", "cflinuxfs5"), deps, "", "keep_all", nil)
	if got, want := versions(out), []string{"1.22.20", "1.22.22", "1.22.23"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sort invariant: %v", got)
	}

	nodeEntry := makeDep("node", "22.22.0", "cflinuxfs4")
	yarnEntry := makeDep("yarn", "1.22.22", "cflinuxfs4", "cflinuxfs3")
	out = switchDeps(t, newDep, []*manifest.Value{nodeEntry, yarnEntry}, "", "", nil)
	if got := entriesFor(out, "node", "22.22.0"); len(got) != 1 || uriOf(got[0]) != uriOf(nodeEntry) {
		t.Fatal("other dependency modified")
	}
}

func stringsJoined(items []string) string {
	out := ""
	for i, item := range items {
		if i > 0 {
			out += "|"
		}
		out += item
	}
	return out
}

func TestUnknownVersionLineErrors(t *testing.T) {
	_, err := New(makeDep("node", "22.0.0", "cflinuxfs4"), "bogus", "", nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
}

// Ensure ordering never depends on input order for equal keys.
func TestDeterministicOrderForEqualKeys(t *testing.T) {
	deps := []*manifest.Value{makeDep("node", "22.0.0", "cflinuxfs5"), makeDep("node", "22.0.0", "cflinuxfs4")}
	for i := 0; i < 5; i++ {
		shuffled := append([]*manifest.Value{}, deps...)
		rand.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if err := sortDependencies(shuffled); err != nil {
			t.Fatal(err)
		}
		if got := stacksOf(shuffled[0]); !reflect.DeepEqual(got, []string{"cflinuxfs4"}) {
			t.Fatalf("unexpected stack order: %v", got)
		}
	}
}
