package kube

import (
	"bufio"
	"strings"
	"sync"
	"time"

	"context"
	"github.com/iadvize/idz-k8s/internal/model"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// LogLine is a single streamed log line (or a terminal error). Pod names the
// source pod in merged multi-pod streams ("" for single-pod streams) so the UI
// can render a per-pod colored prefix.
type LogLine struct {
	Pod  string
	Text string
	Err  error
	Done bool
	// Time is the API server's timestamp of the line when the stream asked
	// for them (LogOptions.Timestamps); zero when the line carried none.
	Time time.Time
	// NoPrevious reports that the previous instance was asked for and the
	// pod has none: its containers never terminated. It carries no Text.
	NoPrevious bool
	// Previous describes the terminated instance the following lines come
	// from. It is sent once, before them, and carries no Text.
	Previous *PreviousInstance
}

// PreviousInstance is the terminated run of a container that
// `previous: true` reads (FR-042), as status.lastState.terminated tells it.
type PreviousInstance struct {
	Container  string
	Reason     string // "OOMKilled (exit 137)"-style, as the API reports it
	FinishedAt time.Time
}

// LogOptions selects what a log stream returns (FR-005, FR-042).
type LogOptions struct {
	Container string
	// TailLines bounds the initial backlog of EACH pod; 0 = unbounded.
	TailLines int64
	Follow    bool
	// Previous reads the previous terminated instance of the container
	// instead of the running one (`kubectl logs --previous`). A terminated
	// instance prints nothing more, so the stream is never followed.
	Previous bool
	// Timestamps asks the API for one RFC3339Nano stamp per line. The stamp
	// is parsed into LogLine.Time and removed from LogLine.Text, so showing
	// or hiding it is a rendering decision.
	Timestamps bool
	// Since keeps only the lines newer than this; 0 = no time bound.
	Since time.Duration
}

// StreamPodLogs follows a pod's logs (read-only "get" on pods/log, FR-005).
// Lines are delivered on the returned channel until ctx is cancelled or the
// stream ends. tailLines bounds the initial backlog.
func (c *Client) StreamPodLogs(ctx context.Context, namespace, pod, container string, tailLines int64, follow bool) <-chan LogLine {
	return c.StreamPodLogsWith(ctx, namespace, pod, LogOptions{Container: container, TailLines: tailLines, Follow: follow})
}

// StreamPodLogsWith is StreamPodLogs with every option (FR-042). Asking for
// the previous instance first reads the pod's status: when the container
// never terminated, the stream is a single NoPrevious line and no log request
// is made.
func (c *Client) StreamPodLogsWith(ctx context.Context, namespace, pod string, o LogOptions) <-chan LogLine {
	out := make(chan LogLine)
	go func() {
		defer close(out)
		// Every send races with the reader going away (the UI cancels ctx and
		// drops the channel when switching pods); an unguarded send would leak
		// this goroutine forever.
		send := func(l LogLine) bool {
			select {
			case out <- l:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if o.Previous {
			podType := model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}
			// A failed read is not an answer: the log request below then
			// carries the API's own verdict.
			if obj, err := c.GetObject(ctx, podType, namespace, pod); err == nil {
				prev, known := PodPreviousInstance(obj.Raw, o.Container)
				switch {
				case known && prev == nil:
					send(LogLine{NoPrevious: true, Done: true})
					return
				case prev != nil:
					if !send(LogLine{Previous: prev}) {
						return
					}
				}
			}
		}
		c.streamPodLogs(ctx, namespace, pod, o, send)
	}()
	return out
}

// streamPodLogs runs one log request and forwards its lines to send, ending
// with a Done line (carrying the error, if any).
func (c *Client) streamPodLogs(ctx context.Context, namespace, pod string, o LogOptions, send func(LogLine) bool) {
	req := c.Clientset.CoreV1().Pods(namespace).GetLogs(pod, podLogOptions(o))
	stream, err := req.Stream(ctx)
	if err != nil {
		send(LogLine{Err: err, Done: true})
		return
	}
	defer func() { _ = stream.Close() }()
	sc := bufio.NewScanner(stream)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := LogLine{Text: sc.Text()}
		if o.Timestamps {
			line.Time, line.Text = splitLogTimestamp(line.Text)
		}
		if !send(line) {
			return
		}
	}
	if err := sc.Err(); err != nil {
		send(LogLine{Err: err, Done: true})
		return
	}
	send(LogLine{Done: true})
}

// podLogOptions translates LogOptions into the API's own options.
func podLogOptions(o LogOptions) *corev1.PodLogOptions {
	opts := &corev1.PodLogOptions{
		Container:  o.Container,
		Follow:     o.Follow && !o.Previous,
		Previous:   o.Previous,
		Timestamps: o.Timestamps,
	}
	if o.TailLines > 0 {
		tail := o.TailLines
		opts.TailLines = &tail
	}
	if o.Since > 0 {
		secs := max(int64(o.Since.Seconds()), 1)
		opts.SinceSeconds = &secs
	}
	return opts
}

// splitLogTimestamp separates the RFC3339Nano stamp the API prepends to a
// line (timestamps: true) from the line itself. A line whose first field is
// not such a stamp is returned untouched with a zero time: the stamp is never
// guessed.
func splitLogTimestamp(line string) (time.Time, string) {
	stamp, rest, found := strings.Cut(line, " ")
	if !found {
		stamp, rest = line, ""
	}
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return time.Time{}, line
	}
	return t, rest
}

