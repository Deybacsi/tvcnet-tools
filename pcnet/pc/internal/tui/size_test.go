// SPDX-License-Identifier: GPL-3.0-or-later

package tui

import "testing"

func TestFormatSize(t *testing.T) {
	cases := map[int64]string{
		0:                 "0 b",
		999:               "999 b",
		3016:              "3 016 b",
		99_999:            "99 999 b",
		100_000:           "100 kb",
		640_400:           "640 kb",
		999_499:           "999 kb",
		999_500:           "1 Mb",
		1_000_000:         "1 Mb",
		12_600_000:        "13 Mb",
		999_499_999:       "999 Mb",
		1_000_000_000:     "1 Gb",
		2_400_000_000:     "2 Gb",
		1_234_000_000_000: "1 234 Gb",
	}
	for n, want := range cases {
		if got := formatSize(n); got != want {
			t.Errorf("formatSize(%d) = %q, kell %q", n, got, want)
		}
	}
}
