package clip

import (
	"encoding/csv"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func sample() Table {
	return Table{
		Headers: []string{"NAME", "RESTARTS", "NOTE"},
		Right:   []bool{false, true},
		Rows: [][]string{
			{"\x1b[31mback\x1b[0m", "4", "a|b"},
			{"front", "10", "says \"hi\", twice\nthen stops"},
			{"short"},
		},
	}
}

func TestMarkdown(t *testing.T) {
	got := sample().Encode(Markdown)
	want := "| NAME | RESTARTS | NOTE |\n" +
		"| --- | ---: | --- |\n" +
		"| back | 4 | a\\|b |\n" +
		"| front | 10 | says \"hi\", twice then stops |\n" +
		"| short |  |  |\n"
	if got != want {
		t.Fatalf("markdown:\n%s\nwant:\n%s", got, want)
	}
}

// TestMarkdownBackslashBeforePipe: a backslash is escaped too, or it would
// un-escape the pipe after it and open a column that does not exist.
func TestMarkdownBackslashBeforePipe(t *testing.T) {
	got := Table{Headers: []string{"PATH"}, Rows: [][]string{{`a\|b`}, {`C:\tmp`}}}.Encode(Markdown)
	want := "| PATH |\n| --- |\n| a\\\\\\|b |\n| C:\\\\tmp |\n"
	if got != want {
		t.Fatalf("markdown:\n%s\nwant:\n%s", got, want)
	}
}

// TestCSVRoundTrips: quoting follows RFC 4180, so a standard reader gets
// the cells back exactly — commas, quotes and line breaks included.
func TestCSVRoundTrips(t *testing.T) {
	got := sample().Encode(CSV)
	if strings.Contains(got, "\x1b") {
		t.Fatal("ANSI styling must not reach the export")
	}
	recs, err := csv.NewReader(strings.NewReader(got)).ReadAll()
	if err != nil {
		t.Fatalf("not valid CSV: %v\n%s", err, got)
	}
	if len(recs) != 4 || recs[1][0] != "back" || recs[1][2] != "a|b" ||
		recs[2][2] != "says \"hi\", twice\nthen stops" || recs[3][1] != "" {
		t.Fatalf("unexpected records: %q", recs)
	}
}

func TestTSV(t *testing.T) {
	tab := sample()
	tab.Rows[0][2] = "a\tb"
	got := tab.Encode(TSV)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("one line per row, got %d: %q", len(lines), got)
	}
	for i, l := range lines {
		if n := strings.Count(l, "\t"); n != 2 {
			t.Errorf("line %d has %d tabs, want 2: %q", i, n, l)
		}
	}
	if lines[1] != "back\t4\ta b" {
		t.Errorf("a tab inside a cell must fold to a space: %q", lines[1])
	}
}

func TestKubectlGet(t *testing.T) {
	cases := []struct {
		o    Object
		want string
	}{
		{Object{Context: "prod-main", Namespace: "ha-back", Resource: "pods", Name: "back-1"},
			"kubectl --context prod-main -n ha-back get pods back-1 -o yaml"},
		{Object{Context: "dev", Namespace: "demo", Resource: "deployments", Group: "apps", Name: "back"},
			"kubectl --context dev -n demo get deployments.apps back -o yaml"},
		// Cluster-scoped: there is no namespace to spell out.
		{Object{Context: "dev", Resource: "nodes", Name: "ip-10-0-1-2"},
			"kubectl --context dev get nodes ip-10-0-1-2 -o yaml"},
		// An EKS ARN is a legal context name and needs no quoting; a space does.
		{Object{Context: "arn:aws:eks:eu-central-1:1234:cluster/main", Namespace: "x", Resource: "pods", Name: "p"},
			"kubectl --context arn:aws:eks:eu-central-1:1234:cluster/main -n x get pods p -o yaml"},
		{Object{Context: "my ctx", Namespace: "x", Resource: "pods", Name: "it's"},
			`kubectl --context 'my ctx' -n x get pods 'it'\''s' -o yaml`},
		// Unknown context: the flag is left out, never invented.
		{Object{Namespace: "x", Resource: "pods", Name: "p"}, "kubectl -n x get pods p -o yaml"},
	}
	for _, c := range cases {
		if got := Get(c.o); got != c.want {
			t.Errorf("Get(%+v)\n got %s\nwant %s", c.o, got, c.want)
		}
	}
}

func TestKubectlLogs(t *testing.T) {
	cases := []struct {
		s    LogStream
		want string
	}{
		{LogStream{Context: "dev", Namespace: "demo", Pod: "web-1", Tail: 200},
			"kubectl --context dev -n demo logs web-1 --tail=200 -f"},
		{LogStream{Context: "dev", Namespace: "demo", Pod: "web-1", Container: "sidecar", Tail: 200},
			"kubectl --context dev -n demo logs web-1 -c sidecar --tail=200 -f"},
		{LogStream{Context: "dev", Namespace: "demo", Selector: "app=back,tier in (api,worker)", Tail: 100},
			"kubectl --context dev -n demo logs -l 'app=back,tier in (api,worker)' --prefix --tail=100 -f"},
		// The previous instance has ended: nothing to follow.
		{LogStream{Context: "dev", Namespace: "demo", Pod: "web-1", Previous: true, Timestamps: true, Tail: 5000},
			"kubectl --context dev -n demo logs web-1 --previous --timestamps --tail=5000"},
		{LogStream{Context: "dev", Namespace: "demo", Selector: "app=back", Since: 15 * time.Minute, Tail: 500},
			"kubectl --context dev -n demo logs -l app=back --prefix --since=15m --tail=500 -f"},
		{LogStream{Namespace: "demo", Pod: "web-1", Since: time.Hour}, "kubectl -n demo logs web-1 --since=1h -f"},
		{LogStream{Namespace: "demo", Pod: "web-1", Since: 90 * time.Second}, "kubectl -n demo logs web-1 --since=90s -f"},
	}
	for _, c := range cases {
		if got := Logs(c.s); got != c.want {
			t.Errorf("Logs(%+v)\n got %s\nwant %s", c.s, got, c.want)
		}
	}
}

// TestDefaultLimitIsOneSequenceOf100000: the default payload limit is the
// largest text whose whole OSC 52 sequence stays within 100,000 bytes.
func TestDefaultLimitIsOneSequenceOf100000(t *testing.T) {
	seq := func(n int) int { return len("\x1b]52;c;") + 4*((n+2)/3) + len("\x07") }
	if got := seq(DefaultMaxBytes); got != 100000 {
		t.Fatalf("sequence for the default limit is %d bytes, want 100000", got)
	}
	if !Fits(DefaultMaxBytes, 0) || Fits(DefaultMaxBytes+1, 0) {
		t.Fatal("0 must mean the default limit, inclusive")
	}
	if !Fits(200000, 1<<20) || Fits(11, 10) {
		t.Fatal("a configured limit replaces the default")
	}
	for n, want := range map[int]string{512: "512 B", 3174: "3.1 KB", 3 << 20: "3.0 MB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestPackageStaysPure: the builders must stay free of UI, cluster and
// network code — the UI decides what to copy, this package only formats.
func TestPackageStaysPure(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files found: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			std := path == "net" || strings.HasPrefix(path, "net/") || path == "os" || strings.HasPrefix(path, "os/")
			if std || strings.Contains(path, "bubbletea") || strings.HasPrefix(path, "k8s.io/") ||
				strings.Contains(path, "idz-k8s/internal/") {
				t.Errorf("%s imports %q — internal/clip must stay pure", f, path)
			}
		}
	}
}
