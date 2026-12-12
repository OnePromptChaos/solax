package agent

import (
	"strings"

	"github.com/austiecodes/solax/pkg/protocol"
)

func Reminder(text string) string {
	return "<system-reminder>\n" + text + "\n</system-reminder>"
}

func InlineReminders(in protocol.Input) string {
	parts := make([]string, 0, len(in.Reminders)+1)
	for _, r := range in.Reminders {
		parts = append(parts, Reminder(r))
	}
	if in.Text() != "" {
		parts = append(parts, in.Text())
	}
	return strings.Join(parts, "\n\n")
}
