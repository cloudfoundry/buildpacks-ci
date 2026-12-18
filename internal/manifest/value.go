package manifest

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Kind identifies the YAML shape of a Value.
type Kind int

const (
	KindNull Kind = iota
	KindScalar
	KindSeq
	KindMap
)

// Field is a key/value pair in a mapping. Maps keep insertion order so that
// rewritten sections match the order of the original manifest.
type Field struct {
	Key   string
	Value *Value
}

// Value is a small ordered YAML value tree. It keeps the parsed scalar tag so
// that non-string values (dates, numbers, booleans) render the same way Ruby's
// Psych does.
type Value struct {
	Kind   Kind
	Scalar string
	Tag    string
	Seq    []*Value
	Map    []Field
}

// Str returns a string scalar.
func Str(s string) *Value {
	return &Value{Kind: KindScalar, Scalar: s, Tag: "!!str"}
}

// TypedScalar returns a scalar with an explicit YAML tag (for example
// "!!timestamp" for dates).
func TypedScalar(s, tag string) *Value {
	return &Value{Kind: KindScalar, Scalar: s, Tag: tag}
}

// Null returns a YAML null value.
func Null() *Value {
	return &Value{Kind: KindNull, Tag: "!!null"}
}

// MapValue returns a mapping from alternating key/value pairs.
func MapValue(fields ...Field) *Value {
	v := &Value{Kind: KindMap}
	v.Map = append(v.Map, fields...)
	return v
}

// SeqValue returns a sequence of values.
func SeqValue(items ...*Value) *Value {
	v := &Value{Kind: KindSeq}
	v.Seq = append(v.Seq, items...)
	return v
}

// Get returns the mapping value for key, or nil if key is absent or the value
// is not a mapping.
func (v *Value) Get(key string) *Value {
	if v == nil || v.Kind != KindMap {
		return nil
	}
	for _, f := range v.Map {
		if f.Key == key {
			return f.Value
		}
	}
	return nil
}

// Set replaces an existing key in place or appends a new key.
func (v *Value) Set(key string, value *Value) {
	if v.Kind != KindMap {
		panic("manifest: Set called on non-map value")
	}
	for i := range v.Map {
		if v.Map[i].Key == key {
			v.Map[i].Value = value
			return
		}
	}
	v.Map = append(v.Map, Field{Key: key, Value: value})
}

// Delete removes a key from a mapping and reports whether it existed.
func (v *Value) Delete(key string) bool {
	if v == nil || v.Kind != KindMap {
		return false
	}
	for i := range v.Map {
		if v.Map[i].Key == key {
			v.Map = append(v.Map[:i], v.Map[i+1:]...)
			return true
		}
	}
	return false
}

// String returns the scalar text, or "" for null or non-scalar values.
func (v *Value) String() string {
	if v == nil || v.Kind != KindScalar {
		return ""
	}
	return v.Scalar
}

// IsNull reports whether the value is null or absent.
func (v *Value) IsNull() bool {
	return v == nil || v.Kind == KindNull
}

// Strings returns the scalar elements of a sequence, ignoring null/non-scalars.
func (v *Value) Strings() []string {
	if v == nil || v.Kind != KindSeq {
		return nil
	}
	out := make([]string, 0, len(v.Seq))
	for _, item := range v.Seq {
		if item != nil && item.Kind == KindScalar {
			out = append(out, item.Scalar)
		}
	}
	return out
}

// Clone makes a shallow copy of a value tree.
func (v *Value) Clone() *Value {
	if v == nil {
		return nil
	}
	c := *v
	if v.Kind == KindSeq {
		c.Seq = make([]*Value, len(v.Seq))
		for i, item := range v.Seq {
			c.Seq[i] = item.Clone()
		}
	}
	if v.Kind == KindMap {
		c.Map = make([]Field, len(v.Map))
		for i, f := range v.Map {
			c.Map[i] = Field{Key: f.Key, Value: f.Value.Clone()}
		}
	}
	return &c
}

// ParseYAMLValue parses a YAML document into a Value tree.
func ParseYAMLValue(data []byte) (*Value, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return nil, err
	}
	if node.Kind == 0 {
		return Null(), nil
	}
	return valueFromNode(&node)
}

