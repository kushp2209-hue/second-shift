package update

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.2.1", "0.2.0", true},
		{"0.2.0", "0.2.0", false},
		{"0.10.0", "0.9.9", true},
		{"0.2.0", "0.2.0-dev", true},
		{"0.2.0-dev", "0.2.0", false},
		{"1.0.0", "0.99.99", true},
		{"junk", "0.1.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q,%q)=%v", c.a, c.b, got)
		}
	}
}

func TestLatestReadsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/o/r/releases/latest" || r.Method != "HEAD" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Location", "https://github.com/o/r/releases/tag/v0.3.1")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	old := BaseURL
	BaseURL = srv.URL
	defer func() { BaseURL = old }()
	v, err := Latest("o/r")
	if err != nil || v != "0.3.1" {
		t.Fatalf("got %q, %v", v, err)
	}
}

func TestLatestNoRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	old := BaseURL
	BaseURL = srv.URL
	defer func() { BaseURL = old }()
	if _, err := Latest("o/r"); err == nil {
		t.Fatal("want error")
	}
}
