package repository

import "time"

func (p NotificationPreferences) NextAllowedTime(now time.Time) time.Time {
	if !p.QuietHours {
		return now
	}
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return now
	}
	local := now.In(loc)
	h := local.Hour()
	quiet := p.QuietStart < p.QuietEnd && h >= p.QuietStart && h < p.QuietEnd || p.QuietStart > p.QuietEnd && (h >= p.QuietStart || h < p.QuietEnd)
	if !quiet {
		return now
	}
	day := local.Day()
	if p.QuietStart > p.QuietEnd && h >= p.QuietStart {
		day++
	}
	return time.Date(local.Year(), local.Month(), day, p.QuietEnd, 0, 0, 0, loc)
}
