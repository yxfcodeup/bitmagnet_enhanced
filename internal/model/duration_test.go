package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDurationScanAcceptsPostgresIntervalText(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  time.Duration
	}{
		{name: "clock format", value: "168:00:00", want: 168 * time.Hour},
		{name: "default interval style days", value: "7 days", want: 7 * 24 * time.Hour},
		{name: "days and time", value: "1 day 02:03:04.5", want: 26*time.Hour + 3*time.Minute + 4500*time.Millisecond},
		{name: "byte string", value: []byte("7 days"), want: 7 * 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got Duration
			require.NoError(t, got.Scan(tt.value))
			require.Equal(t, Duration(tt.want), got)
		})
	}
}

func TestDurationScanRejectsCalendarMonths(t *testing.T) {
	var got Duration
	require.Error(t, got.Scan("1 mon"))
}
