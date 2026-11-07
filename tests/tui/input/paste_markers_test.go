package input_test

import "testing"

// TestPasteStripsNestedMarkers covers markers that only appear after an
// earlier marker is removed. The minimized case "\x1b[20\x1b[200~0~" loses
// its inner marker first and the remaining edges join into a fresh
// "\x1b[200~", so a single removal pass would leak a marker into the value.
func TestPasteStripsNestedMarkers(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"minimized", "a\x1b[20\x1b[200~0~b", "ab"},
		{"minimized end marker", "\x1b[2\x1b[201~01~", ""},
		{"nested twice", "x\x1b[20\x1b[20\x1b[200~0~0~y", "xy"},
		{"nested end twice", "x\x1b[20\x1b[20\x1b[201~1~0~y", "xy"},
		{"surrounding markers", "left\x1b[201~mid\x1b[200~right", "leftmidright"},
		{"nested across newlines", "\x1b[20\x1b[200~0~\n\x1b[2\x1b[201~01~", "\n"},
		{"plain text untouched", "a[200~b", "a[200~b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newModel(t)
			paste(m, tc.in)
			if got := m.Value(); got != tc.want {
				t.Fatalf("paste(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPasteMarkerNormalizationKeepsNewlineNormalization(t *testing.T) {
	m := newModel(t)
	paste(m, "\x1b[200~one\r\ntwo\rthree\x1b[201~")
	if got, want := m.Value(), "one\ntwo\nthree"; got != want {
		t.Fatalf("value = %q, want %q", got, want)
	}
}