func valueFromNode(node *yaml.Node) (*Value, error) {
	if node == nil {
		return Null(), nil
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return Null(), nil
		}
		return valueFromNode(node.Content[0])
	case yaml.MappingNode:
		v := &Value{Kind: KindMap}
		index := map[string]int{}
		for i := 0; i+1 < len(node.Content); i += 2 {
			keyNode := node.Content[i]
			if keyNode.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("manifest: non-scalar mapping key at line %d", keyNode.Line)
			}
			val, err := valueFromNode(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			// Ruby's Psych hash loader keeps the first key position and the
			// last value when a mapping repeats a key.
			if j, ok := index[keyNode.Value]; ok {
				v.Map[j].Value = val
				continue
			}
			index[keyNode.Value] = len(v.Map)
			v.Map = append(v.Map, Field{Key: keyNode.Value, Value: val})
		}
		return v, nil
	case yaml.SequenceNode:
		v := &Value{Kind: KindSeq}
		for _, item := range node.Content {
			val, err := valueFromNode(item)
			if err != nil {
				return nil, err
			}
			v.Seq = append(v.Seq, val)
		}
		return v, nil
	case yaml.ScalarNode:
		if node.Tag == "!!null" || (node.Value == "" && node.Tag != "!!str") {
			return &Value{Kind: KindNull, Scalar: "", Tag: "!!null"}, nil
		}
		return &Value{Kind: KindScalar, Scalar: node.Value, Tag: node.Tag}, nil
	case yaml.AliasNode:
		return valueFromNode(node.Alias)
	default:
		return nil, fmt.Errorf("manifest: unsupported YAML node kind %d at line %d", node.Kind, node.Line)
	}
}

// Document is a YAML file that keeps untouched top-level sections byte-for-byte
// identical and re-renders only sections that are changed.
type Document struct {
	root     *Value
	preamble []byte
	blocks   []rawBlock
	dirty    map[string]bool
}

type rawBlock struct {
	key string
	raw []byte
}

// ParseDocument parses a YAML mapping document and records raw top-level blocks.
func ParseDocument(data []byte) (*Document, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return nil, err
	}
	if node.Kind != yaml.DocumentNode || len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("manifest: expected top-level mapping")
	}
	rootNode := node.Content[0]
	root, err := valueFromNode(rootNode)
	if err != nil {
		return nil, err
	}

	lineStarts := []int{0}
	for i, b := range data {
		if b == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	lineOffset := func(line int) int {
		if line < 1 {
			return 0
		}
		if line > len(lineStarts) {
			return len(data)
		}
		return lineStarts[line-1]
	}

	keys := make([]string, 0, len(rootNode.Content)/2)
	starts := make([]int, 0, len(rootNode.Content)/2)
	for i := 0; i+1 < len(rootNode.Content); i += 2 {
		keyNode := rootNode.Content[i]
		keys = append(keys, keyNode.Value)
		starts = append(starts, lineOffset(keyNode.Line))
	}
	doc := &Document{
		root:  root,
		dirty: map[string]bool{},
	}
	if len(starts) == 0 {
		doc.preamble = append([]byte(nil), data...)
		return doc, nil
	}
	doc.preamble = append([]byte(nil), data[:starts[0]]...)
	for i, key := range keys {
		end := len(data)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		raw := append([]byte(nil), data[starts[i]:end]...)
		doc.blocks = append(doc.blocks, rawBlock{key: key, raw: raw})
	}
	return doc, nil
}

// Root returns the document mapping.
func (d *Document) Root() *Value {
	return d.root
}

// Get returns a top-level value.
func (d *Document) Get(key string) *Value {
	return d.root.Get(key)
}

// Set replaces a top-level value and marks that section dirty.
func (d *Document) Set(key string, value *Value) {
	d.root.Set(key, value)
	d.dirty[key] = true
}

// Touch marks an existing top-level section as changed when it was mutated in
// place through Get.
func (d *Document) Touch(key string) {
	d.dirty[key] = true
}

// Bytes renders the document: untouched sections are emitted verbatim, changed
// sections are rendered in Psych-compatible block style.
func (d *Document) Bytes() ([]byte, error) {
	var out []byte
	out = append(out, d.preamble...)
	seen := map[string]bool{}
	for _, block := range d.blocks {
		seen[block.key] = true
		val := d.root.Get(block.key)
		if val == nil && !containsKey(d.root, block.key) {
			continue
		}
		if !d.dirty[block.key] {
			out = append(out, block.raw...)
			continue
		}
		rendered, err := renderTopBlock(block.key, val)
		if err != nil {
			return nil, err
		}
		out = append(out, rendered...)
	}
	for _, f := range d.root.Map {
		if seen[f.Key] {
			continue
		}
		rendered, err := renderTopBlock(f.Key, f.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, rendered...)
	}
	return out, nil
}

func containsKey(v *Value, key string) bool {
	if v == nil || v.Kind != KindMap {
		return false
	}
	for _, f := range v.Map {
		if f.Key == key {
			return true
		}
	}
	return false
}

