package model

import (
	"encoding/json"
	"regexp"
	"strings"
)

// LogLevel is the severity a log line DECLARES about itself (FR-042). The
// logs view colors warnings and errors; every other level, and every line
// that declares none, stays as it is.
type LogLevel int

const (
	// LogLevelNone: no level found, or one that needs no emphasis (info,
	// debug, trace…).
	LogLevelNone LogLevel = iota
	LogLevelWarning
	LogLevelError
)

// Detection reads a bounded head of the line: a level sits in front of the
// message, never megabytes into it.
const (
	logLevelMaxJSON   = 64 * 1024
	logLevelMaxLogfmt = 4 * 1024
	logLevelMaxHead   = 200
	logLevelMaxFields = 8
)

// DetectLogLevel finds the level a log line declares, and only that: a level
// field of a JSON or logfmt line, the klog header, the Go runtime's crash
// header, or a level token in the preamble that precedes the message
// (timestamp, pid, thread, logger). It
// never reads the message itself, so "ERROR" inside a payload colors nothing,
// and the FIRST level wins: an INFO line that quotes an ERROR stays an INFO
// line. When in doubt the answer is LogLevelNone.
func DetectLogLevel(line string) LogLevel {
	s := strings.TrimSpace(line)
	if s == "" {
		return LogLevelNone
	}
	if s[0] == '{' {
		// A JSON line answers through its own level field or not at all.
		return jsonLogLevel(s)
	}
	if m := klogHeader.FindStringSubmatch(s); m != nil {
		switch m[1] {
		case "W":
			return LogLevelWarning
		case "E", "F":
			return LogLevelError
		}
		return LogLevelNone
	}
	// The Go runtime's own crash headers, a fixed format.
	if strings.HasPrefix(s, "panic: ") || strings.HasPrefix(s, "fatal error: ") {
		return LogLevelError
	}
	if lvl, ok := logfmtLogLevel(s); ok {
		return lvl
	}
	return preambleLogLevel(s)
}

// logLevelNames maps the level names loggers print, lowercased. A name that
// maps to LogLevelNone still matters: it ends the search.
var logLevelNames = map[string]LogLevel{
	"trace": LogLevelNone, "trc": LogLevelNone,
	"debug": LogLevelNone, "dbg": LogLevelNone,
	"verbose": LogLevelNone, "fine": LogLevelNone, "finer": LogLevelNone, "finest": LogLevelNone,
	"info": LogLevelNone, "inf": LogLevelNone, "information": LogLevelNone, "notice": LogLevelNone,
	"warn": LogLevelWarning, "warning": LogLevelWarning, "wrn": LogLevelWarning,
	"error": LogLevelError, "err": LogLevelError, "severe": LogLevelError,
	"fatal": LogLevelError, "ftl": LogLevelError, "panic": LogLevelError, "pnc": LogLevelError,
	"critical": LogLevelError, "crit": LogLevelError,
	"alert": LogLevelError, "emerg": LogLevelError, "emergency": LogLevelError,
}

// jsonLevelKeys are the top-level fields that hold a level, most common first.
var jsonLevelKeys = []string{"level", "severity", "lvl", "loglevel", "log.level", "levelname"}

// jsonLogLevel reads the level field of a JSON object line. A string value is
// a level name; a number follows the pino/bunyan scale (40 warn, 50 error,
// 60 fatal), the one numeric convention common in container logs.
func jsonLogLevel(s string) LogLevel {
	if len(s) > logLevelMaxJSON {
		return LogLevelNone
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &fields); err != nil {
		return LogLevelNone
	}
	for _, want := range jsonLevelKeys {
		for key, raw := range fields {
			if !strings.EqualFold(key, want) {
				continue
			}
			var name string
			if json.Unmarshal(raw, &name) == nil {
				return logLevelNames[strings.ToLower(strings.TrimSpace(name))]
			}
			var n float64
			if json.Unmarshal(raw, &n) == nil {
				switch n {
				case 40:
					return LogLevelWarning
				case 50, 60:
					return LogLevelError
				}
			}
			return LogLevelNone
		}
	}
	return LogLevelNone
}

// klogHeader is the fixed klog prefix Kubernetes components print:
// "E1203 10:00:00.123456       1 file.go:42] message".
var klogHeader = regexp.MustCompile(`^([IWEF])\d{4} \d{2}:\d{2}:\d{2}\.\d+ `)