// PodPreviousInstance tells whether `previous: true` has something to read
// for a container of a pod, from status.lastState.terminated (the API's own
// record, never a guess). known is false when the status cannot answer: an
// empty container name on a pod with several containers, or a container the
// status does not list. A known nil result means "no previous instance".
func PodPreviousInstance(raw map[string]any, container string) (prev *PreviousInstance, known bool) {
	var statuses []map[string]any
	for _, field := range []string{"containerStatuses", "initContainerStatuses", "ephemeralContainerStatuses"} {
		list, _, _ := unstructured.NestedSlice(raw, "status", field)
		for _, s := range list {
			if sm, ok := s.(map[string]any); ok {
				statuses = append(statuses, sm)
			}
		}
	}
	var st map[string]any
	switch {
	case container == "" && len(statuses) == 1:
		st = statuses[0]
	case container != "":
		for _, s := range statuses {
			if name, _ := s["name"].(string); name == container {
				st = s
				break
			}
		}
	}
	if st == nil {
		return nil, false
	}
	reason, at := lastTermination(st)
	if reason == "" {
		return nil, true
	}
	name, _ := st["name"].(string)
	return &PreviousInstance{Container: name, Reason: reason, FinishedAt: at}, true
}

// StreamWorkloadLogs merges the live logs of every pod matching a label
// selector (FR-034): one channel, each line prefixed with its pod name. The
// pod set is resolved when the stream starts; the channel closes when all pod
// streams end or ctx is cancelled.
func (c *Client) StreamWorkloadLogs(ctx context.Context, namespace, labelSelector string, tailLines int64, follow bool) <-chan LogLine {
	return c.StreamWorkloadLogsWith(ctx, namespace, labelSelector, LogOptions{TailLines: tailLines, Follow: follow})
}

// StreamWorkloadLogsWith is StreamWorkloadLogs with every option (FR-042).
// With Previous, each pod answers for itself: a pod that has a terminated
// instance sends a Previous line and then that instance's logs, a pod that
// has none sends one NoPrevious line. Both carry the pod's name, so the
// merged view never passes a pod's silence off as "nothing was printed".
func (c *Client) StreamWorkloadLogsWith(ctx context.Context, namespace, labelSelector string, o LogOptions) <-chan LogLine {
	out := make(chan LogLine)
	go func() {
		defer close(out)
		send := func(l LogLine) bool {
			select {
			case out <- l:
				return true
			case <-ctx.Done():
				return false
			}
		}
		podType := model.ResourceType{Version: "v1", Kind: "Pod", Resource: "pods", Namespaced: true}
		pods, err := c.ListSelected(ctx, podType, namespace, labelSelector)
		if err != nil {
			send(LogLine{Err: err, Done: true})
			return
		}
		if len(pods) == 0 {
			send(LogLine{Text: "(no pods match the selector)", Done: true})
			return
		}
		var wg sync.WaitGroup
		for _, p := range pods {
			wg.Add(1)
			go func(p model.ResourceObject) {
				defer wg.Done()
				name := p.Name
				if o.Previous {
					prev, known := PodPreviousInstance(p.Raw, o.Container)
					switch {
					case known && prev == nil:
						send(LogLine{Pod: name, NoPrevious: true})
						return
					case prev != nil:
						if !send(LogLine{Pod: name, Previous: prev}) {
							return
						}
					}
				}
				c.streamPodLogs(ctx, p.Namespace, name, o, func(line LogLine) bool {
					if line.Err != nil {
						send(LogLine{Pod: name, Text: "stream error: " + line.Err.Error()})
						return false
					}
					if line.Text != "" {
						line.Pod, line.Done = name, false
						return send(line)
					}
					return true
				})
			}(p)
		}
		wg.Wait()
		send(LogLine{Done: true})
	}()
	return out
}