func renderTopBlock(key string, v *Value) ([]byte, error) {
	var b strings.Builder
	if v == nil || v.Kind == KindNull {
		b.WriteString(key)
		b.WriteString(":\n")
		return []byte(b.String()), nil
	}
	switch v.Kind {
	case KindScalar:
		b.WriteString(key)
		b.WriteString(": ")
		b.WriteString(renderScalar(v, 0))
		b.WriteString("\n")
	case KindSeq:
		if len(v.Seq) == 0 {
			b.WriteString(key)
			b.WriteString(": []\n")
			break
		}
		b.WriteString(key)
		b.WriteString(":\n")
		renderSeq(&b, v, 0)
	case KindMap:
		if len(v.Map) == 0 {
			b.WriteString(key)
			b.WriteString(": {}\n")
			break
		}
		b.WriteString(key)
		b.WriteString(":\n")
		renderMap(&b, v, 2)
	default:
		return nil, fmt.Errorf("manifest: cannot render value kind %d", v.Kind)
	}
	return []byte(b.String()), nil
}

func renderMap(b *strings.Builder, v *Value, indent int) {
	for _, f := range v.Map {
		writeIndent(b, indent)
		b.WriteString(f.Key)
		b.WriteString(":")
		renderMapValue(b, f.Value, indent)
	}
}

func renderMapValue(b *strings.Builder, v *Value, indent int) {
	if v == nil || v.Kind == KindNull {
		b.WriteString("\n")
		return
	}
	switch v.Kind {
	case KindScalar:
		b.WriteString(" ")
		b.WriteString(renderScalar(v, indent))
		b.WriteString("\n")
	case KindSeq:
		if len(v.Seq) == 0 {
			b.WriteString(" []\n")
			return
		}
		b.WriteString("\n")
		renderSeq(b, v, indent)
	case KindMap:
		if len(v.Map) == 0 {
			b.WriteString(" {}\n")
			return
		}
		b.WriteString("\n")
		renderMap(b, v, indent+2)
	}
}

func renderSeq(b *strings.Builder, v *Value, indent int) {
	for _, item := range v.Seq {
		writeIndent(b, indent)
		b.WriteString("-")
		if item == nil || item.Kind == KindNull {
			b.WriteString("\n")
			continue
		}
		switch item.Kind {
		case KindScalar:
			b.WriteString(" ")
			b.WriteString(renderScalar(item, indent))
			b.WriteString("\n")
		case KindSeq:
			if len(item.Seq) == 0 {
				b.WriteString(" []\n")
				continue
			}
			b.WriteString("\n")
			renderSeq(b, item, indent+2)
		case KindMap:
			if len(item.Map) == 0 {
				b.WriteString(" {}\n")
				continue
			}
			// Psych places the first key on the dash line and indents the rest.
			first := item.Map[0]
			b.WriteString(" ")
			b.WriteString(first.Key)
			b.WriteString(":")
			renderMapValue(b, first.Value, indent+2)
			for _, f := range item.Map[1:] {
				writeIndent(b, indent+2)
				b.WriteString(f.Key)
				b.WriteString(":")
				renderMapValue(b, f.Value, indent+2)
			}
		}
	}
}

func writeIndent(b *strings.Builder, n int) {
	for i := 0; i < n; i++ {
		b.WriteByte(' ')
	}
}

var (
	// These mirror Psych::ScalarScanner and Psych::Visitors::YAMLTree#visit_String
	// (psych 5.x), which decide whether a Ruby string must be quoted and which
	// quoting style Psych uses.
	psychLeadingSpecial = regexp.MustCompile(`^[^[:word:]][^"]*$`)
	psychAlphaWord      = regexp.MustCompile(`^[^\d.:-]?[[:alpha:]_\s!@#$%\^&*(){}<>|/\\~;=]+`)
	psychNotYtonf       = regexp.MustCompile(`(?i)^[^ytonf~]`)
	psychTime           = regexp.MustCompile(`^-?\d{4}-\d{1,2}-\d{1,2}(?:[Tt]|\s+)\d{1,2}:\d\d:\d\d(?:\.\d*)?(?:\s*(?:Z|[-+]\d{1,2}:?(?:\d\d)?))?$`)
	psychDate           = regexp.MustCompile(`^\d{4}-(?:1[012]|0\d|\d)-(?:[12]\d|3[01]|0\d|\d)$`)
	psychFloat          = regexp.MustCompile(`^(?:[-+]?([0-9][0-9_,]*)?\.[0-9]*([eE][-+][0-9]+)?)$`)
	psychIntLegacy      = regexp.MustCompile(`^(?:[-+]?0b[_,]*[0-1][0-1_,]*|[-+]?0[_,]*[0-7][0-7_,]*|[-+]?(?:0|[1-9](?:[0-9]|,[0-9]|_[0-9])*)|[-+]?0x[_,]*[0-9a-fA-F][0-9a-fA-F_,]*)$`)
	psychSexagesimal    = regexp.MustCompile(`^[-+]?[0-9][0-9_]*(:[0-5]?[0-9]){1,2}(?:\.[0-9_]*)?$`)
	psychOctalDigit89   = regexp.MustCompile(`^0[0-7]*[89]`)
)

