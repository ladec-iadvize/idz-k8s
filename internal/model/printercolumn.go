package model

// PrinterColumn is one `additionalPrinterColumns` entry of a CRD version:
// what `kubectl get` prints for that custom resource (FR-047).
type PrinterColumn struct {
	Name     string
	Type     string // integer, number, string, boolean or date
	JSONPath string // simple JSONPath relative to the object, e.g. .status.phase
	Priority int    // 0 = printed by `kubectl get`, >0 = only with `-o wide`
}
