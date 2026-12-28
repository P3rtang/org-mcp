package orgmcp

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
)

type ScheduleStatus int

const (
	Deadline ScheduleStatus = iota
	Scheduled
	Closed
)

var (
	DeadlineValue  = "DEADLINE"
	ScheduledValue = "SCHEDULED"
	ClosedValue    = "CLOSED"
)

func NewScheduleStatus(str string) (ScheduleStatus, error) {
	switch strings.ToUpper(strings.TrimSpace(str)) {
	case "DEADLINE":
		return Deadline, nil
	case "SCHEDULED":
		return Scheduled, nil
	case "CLOSED":
		return Closed, nil
	default:
		return 0, fmt.Errorf(orgmcp_types.INVALID_SCHEDULE_KEYWORD, str)
	}
}

func (s *ScheduleStatus) UnmarshalJSON(data []byte) (err error) {
	schedule, err := NewScheduleStatus(strings.Trim(string(data), "\""))
	s = &schedule

	return
}

func (s ScheduleStatus) String() string {
	return ScheduleKeywords[s]
}

var ScheduleKeywords = []string{"DEADLINE", "SCHEDULED", "CLOSED"}
var OrderedSchedules = []ScheduleStatus{Scheduled, Deadline, Closed}

type Schedule struct {
	Values map[ScheduleStatus]struct {
		T        time.Time
		withTime bool
	}

	parent *Header
}

func NewSchedule(parent *Header) Schedule {
	return Schedule{
		Values: make(map[ScheduleStatus]struct {
			T        time.Time
			withTime bool
		}),
		parent: parent,
	}
}

func NewScheduleFromReader(reader *reader.PeekReader) option.Option[Schedule] {
	schedule := Schedule{}
	schedule.Values = make(map[ScheduleStatus]struct {
		T        time.Time
		withTime bool
	})

	// Tolerate blank lines between the heading and its planning
	// line: hand-written files often separate them, and orphaning
	// the line would silently drop the structured schedule.
	for {
		peeked, peekErr := reader.PeekBytes('\n')
		if peekErr != nil || strings.TrimSpace(string(peeked)) != "" {
			break
		}
		reader.Discard()
	}

	// Consume every consecutive planning line (SCHEDULED, DEADLINE
	// and CLOSED may share one line or sit on separate lines —
	// hand-written files do both; reading only the first line
	// orphaned the rest as plain text). Each line is regex-searched
	// for all three keywords; a line matching none ends planning.
	parseLine := func(content string) int {
		count := 0

		apply := func(status ScheduleStatus, keyword, open, close string) {
			pattern := regexp.MustCompile(`(?i)` + keyword + `:\s*` + regexp.QuoteMeta(open) + `([^` + regexp.QuoteMeta(close) + `]+)` + regexp.QuoteMeta(close))
			matches := pattern.FindStringSubmatch(content)

			if len(matches) < 2 {
				return
			}

			if t, ok := parseScheduleDateText(matches[1]); ok {
				schedule.Values[status] = struct {
					T        time.Time
					withTime bool
				}{T: t, withTime: scheduleHasTime(content, keyword)}

				count++
			}
		}

		apply(Scheduled, "SCHEDULED", "<", ">")
		apply(Deadline, "DEADLINE", "<", ">")
		apply(Closed, "CLOSED", "[", "]")

		return count
	}

	for {
		bytes, err := reader.PeekBytes('\n')

		if err != nil && len(bytes) == 0 {
			break
		}

		if parseLine(string(bytes)) == 0 {
			break
		}

		reader.Discard()
		// Tolerate blank lines between planning lines too.
		for {
			peeked, peekErr := reader.PeekBytes('\n')
			if peekErr != nil || strings.TrimSpace(string(peeked)) != "" {
				break
			}
			reader.Discard()
		}
	}

	if len(schedule.Values) == 0 {
		return option.None[Schedule]()
	}

	return option.Some(schedule)
}

func parseScheduleDateText(text string) (time.Time, bool) {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return time.Time{}, false
	}
	datePart := fields[0]
	for _, field := range fields[1:] {
		for _, layout := range []string{"15:04:05", "15:04"} {
			if t, err := time.Parse("2006-01-02 "+layout, datePart+" "+field); err == nil {
				return t, true
			}
		}
	}
	if t, err := time.Parse("2006-01-02", datePart); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func scheduleHasTime(content, keyword string) bool {
	pattern := regexp.MustCompile(`(?i)` + keyword + `:\s*[<\[]([^\]>]+)[>\]]`)
	match := pattern.FindStringSubmatch(content)
	if len(match) < 2 {
		return false
	}
	for _, field := range strings.Fields(match[1]) {
		if strings.Contains(field, ":") {
			return true
		}
	}
	return false
}

func (s *Schedule) Render(builder *strings.Builder) {
	// Indent according to parent's child indent level
	// subtract 1 to account for the space before the schedule keywords bound to a minimum of 0
	builder.WriteString(strings.Repeat(" ", max(s.parent.ChildIndentLevel()-1, 0)))

	for _, status := range OrderedSchedules {
		t := s.Values[status]
		if t.T.IsZero() {
			continue
		}

		builder.WriteString(" ")
		builder.WriteString(status.String())
		builder.WriteString(": ")

		if status == Closed {
			builder.WriteRune('[')
		} else {
			builder.WriteRune('<')
		}

		builder.WriteString(t.T.Format("2006-01-02"))
		builder.WriteRune(' ')
		builder.WriteString(t.T.Weekday().String()[:3])

		if t.withTime {
			builder.WriteRune(' ')
			builder.WriteString(t.T.Format("15:04"))
		}

		if status == Closed {
			builder.WriteRune(']')
		} else {
			builder.WriteRune('>')
		}
	}

	builder.WriteString("\n")
}

func (s Schedule) AppendSchedule(status ScheduleStatus, t time.Time, withTime bool) Schedule {
	s.Values[status] = struct {
		T        time.Time
		withTime bool
	}{
		T:        t,
		withTime: withTime,
	}

	return s
}
