package agent

import (
	"strings"

	"github.com/austiecodes/solax/pkg/ir"
)

func Reminder(text string) string {
	return "<system-reminder>\n" + text + "\n</system-reminder>"
}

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
