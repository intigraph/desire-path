package cli

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// parseSince accepts an absolute timestamp or a positive relative duration.
func parseSinceAt(value string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t, nil
	}
	var duration time.Duration
	var err error
	if strings.HasSuffix(value, "d") {
		var days int64
		days, err = strconv.ParseInt(strings.TrimSuffix(value, "d"), 10, 64)
		if err == nil && (days <= 0 || days > math.MaxInt64/int64(24*time.Hour)) {
			err = fmt.Errorf("day count out of range")
		}
		if err == nil {
			duration = time.Duration(days) * 24 * time.Hour
		}
	} else {
		duration, err = time.ParseDuration(value)
	}
	if err != nil || duration <= 0 {
		return time.Time{}, fmt.Errorf("expected RFC3339 timestamp or positive duration, got %q", value)
	}
	return now.Add(-duration), nil
}
