package config

import (
	"fmt"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// ContextGlobs is a list of globs on kube context names (protectedContexts,
// readOnlyContexts — FR-048). Same glob language as the namespace scope
// ('*', '?', '[…]'), except that '*' also crosses '/': EKS context names are
// ARNs ("arn:aws:eks:…:cluster/prod-main") and "*prod*" must match them.
type ContextGlobs []string

// UnmarshalYAML accepts a list or a single scalar ("protectedContexts: prod-*").
// A scalar where a list is expected would otherwise fail the whole file and
// silently drop the protection along with every other preference.
func (g *ContextGlobs) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*g = cleanGlobs([]string{n.Value})
		return nil
	case yaml.SequenceNode:
		var list []string
		if err := n.Decode(&list); err != nil {
			return err
		}
		*g = cleanGlobs(list)
		return nil
	}
	return fmt.Errorf("line %d: expected a list of context globs", n.Line)
}

// cleanGlobs trims the patterns and drops the blank ones.
func cleanGlobs(in []string) ContextGlobs {
	var out ContextGlobs
	for _, p := range in {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Match returns the first glob matching the context name. A malformed glob
// matches EVERY context and says so in the returned text: a typo in a
// protection list must fail towards more protection, never towards none.
func (g ContextGlobs) Match(context string) (glob string, ok bool) {
	// path.Match stops '*' at '/'; a context name is not a path.
	flat := strings.NewReplacer("/", "\x00")
	for _, p := range g {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		hit, err := path.Match(flat.Replace(p), flat.Replace(context))
		if err != nil {
			return p + " (malformed glob: matches every context)", true
		}
		if hit {
			return p, true
		}
	}
	return "", false
}