// logfmtFirstPair requires the line to OPEN with a key=value pair, so a
// sentence that merely contains "level=error" is not taken for logfmt.
var logfmtFirstPair = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]*=`)

// logfmtLogLevel reads the level pair of a logfmt line ("time=… level=error
// msg=…"). Quoted values are skipped whole, so a level named inside msg="…"
// is never read.
func logfmtLogLevel(s string) (LogLevel, bool) {
	if !logfmtFirstPair.MatchString(s) {
		return LogLevelNone, false
	}
	if len(s) > logLevelMaxLogfmt {
		s = s[:logLevelMaxLogfmt]
	}
	for i := 0; i < len(s); {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		key := s[start:i]
		if i >= len(s) || s[i] != '=' {
			continue // a bare word, no value
		}
		i++
		var value string
		if i < len(s) && s[i] == '"' {
			i++
			start = i
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' {
					i++
				}
				i++
			}
			if i > len(s) {
				i = len(s)
			}
			value = s[start:i]
			i++
		} else {
			start = i
			for i < len(s) && s[i] != ' ' && s[i] != '\t' {
				i++
			}
			value = s[start:i]
		}
		switch strings.ToLower(key) {
		case "level", "lvl", "severity", "loglevel":
			return logLevelNames[strings.ToLower(value)], true
		}
	}
	// A logfmt line with no level pair declares none; its values are not
	// searched for one.
	return LogLevelNone, true
}

// preambleLogLevel looks for a level token among the first fields of a plain
// text line, and stops at the first field that reads like the message.
//
// A field counts as preamble when it starts with a digit (timestamp, pid),
// holds no letter ("---", "-", "|"), or sits inside brackets ("[main]"). A
// bare word is tolerated only when a separator follows it, the shape of a
// delimited logger name ("… - myapp - ERROR - …"). A level token is a known
// level name in capitals ("ERROR", "WARN:", "ERR") or alone in brackets in
// any case ("[error]", "[Warning]").
func preambleLogLevel(s string) LogLevel {
	if len(s) > logLevelMaxHead {
		s = s[:logLevelMaxHead]
	}
	fields := strings.Fields(s)
	if len(fields) > logLevelMaxFields {
		fields = fields[:logLevelMaxFields]
	}
	inBracket := false
	afterWord := false // the previous token was a bare word awaiting its separator
	for _, field := range fields {
		for field != "" {
			opened := false
			for field != "" && strings.IndexByte("[(<", field[0]) >= 0 {
				opened, inBracket = true, true
				field = field[1:]
			}
			token, closed := field, false
			if j := strings.IndexAny(field, "[]()<>"); j >= 0 {
				token = field[:j]
				if strings.IndexByte("])>", field[j]) >= 0 {
					closed = true
					field = field[j+1:]
				} else {
					field = field[j:]
				}
			} else {
				field = ""
			}
			wasInBracket := inBracket
			if closed {
				inBracket = false
			}
			if token == "" {
				continue
			}
			hasLetter := strings.IndexFunc(token, isASCIILetter) >= 0
			if afterWord {
				if hasLetter || strings.IndexFunc(token, isASCIIDigit) >= 0 {
					return LogLevelNone // word followed by more text: the message began
				}
				afterWord = false
				continue
			}
			if lvl, ok := levelToken(token, opened && closed); ok {
				return lvl
			}
			switch {
			case !hasLetter, isASCIIDigit(rune(token[0])), wasInBracket:
				// preamble: keep looking
			default:
				afterWord = true
			}
		}
	}
	return LogLevelNone
}

// levelToken reports whether a preamble token is a level marker: a known
// level name, optionally followed by ':' ',' or '|', written in capitals or
// standing alone between brackets.
func levelToken(token string, bracketed bool) (LogLevel, bool) {
	end := strings.IndexFunc(token, func(r rune) bool { return !isASCIILetter(r) })
	name, rest := token, ""
	if end >= 0 {
		name, rest = token[:end], token[end:]
	}
	if name == "" || (rest != "" && strings.IndexByte(":,|", rest[0]) < 0) {
		return LogLevelNone, false
	}
	lvl, known := logLevelNames[strings.ToLower(name)]
	if !known {
		return LogLevelNone, false
	}
	if !bracketed && name != strings.ToUpper(name) {
		return LogLevelNone, false
	}
	return lvl, true
}

func isASCIILetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }
