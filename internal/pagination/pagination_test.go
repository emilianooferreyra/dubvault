package pagination

import (
	"errors"
	"testing"
)

type sample struct {
	V  int    `json:"v"`
	ID string `json:"id"`
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	in := sample{V: 42, ID: "abc"}
	c, err := Encode(in)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var out sample
	if err := Decode(c, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out != in {
		t.Errorf("round trip = %+v, want %+v", out, in)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	cases := map[string]string{
		"not base64":    "%%%",
		"not json":      "bm90LWpzb24",        // "not-json"
		"space inside":  "eyJ4Ijox fQ",        // not valid base64url
		"extra field":   "eyJ2IjoxLCJ6IjoyfQ", // {"v":1,"z":2}
		"trailing data": "eyJ2IjoxfWp1bms",    // {"v":1}junk
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var out sample
			if err := Decode(c, &out); !errors.Is(err, ErrInvalidCursor) {
				t.Errorf("err = %v, want ErrInvalidCursor", err)
			}
		})
	}
}

func TestParseLimit(t *testing.T) {
	cases := []struct {
		raw     string
		want    int
		wantErr bool
	}{
		{"", DefaultLimit, false},
		{"1", 1, false},
		{"50", 50, false},
		{"100", 100, false},
		{"500", MaxLimit, false},
		{"0", 0, true},
		{"-3", 0, true},
		{"ten", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseLimit(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseLimit(%q) err = %v, wantErr %v", tc.raw, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseLimit(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}
