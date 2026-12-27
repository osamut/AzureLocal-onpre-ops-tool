package main

import "testing"

func TestBrowserURL(t *testing.T) {
	for _, c := range [][3]string{
		{"127.0.0.1:8080", "abc", "http://127.0.0.1:8080/?token=abc"},
		{"0.0.0.0:9000", "", "http://127.0.0.1:9000/"},
		{":8080", "", "http://127.0.0.1:8080/"},
		{"[::1]:8080", "", "http://[::1]:8080/"},
		{"bad", "", ""},
	} {
		if got := browserURL(c[0], c[1]); got != c[2] {
			t.Errorf("%s: got %q want %q", c[0], got, c[2])
		}
	}
}
