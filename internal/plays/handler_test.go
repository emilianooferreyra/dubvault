package plays

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/platform/auth"
)

type fakeRecorder struct {
	got    []Event
	result Result
	err    error
}

func (f *fakeRecorder) Record(_ context.Context, _ uuid.UUID, events []Event) (Result, error) {
	f.got = events
	return f.result, f.err
}

type fakeSaver struct {
	got    Progress
	stored Progress
	err    error
}

func (f *fakeSaver) Save(_ context.Context, _, _ uuid.UUID, p Progress) (Progress, error) {
	f.got = p
	return f.stored, f.err
}

const userHeader = "00000000-0000-0000-0000-000000000001"

func serve(t *testing.T, rec Recorder, saver ProgressSaver, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	h := NewHandler(rec, saver, slog.New(slog.DiscardHandler))
	h.now = func() time.Time { return now }
	mux := http.NewServeMux()
	h.Register(mux, auth.Middleware)

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("X-User-ID", userHeader)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func code(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not JSON: %q", w.Body)
	}
	return body.Error.Code
}

func TestPostPlaysRecordsTheBatch(t *testing.T) {
	rec := &fakeRecorder{result: Result{Accepted: 1, Duplicates: 1}}
	body := `{"events":[
		{"event_id":"0193a000-0000-7000-8000-000000000001","item_id":"0193a000-0000-7000-8000-0000000000aa","collection_id":null,"played_at":"2026-12-04T11:00:00Z"},
		{"event_id":"0193a000-0000-7000-8000-000000000002","item_id":"0193a000-0000-7000-8000-0000000000aa","collection_id":"0193a000-0000-7000-8000-0000000000cc","played_at":"2026-12-04T08:03:00-03:00"}]}`

	w := serve(t, rec, &fakeSaver{}, http.MethodPost, "/me/plays", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"accepted":1,"duplicates":1,"rejected":0}` {
		t.Errorf("body = %s", got)
	}
	if len(rec.got) != 2 || rec.got[0].CollectionID != nil || rec.got[1].CollectionID == nil {
		t.Fatalf("recorded events = %+v", rec.got)
	}
	if want := time.Date(2026, time.December, 4, 11, 3, 0, 0, time.UTC); !rec.got[1].PlayedAt.Equal(want) {
		t.Errorf("played_at = %v, want %v", rec.got[1].PlayedAt, want)
	}
}

func TestPostPlaysRejectsBadBodies(t *testing.T) {
	valid := `{"event_id":"0193a000-0000-7000-8000-000000000001","item_id":"0193a000-0000-7000-8000-0000000000aa","played_at":"2026-12-04T11:00:00Z"}`
	many := strings.TrimSuffix(strings.Repeat(valid+",", MaxBatch+1), ",")
	cases := map[string]struct {
		body, code string
	}{
		"not JSON":         {"{", "invalid_body"},
		"unknown field":    {`{"events":[],"extra":1}`, "invalid_body"},
		"bad UUID":         {`{"events":[{"event_id":"x","item_id":"y","played_at":"2026-12-04T11:00:00Z"}]}`, "invalid_body"},
		"empty batch":      {`{"events":[]}`, "invalid_event"},
		"future played_at": {`{"events":[{"event_id":"0193a000-0000-7000-8000-000000000001","item_id":"0193a000-0000-7000-8000-0000000000aa","played_at":"2027-01-01T00:00:00Z"}]}`, "invalid_event"},
		"over 500 events":  {`{"events":[` + many + `]}`, "too_many_events"},
		"two JSON values":  {`{"events":[` + valid + `]}{}`, "invalid_body"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rec := &fakeRecorder{}
			w := serve(t, rec, &fakeSaver{}, http.MethodPost, "/me/plays", c.body)
			if w.Code != http.StatusBadRequest || code(t, w) != c.code {
				t.Fatalf("status = %d, body %s; want 400 %s", w.Code, w.Body, c.code)
			}
			if rec.got != nil {
				t.Fatal("an invalid batch reached the recorder")
			}
		})
	}
}

func TestPutProgressReturnsStoredProgress(t *testing.T) {
	stored := Progress{PositionMs: 90000, UpdatedAt: now.Add(-time.Minute)}
	saver := &fakeSaver{stored: stored}
	w := serve(t, &fakeRecorder{}, saver, http.MethodPut, "/me/episodes/"+uuid.NewString()+"/progress",
		`{"position_ms":42000,"updated_at":"2026-12-04T11:50:00Z"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if saver.got.PositionMs != 42000 {
		t.Errorf("saved position_ms = %d, want 42000", saver.got.PositionMs)
	}
	var got Progress
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got != stored {
		t.Fatalf("body = %s, want the stored progress %+v", w.Body, stored)
	}
}

func TestPutProgressMapsErrors(t *testing.T) {
	body := `{"position_ms":1000,"updated_at":"2026-12-04T11:50:00Z"}`
	cases := map[string]struct {
		err    error
		target string
		body   string
		status int
		code   string
	}{
		"invalid id":     {nil, "/me/episodes/nope/progress", body, 400, "invalid_id"},
		"bad body":       {nil, "/me/episodes/" + uuid.NewString() + "/progress", `{"position_ms":"x"}`, 400, "invalid_body"},
		"not found":      {ErrNotFound, "/me/episodes/" + uuid.NewString() + "/progress", body, 404, "not_found"},
		"not an episode": {ErrNotEpisode, "/me/episodes/" + uuid.NewString() + "/progress", body, 400, "not_an_episode"},
		"invalid values": {ErrInvalidProgress, "/me/episodes/" + uuid.NewString() + "/progress", body, 400, "invalid_progress"},
		"unknown user":   {ErrUnknownUser, "/me/episodes/" + uuid.NewString() + "/progress", body, 401, "unauthorized"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := serve(t, &fakeRecorder{}, &fakeSaver{err: c.err}, http.MethodPut, c.target, c.body)
			if w.Code != c.status || code(t, w) != c.code {
				t.Fatalf("status = %d, body %s; want %d %s", w.Code, w.Body, c.status, c.code)
			}
		})
	}
}
