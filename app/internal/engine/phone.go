package engine

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"secondshift/internal/brand"
	"secondshift/internal/core"
)

// Sender delivers one phone notification. The default posts to ntfy.
type Sender func(server, topic string, ev core.Event) error

var httpClient = &http.Client{Timeout: 8 * time.Second}

// NtfySend publishes a message with ntfy's simple HTTP API: POST the body
// to <server>/<topic>, with Title/Tags headers.
func NtfySend(server, topic string, ev core.Event) error {
	req, err := http.NewRequest("POST", strings.TrimRight(server, "/")+"/"+url.PathEscape(topic), strings.NewReader(ev.Body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", ev.Title)
	tags := map[string]string{"waiting": "raising_hand", "done": "white_check_mark", "stopped": "warning", "test": "crescent_moon"}
	if t := tags[ev.Kind]; t != "" {
		req.Header.Set("Tags", t)
	}
	if ev.Kind == "waiting" || ev.Kind == "stopped" {
		req.Header.Set("Priority", "high")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy answered %s", resp.Status)
	}
	return nil
}

// TopicURL is the web address of a topic (also what the QR code holds).
func TopicURL(server, topic string) string { return strings.TrimRight(server, "/") + "/" + topic }

// WritePhoneSetupPage writes a small local web page that shows how to
// subscribe on a phone, with a QR code, and returns its path.
func WritePhoneSetupPage(dir, server, topic string) (string, error) {
	link := TopicURL(server, topic)
	png, err := qrcode.Encode(link, qrcode.Medium, 320)
	if err != nil {
		return "", err
	}
	qr := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	e := html.EscapeString
	var b bytes.Buffer
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Phone notifications: Second Shift</title>
<style>
body{font:17px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:#12102a;color:#ecebff;margin:0;padding:40px 20px}
main{max-width:640px;margin:0 auto}h1{font-size:30px;margin:0 0 6px}p,li{color:#c9c6ee}
code{background:#201d4a;border:1px solid #34306a;border-radius:6px;padding:3px 8px;font-size:16px;color:#ffd27a;word-break:break-all}
.qr{background:#fff;border-radius:14px;padding:12px;width:220px;height:220px;display:block;margin:18px 0}
a{color:#ffb547}ol li{margin:8px 0}.small{font-size:14px;color:#9d99c9}
</style></head><body><main>
<h1>Get a ping on your phone</h1>
<p>Second Shift will tell your phone when your agents finish, when Claude Code is waiting for you, and when it had to stop for battery or heat. It uses <a href="https://ntfy.sh">ntfy</a>, a free notification service that needs no account.</p>
<ol>
<li>Install the free <strong>ntfy</strong> app: <a href="https://apps.apple.com/app/ntfy/id1625396347">iPhone</a> or <a href="https://play.google.com/store/apps/details?id=io.heckel.ntfy">Android</a>.</li>
<li>In the app, tap <strong>+</strong> and subscribe to this topic:<br><code>%s</code></li>
<li>That's it. A test message has just been sent, so it should appear within a minute.</li>
</ol>
<p>Or scan this with your phone's camera to open the topic in a browser:</p>
<img class="qr" src="%s" alt="QR code for %s">
<p class="small">Keep the topic name to yourself: anyone who knows it can read these messages. They only ever say things like "Agents finished" or "Claude Code needs your permission", never what your agents are working on. To stop, untick Phone notifications in the Second Shift menu.</p>
<p class="small">%s %s</p>
</main></body></html>`, e(topic), qr, e(link), e(brand.Name), e(brand.Version))
	p := filepath.Join(dir, "phone-setup.html")
	if err := core.WriteFileAtomic(p, b.Bytes(), 0o600); err != nil {
		return "", err
	}
	return p, nil
}