func renderScalar(v *Value, indent int) string {
	if v.Tag != "" && v.Tag != "!!str" {
		if v.Tag == "!!timestamp" || v.Tag == "!!int" || v.Tag == "!!float" || v.Tag == "!!bool" {
			return v.Scalar
		}
	}
	return quoteString(v.Scalar, indent)
}

func quoteString(s string, indent int) string {
	// Mirrors the style decision in Psych::Visitors::YAMLTree#visit_String.
	if strings.Contains(s, "\n") && strings.TrimRight(s, "\n") != "" {
		return literalBlock(s, indent+2)
	}
	if s == "<<" {
		return singleQuote(s)
	}
	if s == "y" || s == "Y" || s == "n" || s == "N" {
		return doubleQuote(s)
	}
	if psychLeadingSpecial.MatchString(s) {
		return doubleQuote(s)
	}
	if !psychScalarIsString(s) || psychOctalDigit89.MatchString(s) {
		return singleQuote(s)
	}
	if hasControlOrTab(s) {
		return doubleQuote(s)
	}
	if plainAllowed(s) {
		return s
	}
	return singleQuote(s)
}

func singleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func literalBlock(s string, contentIndent int) string {
	// Trailing newlines select keep/chomp indicators like Psych's literal style.
	body := strings.TrimRight(s, "\n")
	trailing := len(s) - len(body)
	chomp := "-"
	if trailing > 0 {
		chomp = ""
	}
	lines := strings.Split(body, "\n")
	var b strings.Builder
	b.WriteString("|")
	b.WriteString(chomp)
	for _, line := range lines {
		b.WriteString("\n")
		if line != "" {
			writeIndent(&b, contentIndent)
			b.WriteString(line)
		}
	}
	if trailing > 0 {
		b.WriteString("\n")
	}
	return b.String()
}

func hasControlOrTab(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func doubleQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case 0:
			b.WriteString(`\0`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\x%02X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// psychScalarIsString reports whether Psych::ScalarScanner#tokenize would
// return the string unchanged (i.e. it would not be interpreted as a number,
// boolean, null, date or time).
func psychScalarIsString(s string) bool {
	if s == "" {
		return false
	}
	if psychAlphaWord.MatchString(s) || strings.Contains(s, "\n") {
		if len([]rune(s)) > 5 {
			return true
		}
		if psychNotYtonf.MatchString(s) {
			return true
		}
		switch strings.ToLower(s) {
		case "~", "null", "yes", "true", "on", "no", "false", "off":
			return false
		default:
			return true
		}
	}
	if psychTime.MatchString(s) {
		return false
	}
	if psychDate.MatchString(s) {
		// Date.strptime raises on impossible dates; Psych then returns the string.
		if _, err := time.Parse("2006-1-2", s); err != nil {
			return true
		}
		return false
	}
	if strings.HasPrefix(s, ":") && len(s) > 1 {
		return false
	}
	if psychSexagesimal.MatchString(s) {
		return false
	}
	if psychFloat.MatchString(s) {
		return s == "." || s == "+." || s == "-."
	}
	if psychIntLegacy.MatchString(s) {
		return false
	}
	return true
}

// plainAllowed reports whether libyaml will emit a plain scalar for a string
// that Psych requested in plain style. In block context the main restrictions
// are empty/whitespace, control characters, comments and mapping separators.
func plainAllowed(s string) bool {
	if s == "" {
		return false
	}
	if strings.TrimSpace(s) != s {
		return false
	}
	switch s[0] {
	case ',', '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`':
		return false
	case '-', '?', ':':
		if len(s) == 1 || s[1] == ' ' || s[1] == '\t' || s[1] == '\n' || s[1] == '\r' {
			return false
		}
	}
	if strings.Contains(s, ": ") || strings.Contains(s, " #") || strings.HasSuffix(s, ":") {
		return false
	}
	if strings.ContainsAny(s, "\n\r\t") {
		return false
	}
	return true
}
