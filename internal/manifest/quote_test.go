package manifest

import (
	"testing"
)

func TestPsychScalarQuoting(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"1.0", "'1.0'"},
		{"9999", "'9999'"},
		{"80", "'80'"},
		{"009a3476", "'009a3476'"},
		{"080131abc", "'080131abc'"},
		{"0e283b38319819cc3710a5cd816b1a09451c2ff8596c6e2df26f7fd2e477f8bc", "0e283b38319819cc3710a5cd816b1a09451c2ff8596c6e2df26f7fd2e477f8bc"},
		{"001773d9bd53fbd27a25efd42aa6a9693ebfe500998ca9bec635e9b6ee79bc91", "001773d9bd53fbd27a25efd42aa6a9693ebfe500998ca9bec635e9b6ee79bc91"},
		{"0.8.x", "0.8.x"},
		{"22.23.5", "22.23.5"},
		{"1.27.1.2", "1.27.1.2"},
		{"2026-10-04", "'2026-10-04'"},
		{"null", "'null'"},
		{"true", "'true'"},
		{"yes", "'yes'"},
		{"y", `"y"`},
		{"Y", `"Y"`},
		{"~", `"~"`},
		{"-foo", `"-foo"`},
		{"$1", `"$1"`},
		{"8.2.\\d+", `8.2.\d+`},
		{"([^\\/]*)_(\\d+\\.\\d+)", `"([^\\/]*)_(\\d+\\.\\d+)"`},
		{"https://example.com/a%2Bb", "https://example.com/a%2Bb"},
		{"https://example.com/a?b=c", "https://example.com/a?b=c"},
		{"https://example.com/a#b", "https://example.com/a#b"},
		{"foo#bar", "foo#bar"},
		{"foo #bar", "'foo #bar'"},
		{"foo:bar", "foo:bar"},
		{"foo: bar", "'foo: bar'"},
		{"foo:", "'foo:'"},
		{"foo ", "'foo '"},
		{" foo", `" foo"`},
		{"it's", "it's"},
		{"foo\"bar", "foo\"bar"},
		{"\"quoted\"", "'\"quoted\"'"},
		{"[\"curl\"]", "'[\"curl\"]'"},
		{"{\"a\": 1}", "'{\"a\": 1}'"},
		{"-foo\"bar", "-foo\"bar"},
		{"- foo\"bar", "'- foo\"bar'"},
		{"#foo\"bar", "'#foo\"bar'"},
		{"'foo\"bar", "'''foo\"bar'"},
		{"@foo\"bar", "'@foo\"bar'"},
		{"foo: bar's", "'foo: bar''s'"},
		{"<<", "'<<'"},
		{"", "''"},
	}
	for _, tc := range cases {
		if got := quoteString(tc.input, 0); got != tc.want {
			t.Errorf("quoteString(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestPsychScalarQuotingWhenQuotingNeededWithQuotes(t *testing.T) {
	// A string containing a single quote that also needs quoting uses YAML
	// single-quote escaping rather than double quotes.
	if got := quoteString("foo: bar's", 0); got != "'foo: bar''s'" {
		t.Fatalf("got %q", got)
	}
}

func TestDuplicateMappingKeysMatchPsych(t *testing.T) {
	input := []byte("dependency:\n- name: openresty\n  version: 1.27.1.2\n  version: 1.29.2.1\n  uri: old\n  uri: new\n")
	doc, err := ParseDocument(input)
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Root()
	deps := root.Get("dependency").Seq[0]
	if got := deps.Get("version").String(); got != "1.29.2.1" {
		t.Fatalf("version = %q", got)
	}
	if got := deps.Get("uri").String(); got != "new" {
		t.Fatalf("uri = %q", got)
	}
	doc.Touch("dependency")
	out, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := "dependency:\n- name: openresty\n  version: 1.29.2.1\n  uri: new\n"
	if string(out) != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", out, want)
	}
}

func TestDocumentKeepsUntouchedBlocksByteFaithful(t *testing.T) {
	input := []byte("---\nlanguage: nginx\nversion_lines:\n  mainline: 1.28.x\n  stable: 1.29.x\ndependency_deprecation_dates: \ndependencies:\n- name: nginx\n  version: 1.28.0\n  cf_stacks:\n  - cflinuxfs4\n")
	doc, err := ParseDocument(input)
	if err != nil {
		t.Fatal(err)
	}
	doc.Touch("version_lines")
	out, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// The untouched null scalar with its trailing space and the dependencies
	// block must remain byte-for-byte identical.
	wantPreamble := "---\nlanguage: nginx\n"
	if string(out[:len(wantPreamble)]) != wantPreamble {
		t.Fatalf("preamble changed: %q", out[:len(wantPreamble)])
	}
	if !contains(string(out), "dependency_deprecation_dates: \n") {
		t.Fatalf("untouched block changed:\n%s", out)
	}
	if !contains(string(out), "  cf_stacks:\n  - cflinuxfs4\n") {
		t.Fatalf("untouched dependencies block changed:\n%s", out)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
