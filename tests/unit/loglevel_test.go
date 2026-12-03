package unit

import (
	"strings"
	"testing"

	"github.com/iadvize/idz-k8s/internal/model"
)

// TestDetectLogLevel (FR-042): a line is colored only for the level it
// declares about itself, in the formats container logs actually use.
func TestDetectLogLevel(t *testing.T) {
	const (
		none = model.LogLevelNone
		warn = model.LogLevelWarning
		fail = model.LogLevelError
	)
	cases := []struct {
		name string
		line string
		want model.LogLevel
	}{
		// JSON: the level field, by name or on the pino/bunyan scale.
		{"json level", `{"level":"error","msg":"boom"}`, fail},
		{"json level uppercase", `{"time":"2026-12-03T10:00:00Z","level":"WARN","msg":"slow"}`, warn},
		{"json severity", `{"severity":"CRITICAL","message":"down"}`, fail},
		{"json key case", `{"Level":"Warning","msg":"x"}`, warn},
		{"json lvl", `{"lvl":"fatal"}`, fail},
		{"json pino error", `{"level":50,"time":1700000000000,"msg":"boom"}`, fail},
		{"json pino warn", `{"level":40,"msg":"slow"}`, warn},
		{"json pino info", `{"level":30,"msg":"ok"}`, none},
		{"json info", `{"level":"info","msg":"an ERROR was avoided"}`, none},
		{"json level wins over severity", `{"severity":"error","level":"info"}`, none},
		{"json without level", `{"msg":"ERROR in payload","status":"error"}`, none},
		{"json nested level is payload", `{"msg":"x","data":{"level":"error"}}`, none},
		{"json invalid", `{"level":"error"`, none},
		{"json unknown number", `{"level":3}`, none},

		// logfmt: the level pair, never a quoted value.
		{"logfmt", `time=2026-12-03T10:00:00Z level=error msg="boom"`, fail},
		{"logfmt slog", `time=2026-12-03T10:00:00Z level=WARN msg=slow`, warn},
		{"logfmt quoted value", `ts=1 lvl="warning" msg=x`, warn},
		{"logfmt info", `level=info msg="level=error is what the client sent"`, none},
		{"logfmt level only inside msg", `ts=1 msg="level=error"`, none},
		{"logfmt escaped quote", `ts=1 msg="say \"hi\" level=error" level=debug`, none},
		{"sentence with a pair", `the client sent level=error to us`, none},

		// klog (Kubernetes components) and the Go runtime.
		{"klog error", `E1203 10:00:00.123456       1 reflector.go:150] failed to list`, fail},
		{"klog warning", `W1203 10:00:00.123456       1 warnings.go:70] deprecated`, warn},
		{"klog info", `I1203 10:00:00.123456       1 main.go:1] ERROR budget is fine`, none},
		{"go panic", `panic: runtime error: index out of range [3] with length 3`, fail},
		{"go fatal", `fatal error: concurrent map writes`, fail},

		// Plain text: a level token in the preamble.
		{"bare", `ERROR something broke`, fail},
		{"colon", `WARNING: disk almost full`, warn},
		{"bracketed", `[ERROR] something broke`, fail},
		{"bracketed lowercase", `2026/12/03 10:00:00 [error] 12#12: *1 connect() failed`, fail},
		{"bracketed mixed case", `[Warning] slow query`, warn},
		{"logback", `10:00:00.123 [main] ERROR c.i.Service - boom`, fail},
		{"log4j", `2026-12-03 10:00:00,123 WARN  [worker-1] c.i.Service - slow`, warn},
		{"spring", `2026-12-03T10:00:00.123+01:00  WARN 1 --- [app] [main] o.s.b.Foo : slow`, warn},
		{"python default", `2026-12-03 10:00:00,123 - myapp - ERROR - boom`, fail},
		{"python basic", `ERROR:root:boom`, fail},
		{"zerolog console", `10:00AM ERR boom error="x"`, fail},
		{"zerolog warn", `10:00AM WRN slow`, warn},
		{"envoy", `[2026-12-03 10:00:00.123][12][warning][config] bad listener`, warn},
		{"envoy critical", `[2026-12-03 10:00:00.123][12][critical][main] crash`, fail},
		{"fatal", `2026-12-03 10:00:00 FATAL out of memory`, fail},
		{"level then payload level", `2026-12-03 10:00:00 INFO upstream answered ERROR`, none},
		{"debug stops the search", `DEBUG retry after ERROR`, none},

		// Never on a guess.
		{"payload mention", `request failed with ERROR code`, none},
		{"lowercase bare", `error connecting to the database`, none},
		{"capitalized bare", `Error: Cannot find module 'x'`, none},
		{"constant name", `ERROR_CODE=5 received`, none},
		{"path", `10.0.0.1 - - [03/Dec/2026:10:00:00 +0000] "GET /ERROR HTTP/1.1" 500 12`, none},
		{"word before level", `handler ERROR something`, none},
		{"plural", `ERRORS found: 0`, none},
		{"level too far", `1 2 3 4 5 6 7 8 9 ERROR late`, none},
		{"stack frame", `	at com.iadvize.Service.run(Service.java:42)`, none},
		{"empty", ``, none},
		{"blank", `   `, none},
	}
	for _, c := range cases {
		if got := model.DetectLogLevel(c.line); got != c.want {
			t.Errorf("%s: DetectLogLevel(%q) = %d, want %d", c.name, c.line, got, c.want)
		}
	}
}

// TestDetectLogLevelBounded: a level is looked for at the head of the line
// only, whatever the size of the line.
func TestDetectLogLevelBounded(t *testing.T) {
	huge := strings.Repeat("x", 300) + " ERROR"
	if got := model.DetectLogLevel(huge); got != model.LogLevelNone {
		t.Fatalf("a level 300 bytes into the line is payload, got %d", got)
	}
	big := `{"level":"error","blob":"` + strings.Repeat("a", 100*1024) + `"}`
	if got := model.DetectLogLevel(big); got != model.LogLevelNone {
		t.Fatalf("an oversized JSON line is not parsed, got %d", got)
	}
}
