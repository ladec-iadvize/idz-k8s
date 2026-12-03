package unit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iadvize/idz-k8s/internal/config"
)

// TestContextGlobsMatch: protectedContexts/readOnlyContexts are globs on the
// kube context name (FR-048), same language as the namespace scope.
func TestContextGlobsMatch(t *testing.T) {
	cases := []struct {
		globs   config.ContextGlobs
		context string
		want    string // matching glob, "" = no match
	}{
		{nil, "prod-main-eks-workloads", ""},
		{config.ContextGlobs{"prod-*"}, "prod-main-eks-workloads", "prod-*"},
		{config.ContextGlobs{"prod-*"}, "dev-main-eks-workloads", ""},
		{config.ContextGlobs{"prod-*"}, "preprod-main", ""}, // anchored, not a substring match
		{config.ContextGlobs{"prod-main-eks-workloads"}, "prod-main-eks-workloads", "prod-main-eks-workloads"},
		{config.ContextGlobs{"dev-*", "*-eks-tools"}, "shared-main-eks-tools", "*-eks-tools"}, // first match wins
		{config.ContextGlobs{"prod-?"}, "prod-1", "prod-?"},
		{config.ContextGlobs{"prod-?"}, "prod-12", ""},
		{config.ContextGlobs{"[ps]*-main"}, "shared-main", "[ps]*-main"},
		{config.ContextGlobs{"PROD-*"}, "prod-main", ""}, // case-sensitive, like context names
		// EKS context names are ARNs: '*' crosses '/'.
		{config.ContextGlobs{"*prod*"}, "arn:aws:eks:eu-central-1:000000000000:cluster/prod-main", "*prod*"},
		{config.ContextGlobs{"arn:*:cluster/prod-*"}, "arn:aws:eks:eu-central-1:000000000000:cluster/prod-main", "arn:*:cluster/prod-*"},
		{config.ContextGlobs{"*"}, "", "*"}, // "every context" includes an unnamed one
		{config.ContextGlobs{"", "  "}, "", ""},
	}
	for _, c := range cases {
		got, ok := c.globs.Match(c.context)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%v.Match(%q) = %q, %v — want %q", c.globs, c.context, got, ok, c.want)
		}
	}

	// A malformed glob fails towards MORE protection and says so.
	got, ok := config.ContextGlobs{"[prod"}.Match("dev-main")
	if !ok || !strings.Contains(got, "malformed glob") || !strings.Contains(got, "[prod") {
		t.Fatalf("a malformed glob must match every context and name itself, got %q, %v", got, ok)
	}
}

// TestContextGlobsConfigContract: both keys are optional, absent by default,
// round-trip as written, and tolerate a scalar where a list is expected.
func TestContextGlobsConfigContract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")

	// Defaults: nothing protected, nothing read-only, nothing written.
	if err := config.Save(path, config.Defaults()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "protectedContexts") || strings.Contains(string(raw), "readOnlyContexts") {
		t.Fatalf("unset lists must stay out of the file:\n%s", raw)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ProtectedContexts) != 0 || len(cfg.ReadOnlyContexts) != 0 {
		t.Fatalf("defaults must guard nothing: %+v / %+v", cfg.ProtectedContexts, cfg.ReadOnlyContexts)
	}

	// Round trip.
	cfg.ProtectedContexts = config.ContextGlobs{"prod-*", "*-eks-tools"}
	cfg.ReadOnlyContexts = config.ContextGlobs{"audit-*"}
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.ProtectedContexts, ",") != "prod-*,*-eks-tools" || strings.Join(got.ReadOnlyContexts, ",") != "audit-*" {
		t.Fatalf("round trip lost the lists: %+v / %+v", got.ProtectedContexts, got.ReadOnlyContexts)
	}

	// Hand-written forms: flow list, block list, a single scalar, blanks.
	hand := "schemaVersion: 1\nprotectedContexts: prod-*\nreadOnlyContexts:\n  - \" audit-* \"\n  - \"\"\n"
	if err := os.WriteFile(path, []byte(hand), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = config.Load(path)
	if err != nil {
		t.Fatalf("a scalar where a list is expected must load, got %v", err)
	}
	if strings.Join(got.ProtectedContexts, ",") != "prod-*" || strings.Join(got.ReadOnlyContexts, ",") != "audit-*" {
		t.Fatalf("hand-written lists misread: %+v / %+v", got.ProtectedContexts, got.ReadOnlyContexts)
	}

	// A mapping is not a list: the file is reported as malformed (and the
	// running app keeps its current settings on reload).
	if err := os.WriteFile(path, []byte("protectedContexts: {prod: true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err == nil {
		t.Fatal("a mapping in protectedContexts must be reported as a parse error")
	}
}
