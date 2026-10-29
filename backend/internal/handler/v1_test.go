package handler

import "testing"

func TestParseSize(t *testing.T) {
	cases := []struct {
		in       string
		w, h     int
		explicit bool
		bad      bool
	}{
		{"", 1024, 1024, false, false},
		{"auto", 1024, 1024, false, false},
		{"1024x1024", 1024, 1024, true, false},
		{"1024x1536", 1024, 1536, true, false},
		{"2K", 2048, 2048, true, false},
		{"4k", 4096, 4096, true, false},
		{"64x64", 64, 64, true, false},
		{"1x1", 0, 0, false, true},
		{"abc", 0, 0, false, true},
		{"999999x1", 0, 0, false, true},
	}
	for _, c := range cases {
		w, h, explicit, err := parseSize(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("parseSize(%q) expected error", c.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseSize(%q) error: %v", c.in, err)
			continue
		}
		if w != c.w || h != c.h || explicit != c.explicit {
			t.Errorf("parseSize(%q) = (%d,%d,%v), want (%d,%d,%v)",
				c.in, w, h, explicit, c.w, c.h, c.explicit)
		}
	}
}

func TestRatioString(t *testing.T) {
	cases := map[[2]int]string{
		{1024, 1024}: "1:1",
		{1024, 1536}: "2:3",
		{3840, 2160}: "16:9",
	}
	for in, want := range cases {
		if got := ratioString(in[0], in[1]); got != want {
			t.Errorf("ratioString(%d,%d) = %q, want %q", in[0], in[1], got, want)
		}
	}
}
