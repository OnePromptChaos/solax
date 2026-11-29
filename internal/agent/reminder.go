package agent

import (
	"strings"

	"github.com/austiecodes/solax/pkg/ir"
)

// Reminder puts the text of a reminder in a <system-reminder> tag, as
// Claude Code marks system text in a user message. Models of other
// providers read the tag too.
func Reminder(text string) string {
	return "<system-reminder>\n" + text + "\n</system-reminder>"
}

// InlineReminders returns the text of in after its reminders, each in a
// Reminder tag, for an API with no channel for system text.
func InlineReminders(in ir.Input) string {
	if len(in.Reminders) == 0 {
		return in.Text
	}
	parts := make([]string, 0, len(in.Reminders)+1)
	for _, r := range in.Reminders {
		parts = append(parts, Reminder(r))
	}
	return strings.Join(append(parts, in.Text), "\n\n")
}
