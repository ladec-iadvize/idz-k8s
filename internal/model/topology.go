package model

// Topology pressure (FR-013 vNext): the thresholds and the derivation the
// heat grid, the gauges and the default sort all share.

// Utilization thresholds, as fractions of a node's allocatable capacity.
const (
	TopologyBusy = 0.50 // below: plenty of room
	TopologyWarn = 0.70 // from here the node is filling up
	TopologyHot  = 0.90 // from here the node is saturated
)

// TopologyUsage says which observed-usage metrics could be read for a
// topology. A metric that could not be read stays unavailable in the view;
// Reason says why and is shown as is.
type TopologyUsage struct {
	CPU    bool
	Mem    bool
	Reason string
}

// Available reports whether at least one metric was observed.
func (u TopologyUsage) Available() bool { return u.CPU || u.Mem }

// Complete reports whether both metrics were observed.
func (u TopologyUsage) Complete() bool { return u.CPU && u.Mem }

// TopologyPressure is a node's heat: Level drives the color, Frac is the
// highest KNOWN utilization fraction and Known is false when no fraction
// could be computed (no allocatable capacity).
type TopologyPressure struct {
	Level HealthLevel
	Frac  float64
	Known bool
}

// frac divides a value by a capacity; ok is false without a capacity.
func frac(v, capacity float64) (float64, bool) {
	if capacity <= 0 {
		return 0, false
	}
	return v / capacity, true
}

// CPUReserved is the share of allocatable CPU reserved by requests.
func (n TopologyNode) CPUReserved() (float64, bool) { return frac(n.ReqCPU, n.AllocCPU) }

// MemReserved is the share of allocatable memory reserved by requests.
func (n TopologyNode) MemReserved() (float64, bool) { return frac(n.ReqMem, n.AllocMem) }

// CPUUsedFrac is the share of allocatable CPU observed in use; ok is false
// when usage was not observed.
func (n TopologyNode) CPUUsedFrac() (float64, bool) {
	if !n.HasUsedCPU {
		return 0, false
	}
	return frac(n.UsedCPU, n.AllocCPU)
}

// MemUsedFrac is the share of allocatable memory observed in use; ok is
// false when usage was not observed.
func (n TopologyNode) MemUsedFrac() (float64, bool) {
	if !n.HasUsedMem {
		return 0, false
	}
	return frac(n.UsedMem, n.AllocMem)
}

// Pressure derives the node's heat from what is actually known: its
// condition-derived status, the reserved fractions and — only when observed —
// the used fractions. An unobserved metric is skipped: it never cools a node
// down and never heats it up.
func (n TopologyNode) Pressure() TopologyPressure {
	p := TopologyPressure{Level: HealthOk}
	for _, f := range []func() (float64, bool){n.CPUReserved, n.MemReserved, n.CPUUsedFrac, n.MemUsedFrac} {
		if v, ok := f(); ok {
			p.Known = true
			if v > p.Frac {
				p.Frac = v
			}
		}
	}
	switch {
	case p.Frac >= TopologyHot:
		p.Level = HealthError
	case p.Frac >= TopologyWarn:
		p.Level = HealthWarning
	}
	if n.Status == HealthError || (n.Status == HealthWarning && p.Level < HealthWarning) {
		p.Level = n.Status
	}
	return p
}
