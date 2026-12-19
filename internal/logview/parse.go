package logview

import (
	"regexp"
	"strconv"
	"strings"

	"dmed/internal/tableview"
)

// shortLine is the journalctl -o short shape: "Dec 19 12:34:56 host
// unit[pid]: message". A journal that answers nothing structured is still
// readable; the row keeps the fields the line actually named and never
// guesses a journald field the engine did not send.
var shortLine = regexp.MustCompile(`^([A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+(\S+)\s+([^\[:]+?)(?:\[(\d+)\])?:\s?(.*)$`)

// Parse turns one line into a record. JSON objects go through the table
// viewer's decoder, so both readers agree on what a JSONL value is. Plain
// lines are the -o short fallback and keep the raw text in MESSAGE.
func Parse(raw string) Record {
	if fields, ok := tableview.DecodeJSONObject(raw); ok {
		r := Record{
			Raw:     raw,
			Fields:  fields,
			Message: firstNonEmpty(fields["MESSAGE"], fields["message"], fields["msg"]),
			Source:  firstNonEmpty(fields["SYSLOG_IDENTIFIER"], fields["_COMM"], fields["unit"], fields["source"]),
			Time:    firstNonEmpty(fields["__REALTIME_TIMESTAMP"], fields["_SOURCE_REALTIME_TIMESTAMP"], fields["timestamp"], fields["time"]),
			json:    true,
		}
		r.Level = levelFromFields(fields)
		return r
	}
	return parseShort(raw)
}

func parseShort(raw string) Record {
	r := Record{Raw: raw, Fields: map[string]string{}, Level: LevelAny, Message: raw}
	if m := shortLine.FindStringSubmatch(raw); m != nil {
		r.short = true
		r.Time = m[1]
		r.Fields["host"] = m[2]
		r.Source = strings.TrimSpace(m[3])
		r.Fields["SYSLOG_IDENTIFIER"] = r.Source
		if m[4] != "" {
			r.Fields["_PID"] = m[4]
		}
		r.Message = m[5]
		r.Fields["MESSAGE"] = r.Message
	}
	r.Level = levelFromText(r.Message)
	return r
}

func levelFromFields(fields map[string]string) Level {
	for _, key := range []string{"PRIORITY", "priority", "level", "LEVEL", "severity", "SEVERITY", "levelname", "LEVELNAME"} {
		v, ok := fields[key]
		if !ok {
			continue
		}
		if l, ok := levelFromName(strings.TrimSpace(v)); ok {
			return l
		}
		// journald writes PRIORITY as 0..7; our Level starts at 1 so that
		// the zero value of a Filter means "any severity".
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 && n < len(levelNames) {
			return Level(n + 1)
		}
	}
	return levelFromText(fields["MESSAGE"])
}

func levelFromText(text string) Level {
	word := strings.ToLower(text)
	for _, name := range []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"} {
		if strings.Contains(word, name) {
			if l, ok := levelFromName(name); ok {
				return l
			}
		}
	}
	return LevelAny
}

func levelFromName(name string) (Level, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "emerg", "emergency", "fatal", "panic":
		return LevelEmergency, true
	case "alert":
		return LevelAlert, true
	case "crit", "critical":
		return LevelCritical, true
	case "err", "error":
		return LevelError, true
	case "warning", "warn":
		return LevelWarning, true
	case "notice":
		return LevelNotice, true
	case "info", "information":
		return LevelInfo, true
	case "debug", "trace":
		return LevelDebug, true
	}
	return LevelAny, false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
