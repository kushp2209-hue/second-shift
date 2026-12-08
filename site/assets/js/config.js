/*
 * Second Shift site settings. The website workflow (.github/workflows/pages.yml)
 * fills these in when it publishes, so normally nobody edits this file.
 * While a value still contains REPLACE_ME the site degrades gracefully:
 * download links point at the guide, "Support" explains instead of
 * linking out, and the source link stays hidden.
 */
window.SECONDSHIFT = {
  // GitHub repository that holds the releases, as "owner/name".
  REPO: "REPLACE_ME/second-shift",
  // Public address of this site, ending in "/". Empty: work it out from the page address.
  SITE_URL: "",
  // Stripe Payment Link for tips ("customer chooses what to pay").
  STRIPE_PAYMENT_LINK: "https://buy.stripe.com/REPLACE_ME"
};
