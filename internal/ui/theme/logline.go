package theme

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/iadvize/idz-k8s/internal/model"
)

// LogLine styles the text of one log line by the level it declares (FR-042):
// the error style for errors, the warning style for warnings, nothing
// otherwise. The text itself is never changed: the level word that gave the
// line its color is still there to read when the terminal shows no color.
//
// A line the application already colored is left alone (its own reset codes
// would cut the style short), and tabs are kept as they came so colored and
// plain lines stay aligned.
func (t Theme) LogLine(level model.LogLevel, text string) string {
	var st lipgloss.Style
	switch level {
	case model.LogLevelError:
		st = t.Error
	case model.LogLevelWarning:
		st = t.Warning
	default:
		return text
	}
	if text == "" || strings.Contains(text, "\x1b") {
		return text
	}
	return st.TabWidth(lipgloss.NoTabConversion).Render(text)
}

// LogAside styles what the logs view adds around the lines: the timestamp
// column and the notes idz-k8s writes about the stream.
func (t Theme) LogAside(text string) string {
	return t.Faint.TabWidth(lipgloss.NoTabConversion).Render(text)
}
