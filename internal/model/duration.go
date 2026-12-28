package model

import (
	"database/sql/driver"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

type Duration time.Duration

func (d Duration) Value() (driver.Value, error) {
	return time.Duration(d).String(), nil
}

func (d *Duration) Scan(value interface{}) error {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return fmt.Errorf("cannot sql.Scan() PgDuration from: %#v", value)
	}

	// PostgreSQL's default IntervalStyle emits values such as "7 days" and
	// "1 day 02:03:04.5". pgtype understands both those and plain 168:00:00
	// clock values that earlier scans accepted.
	var interval pgtype.Interval
	if err := interval.Scan(text); err != nil {
		return fmt.Errorf("cannot parse PgDuration %q: %w", text, err)
	}
	if interval.Months != 0 {
		return fmt.Errorf("cannot represent PgDuration with months as time.Duration: %q", text)
	}

	const microsPerDay = int64(24 * time.Hour / time.Microsecond)
	days := int64(interval.Days)
	if days > math.MaxInt64/microsPerDay || days < math.MinInt64/microsPerDay {
		return fmt.Errorf("PgDuration %q overflows time.Duration", text)
	}
	dayMicros := days * microsPerDay
	if interval.Microseconds > 0 && dayMicros > math.MaxInt64-interval.Microseconds ||
		interval.Microseconds < 0 && dayMicros < math.MinInt64-interval.Microseconds {
		return fmt.Errorf("PgDuration %q overflows time.Duration", text)
	}
	totalMicros := dayMicros + interval.Microseconds
	const microsPerNanosecond = int64(time.Microsecond / time.Nanosecond)
	if totalMicros > math.MaxInt64/microsPerNanosecond || totalMicros < math.MinInt64/microsPerNanosecond {
		return fmt.Errorf("PgDuration %q overflows time.Duration", text)
	}

	*d = Duration(time.Duration(totalMicros) * time.Microsecond)
	return nil
}
