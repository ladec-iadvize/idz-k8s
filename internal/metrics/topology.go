package metrics

import (
	"context"
	"errors"
	"fmt"
	"time"

	prommodel "github.com/prometheus/common/model"

	"github.com/iadvize/idz-k8s/internal/model"
)

// topologyUsageTimeout bounds the two usage queries of the topology view: a
// slow Prometheus must not hold the placement (which comes from the API
// server) back for long.
const topologyUsageTimeout = 8 * time.Second

// errNoSamples marks a query that answered with an empty vector (different
// exporters, or nothing scraped for the scope).
var errNoSamples = errors.New("no samples")

// ObserveTopology fills the observed usage of the topology's pods and nodes
// (FR-013 vNext) from two instant per-pod queries — the same bounded pair the
// usage view runs, whatever the number of nodes. A node's usage is the sum of
// the samples of the pods listed on it, so it describes the same scope as its
// reserved requests. Nothing is estimated: a pod without a sample stays
// unobserved, and when a query fails the metric is reported unavailable with
// the reason (FR-021).
func (c *Client) ObserveTopology(ctx context.Context, nodes []model.TopologyNode, exactNS string) model.TopologyUsage {
	usage := model.TopologyUsage{Reason: "no Prometheus reachable"}
	var cpu, mem map[string]float64
	if c.Enabled() {
		ctx, cancel := context.WithTimeout(ctx, topologyUsageTimeout)
		defer cancel()
		var cpuErr, memErr error
		cpu, cpuErr = c.byPod(ctx, ScopeNowByPod(exactNS, model.MetricCPU))
		mem, memErr = c.byPod(ctx, ScopeNowByPod(exactNS, model.MetricMemory))
		usage = model.TopologyUsage{CPU: cpuErr == nil, Mem: memErr == nil}
		switch {
		case cpuErr != nil && memErr != nil:
			usage.Reason = unavailableReason("", cpuErr)
		case cpuErr != nil:
			usage.Reason = unavailableReason("CPU ", cpuErr)
		case memErr != nil:
			usage.Reason = unavailableReason("memory ", memErr)
		}
	}

	// Always walk the nodes: an unobserved metric clears whatever a previous
	// observation left, so a stale value can never pass for a current one.
	for i := range nodes {
		n := &nodes[i]
		n.UsedCPU, n.UsedMem, n.SampledCPU, n.SampledMem = 0, 0, 0, 0
		for j := range n.Pods {
			p := &n.Pods[j]
			key := p.Namespace + "/" + p.Name
			p.CPUUsed, p.HasCPUUsed = lookup(cpu, key)
			p.MemUsed, p.HasMemUsed = lookup(mem, key)
			if p.HasCPUUsed {
				n.UsedCPU += p.CPUUsed
				n.SampledCPU++
			}
			if p.HasMemUsed {
				n.UsedMem += p.MemUsed
				n.SampledMem++
			}
		}
		// An empty node is observed at zero; a node whose pods have no sample
		// at all is not observed.
		n.HasUsedCPU = usage.CPU && (len(n.Pods) == 0 || n.SampledCPU > 0)
		n.HasUsedMem = usage.Mem && (len(n.Pods) == 0 || n.SampledMem > 0)
	}
	return usage
}

// byPod runs an instant query labelled by namespace and pod and indexes the
// samples by "namespace/pod". Unlike TopN it reports WHY nothing came back.
func (c *Client) byPod(ctx context.Context, query string) (map[string]float64, error) {
	res, _, err := c.api.Query(ctx, query, time.Now())
	if err != nil {
		return nil, err
	}
	vec, isVec := res.(prommodel.Vector)
	if !isVec || len(vec) == 0 {
		return nil, errNoSamples
	}
	out := make(map[string]float64, len(vec))
	for _, s := range vec {
		out[string(s.Metric["namespace"])+"/"+string(s.Metric["pod"])] = float64(s.Value)
	}
	return out, nil
}

func lookup(m map[string]float64, key string) (float64, bool) {
	v, ok := m[key]
	return v, ok
}

// unavailableReason words a failed usage query for the view.
func unavailableReason(metric string, err error) string {
	switch {
	case errors.Is(err, errNoSamples):
		return fmt.Sprintf("Prometheus has no %scontainer usage samples for this scope", metric)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("Prometheus did not answer the %susage query in %s", metric, topologyUsageTimeout)
	default:
		return fmt.Sprintf("Prometheus %susage query failed", metric)
	}
}
