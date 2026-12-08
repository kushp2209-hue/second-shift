// Package brand holds the app's name, version and links. The release build
// sets the links with -ldflags -X (see .github/workflows/release.yml), so
// nobody has to edit code to change them.
package brand

import "strings"

const Name = "Second Shift"

var (
	// Version is set at build time.
	Version = "0.2.0-dev"
	// SiteURL is the landing page, ending in "/".
	SiteURL = "https://secondshift.app/"
	// StripePaymentLink is the "Support" tip link (Stripe Payment Link,
	// customer chooses price). Empty or REPLACE_ME: the menu opens the
	// site's support page instead.
	StripePaymentLink = "https://buy.stripe.com/REPLACE_ME"
	// Repo is the GitHub repository ("owner/name") whose releases are
	// checked for updates.
	Repo = "kushp2209-hue/second-shift"
)

func site() string {
	if strings.HasSuffix(SiteURL, "/") {
		return SiteURL
	}
	return SiteURL + "/"
}

// UpdateURL explains how to update (re-run the installer).
func UpdateURL() string { return site() + "guide.html#update" }

// GuideURL is the user guide.
func GuideURL() string { return site() + "guide.html" }

// SupportURL is where "Support Second Shift" goes.
func SupportURL() string {
	if !strings.HasPrefix(StripePaymentLink, "https://") || strings.Contains(StripePaymentLink, "REPLACE_ME") {
		return site() + "support.html"
	}
	return StripePaymentLink
}
