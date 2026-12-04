package plays

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

var now = time.Date(2026, time.December, 4, 12, 0, 0, 0, time.UTC)

func event(playedAt time.Time) Event {
	return Event{EventID: uuid.New(), ItemID: uuid.New(), PlayedAt: playedAt}
}

func TestValidateAcceptsLateAndOfflineEvents(t *testing.T) {
	events := []Event{event(now.Add(-30 * 24 * time.Hour)), event(now), event(now.Add(MaxClockSkew))}
	if err := Validate(events, now); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateRejectsBadBatches(t *testing.T) {
	tooMany := make([]Event, MaxBatch+1)
	for i := range tooMany {
		tooMany[i] = event(now)
	}
	noEventID, noItemID := event(now), event(now)
	noEventID.EventID = uuid.Nil
	noItemID.ItemID = uuid.Nil

	cases := map[string]struct {
		events []Event
		want   error
	}{
		"empty batch":          {nil, ErrInvalidBatch},
		"over the batch limit": {tooMany, ErrTooManyEvents},
		"missing event_id":     {[]Event{noEventID}, ErrInvalidBatch},
		"missing item_id":      {[]Event{noItemID}, ErrInvalidBatch},
		"missing played_at":    {[]Event{event(time.Time{})}, ErrInvalidBatch},
		"played in the future": {[]Event{event(now.Add(MaxClockSkew + time.Second))}, ErrInvalidBatch},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Validate(c.events, now); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}
