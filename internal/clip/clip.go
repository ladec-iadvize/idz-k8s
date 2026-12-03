// Package clip builds what the copy palette puts on the clipboard (FR-041):
// table encoders (Markdown, CSV, TSV), the equivalent kubectl command lines
// and the OSC 52 size check. It is pure: no Bubble Tea, no client-go, no I/O —
// the UI decides WHAT to copy and hands the terminal the result.
package clip

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	xansi "github.com/charmbracelet/x/ansi"
)

// DefaultMaxBytes is the largest payload sent when the config sets no limit.
// OSC 52 carries the text base64-encoded inside one escape sequence and each
// terminal caps that sequence at a size of its own, without saying so when it
// drops one. 74,994 bytes encode to a sequence of exactly 100,000 bytes: a
// deliberately conservative default, raised with clipboardMaxBytes when the
// terminal is known to take more.
const DefaultMaxBytes = 74994

// Format is a table export format.
type Format int

const (
	Markdown Format = iota
	CSV
	TSV
)

// String names the format the way the status line shows it.
func (f Format) String() string {
	switch f {
	case CSV:
		return "CSV"
	case TSV:
		return "TSV"
	default:
		return "Markdown"
	}
}

// Table is a rendered table: what the screen shows, as plain cells.
type Table struct {
	Headers []string
	Right   []bool // per column: right-aligned (numbers); may be shorter than Headers
	Rows    [][]string
}

// Clean strips ANSI styling and surrounding blanks from every header and
// cell and pads short rows, so the encoders only ever see plain text.
func (t Table) Clean() Table {
	out := Table{Headers: make([]string, len(t.Headers)), Right: t.Right, Rows: make([][]string, len(t.Rows))}
	for i, h := range t.Headers {
		out.Headers[i] = plain(h)
	}
	for i, r := range t.Rows {
		row := make([]string, len(t.Headers))
		for j := range row {
			if j < len(r) {
				row[j] = plain(r[j])
			}
		}
		out.Rows[i] = row
	}
	return out
}

// Encode renders the table in the given format, ending with a newline.
func (t Table) Encode(f Format) string {
	t = t.Clean()
	switch f {
	case CSV:
		return t.csv()
	case TSV:
		return t.tsv()
	default:
		return t.markdown()
	}
}

// mdEscape keeps a cell inside its column: a pipe is escaped, and so is a
// backslash, which would otherwise un-escape the pipe that follows it.
var mdEscape = strings.NewReplacer(`\`, `\\`, "|", `\|`)

func (t Table) markdown() string {
	var b strings.Builder
	line := func(cells []string) {
		b.WriteString("|")
		for _, c := range cells {
			b.WriteString(" ")
			b.WriteString(c)
			b.WriteString(" |")
		}
		b.WriteString("\n")
	}
	esc := func(cells []string) []string {
		out := make([]string, len(cells))
		for i, c := range cells {
			out[i] = mdEscape.Replace(oneLine(c))
		}
		return out
	}
	line(esc(t.Headers))
	rule := make([]string, len(t.Headers))
	for i := range rule {
		rule[i] = "---"
		if i < len(t.Right) && t.Right[i] {
			rule[i] = "---:"
		}
	}
	line(rule)
	for _, r := range t.Rows {
		line(esc(r))
	}
	return b.String()
}

func (t Table) csv() string {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	// A bytes.Buffer never fails to write: the csv errors cannot happen here.
	_ = w.Write(t.Headers)
	_ = w.WriteAll(t.Rows)
	return buf.String()
}

func (t Table) tsv() string {
	var b strings.Builder
	line := func(cells []string) {
		for i, c := range cells {
			if i > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(oneLine(c))
		}
		b.WriteByte('\n')
	}
	line(t.Headers)
	for _, r := range t.Rows {
		line(r)
	}
	return b.String()
}

// Plain strips ANSI styling from displayed text (content views, log lines).
func Plain(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	return xansi.Strip(s)
}

func plain(s string) string { return strings.TrimSpace(Plain(s)) }

// oneLine folds tabs and line breaks into spaces: one cell, one line.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\t\r\n") {
		return s
	}
	return strings.Join(strings.Fields(s), " ")
}

// Fits reports whether a payload of n bytes is within the limit (max <= 0
// means DefaultMaxBytes).
func Fits(n, max int) bool { return n <= Limit(max) }

// Limit resolves the configured limit.
func Limit(max int) int {
	if max <= 0 {
		return DefaultMaxBytes
	}
	return max
}

// Size renders a byte count for the status line: "512 B", "3.1 KB", "1.4 MB".
func Size(n int) string {
	switch {
	case n < 1024:
		return strconv.Itoa(n) + " B"
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// Object identifies one object for a kubectl command line.
type Object struct {
	Context   string // kubeconfig context; "" = unknown, the flag is left out
	Namespace string // "" for a cluster-scoped object
	Resource  string // plural wire name, e.g. "deployments"
	Group     string // API group; "" for the core group
	Name      string
}

// Get is the kubectl command that prints the object's YAML. Context and
// namespace are always spelled out: an unqualified kubectl hits whatever the
// shell currently points at.
func Get(o Object) string {
	args := base(o.Context, o.Namespace)
	res := o.Resource
	if o.Group != "" {
		res += "." + o.Group // deployments.apps: unambiguous across groups
	}
	args = append(args, "get", res, o.Name, "-o", "yaml")
	return join(args)
}

// LogStream describes the log stream on screen.
type LogStream struct {
	Context   string
	Namespace string
	Pod       string // a single pod, or
	Selector  string // every pod matching a label selector (merged logs)
	Container string // "" = the pod's default container
	Tail      int    // lines fetched before following; 0 = kubectl's default

	Previous   bool          // the previous terminated instance (nothing to follow)
	Since      time.Duration // only lines newer than this; 0 = no time bound
	Timestamps bool          // each line led by its timestamp
}

// Logs is the kubectl command that reads the same stream.
func Logs(s LogStream) string {
	args := append(base(s.Context, s.Namespace), "logs")
	if s.Pod != "" {
		args = append(args, s.Pod)
	} else {
		// --prefix is what tells the pods apart in a merged stream.
		args = append(args, "-l", s.Selector, "--prefix")
	}
	if s.Container != "" {
		args = append(args, "-c", s.Container)
	}
	if s.Previous {
		args = append(args, "--previous")
	}
	if s.Since > 0 {
		args = append(args, "--since="+since(s.Since))
	}
	if s.Timestamps {
		args = append(args, "--timestamps")
	}
	if s.Tail > 0 {
		args = append(args, "--tail="+strconv.Itoa(s.Tail))
	}
	if !s.Previous {
		args = append(args, "-f")
	}
	return join(args)
}

// since spells a duration the way it is typed for kubectl: 5m, 1h, 90s.
func since(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return strconv.Itoa(int(d.Round(time.Second)/time.Second)) + "s"
}

func base(context, namespace string) []string {
	args := []string{"kubectl"}
	if context != "" {
		args = append(args, "--context", context)
	}
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	return args
}

func join(args []string) string {
	for i, a := range args {
		args[i] = quote(a)
	}
	return strings.Join(args, " ")
}

// quote makes one argument safe to paste into a POSIX shell.
func quote(s string) string {
	if s != "" && strings.IndexFunc(s, needsQuoting) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func needsQuoting(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	}
	return !strings.ContainsRune("_-./:=@,+%", r)
}
