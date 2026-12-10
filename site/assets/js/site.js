(function () {
  "use strict";
  var cfg = window.SECONDSHIFT || {};

  function isSet(url) {
    return typeof url === "string" && /^https:\/\//.test(url) && url.indexOf("REPLACE_ME") === -1;
  }

  // Where this site lives, for the install commands.
  var site = cfg.SITE_URL;
  if (!isSet(site)) site = location.origin + location.pathname.replace(/[^\/]*$/, "");
  if (site.slice(-1) !== "/") site += "/";

  var repoOK = typeof cfg.REPO === "string" && /^[\w.-]+\/[\w.-]+$/.test(cfg.REPO) && cfg.REPO.indexOf("REPLACE_ME") === -1;
  var dl = repoOK ? "https://github.com/" + cfg.REPO + "/releases/latest/download/" : "";

  var map = {
    "mac-dmg": dl && dl + "second-shift-macos.dmg",
    "windows": dl && dl + "second-shift-windows-amd64.zip",
    "windows-arm": dl && dl + "second-shift-windows-arm64.zip",
    "linux": dl && dl + "second-shift-linux-amd64.tar.gz",
    "linux-arm": dl && dl + "second-shift-linux-arm64.tar.gz",
    "releases": repoOK && "https://github.com/" + cfg.REPO + "/releases",
    "stripe": cfg.STRIPE_PAYMENT_LINK,
    "source": repoOK && "https://github.com/" + cfg.REPO
  };
  var links = document.querySelectorAll("a[data-link]");
  for (var i = 0; i < links.length; i++) {
    var kind = links[i].getAttribute("data-link");
    var url = map[kind];
    if (isSet(url)) {
      links[i].href = url;
      links[i].rel = "noopener";
    } else if (kind === "source") {
      var item = links[i].closest("li") || links[i];
      item.hidden = true;
    }
  }
  if (repoOK) {
    var claims = document.querySelectorAll("[data-needs-source]");
    for (var c = 0; c < claims.length; c++) claims[c].hidden = false;
  }

  // Install commands.
  var cmds = {
    unix: "curl -fsSL " + site + "install.sh | sh",
    win: "irm " + site + "install.ps1 | iex"
  };
  var codes = document.querySelectorAll("[data-cmd]");
  for (var k = 0; k < codes.length; k++) codes[k].textContent = cmds[codes[k].getAttribute("data-cmd")];

  function choose(box, os) {
    if (!box.querySelector('[data-for="' + os + '"]')) os = os === "mac" ? "unix" : os;
    var tabs = box.querySelectorAll("[data-os]");
    for (var t = 0; t < tabs.length; t++) tabs[t].setAttribute("aria-selected", String(tabs[t].getAttribute("data-os") === os));
    var parts = box.querySelectorAll("[data-for]");
    for (var p = 0; p < parts.length; p++) parts[p].hidden = parts[p].getAttribute("data-for") !== os;
  }
  var ua = navigator.userAgent;
  var defaultOS = /Windows/i.test(ua) ? "win" : (/Linux/i.test(ua) && !/Android/i.test(ua)) ? "unix" : "mac";
  var boxes = document.querySelectorAll("[data-install]");
  for (var b = 0; b < boxes.length; b++) {
    (function (box) {
      choose(box, defaultOS);
      box.addEventListener("click", function (e) {
        var tab = e.target.closest("[data-os]");
        if (tab) { choose(box, tab.getAttribute("data-os")); return; }
        var btn = e.target.closest("[data-copy]");
        if (!btn) return;
        var code = box.querySelector("[data-for]:not([hidden]) [data-cmd]");
        if (!code || !navigator.clipboard) return;
        navigator.clipboard.writeText(code.textContent).then(function () {
          var old = btn.textContent;
          btn.textContent = "Copied";
          setTimeout(function () { btn.textContent = old; }, 1600);
        });
      });
    })(boxes[b]);
  }

  var year = document.querySelectorAll("[data-year]");
  for (var j = 0; j < year.length; j++) year[j].textContent = String(new Date().getFullYear());
})();
