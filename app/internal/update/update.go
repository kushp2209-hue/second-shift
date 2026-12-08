// Package update checks GitHub for a newer release. It asks one question,
// "what is the latest tag?", by following github.com's own redirect, so it
// sends nothing about the user and needs no API key or rate-limit budget.
package update

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var client = &http.Client{
	Timeout: 10 * time.Second,
	// Read the redirect instead of following it.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// BaseURL is github.com; tests point it at a local server.
var BaseURL = "https://github.com"

// Latest returns the newest release's version (without the "v") for
// owner/name, read from the /releases/latest redirect.
func Latest(repo string) (string, error) {
	req, err := http.NewRequest("HEAD", BaseURL+"/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "second-shift-update-check")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	i := strings.LastIndex(loc, "/tag/")
	if i < 0 {
		return "", fmt.Errorf("no release found (%s)", resp.Status)
	}
	v := strings.TrimPrefix(loc[i+len("/tag/"):], "v")
	if _, err := parse(v); err != nil {
		return "", err
	}
	return v, nil
}

// Newer reports whether version a is newer than b. Development builds
// ("0.2.0-dev") count as older than the release with the same number.
func Newer(a, b string) bool {
	pa, err1 := parse(a)
	pb, err2 := parse(b)
	if err1 != nil || err2 != nil {
		return false
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return pa[3] > pb[3] // 1 = release, 0 = pre-release
}

func parse(v string) ([4]int, error) {
	var out [4]int
	out[3] = 1
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		if v[i] == '-' {
			out[3] = 0
		}
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, errors.New("not a version: " + v)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, errors.New("not a version: " + v)
		}
		out[i] = n
	}
	return out, nil
}
