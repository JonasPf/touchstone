// Spec navigation: one list of pages, rendered on every page.
// Wide screens: fixed sidebar. Narrow screens: menu button with a slide-in drawer.
(function () {
  var PAGES = [
    { title: "Overview", path: "index.html" },
    { group: "Features" },
    { title: "Suite file", path: "features/suite.html" },
    { title: "Checks", path: "features/checks.html" },
    { title: "Running an eval", path: "features/run.html" },
    { title: "Agents", path: "features/agents.html" },
    { title: "Sandbox", path: "features/sandbox.html" },
    { title: "Results", path: "features/results.html" },
    { group: "Delivery" },
    { title: "Releases", path: "features/release.html" },
    { title: "Website", path: "features/site.html" },
    { group: "Skill" },
    { title: "Eval-writing skill", path: "features/eval-skill.html" },
    { group: "UI" },
    { title: "Report mock", path: "ui/report.html" },
    { title: "Landing page mock", path: "ui/landing.html" },
    { group: "Decisions" },
    { title: "0001 Tech stack", path: "adr/0001-tech-stack.html" },
    { title: "0002 Container per run", path: "adr/0002-container-per-run.html" },
    { title: "0003 JEV judge", path: "adr/0003-jev-judge-via-openrouter.html" },
    { title: "0004 Agent auth", path: "adr/0004-agent-auth.html" },
    { title: "0005 Eval-writing skill", path: "adr/0005-eval-writing-skill.html" },
    { title: "0006 Skill as own product", path: "adr/0006-skill-separate-product.html" },
    { title: "0007 Keys from host env", path: "adr/0007-keys-from-host-env.html" },
    { title: "0008 Plain-HTML website", path: "adr/0008-website-plain-html.html" },
    { title: "0009 Releases", path: "adr/0009-releases-goreleaser.html" },
    { title: "0010 Replies by decision model", path: "adr/0010-replies-by-decision-model.html" },
    { group: "Later" },
    { title: "Future ideas", path: "future.html" }
  ];

  var CSS = [
    ".specnav{position:fixed;top:0;left:0;bottom:0;width:15rem;box-sizing:border-box;overflow-y:auto;padding:1.25rem 1rem 2rem;",
    "background:var(--bg,#fff);border-right:1px solid var(--border,#d9dce1);font:14px/1.45 system-ui,-apple-system,sans-serif;z-index:20}",
    ".specnav .home{display:block;font-weight:700;font-size:1rem;margin-bottom:1rem;color:var(--fg,#1d1d1f);text-decoration:none}",
    ".specnav h2{all:unset;display:block;margin:1rem 0 .3rem;font-size:.72rem;font-weight:600;letter-spacing:.06em;text-transform:uppercase;color:var(--muted,#5f6368)}",
    ".specnav a.page{display:block;padding:.22rem .5rem;margin:0 -.5rem;border-radius:4px;color:var(--fg,#1d1d1f);text-decoration:none}",
    ".specnav a.page:hover{background:var(--code-bg,var(--panel,#f3f4f6))}",
    ".specnav a.page[aria-current=page]{background:var(--code-bg,var(--panel,#f3f4f6));font-weight:600;box-shadow:inset 3px 0 0 var(--accent,#2557d6)}",
    ".specnav-toggle,.specnav-backdrop{display:none}",
    "@media (min-width:1100px){html.has-specnav{padding-left:15rem}html.has-specnav body{margin-left:0;padding-left:3rem}}",
    "@media (max-width:1099px){",
    "html.has-specnav body{padding-top:3.75rem}",
    ".specnav{width:min(17rem,85vw);padding-top:3.75rem;transform:translateX(-100%);transition:transform .25s ease;box-shadow:none}",
    ".specnav.open{transform:none;box-shadow:0 0 24px rgba(0,0,0,.25)}",
    ".specnav-toggle{display:block;position:fixed;top:.75rem;left:.75rem;z-index:21;padding:.35rem .7rem;font:600 14px system-ui,sans-serif;",
    "color:var(--fg,#1d1d1f);background:var(--bg,#fff);border:1px solid var(--border,#d9dce1);border-radius:6px;cursor:pointer}",
    ".specnav-backdrop{display:block;position:fixed;inset:0;z-index:19;background:rgba(0,0,0,.35);opacity:0;pointer-events:none;transition:opacity .25s ease}",
    ".specnav-backdrop.open{opacity:1;pointer-events:auto}",
    "}",
    "@media (prefers-reduced-motion:reduce){.specnav,.specnav-backdrop{transition:none}}"
  ].join("");

  var root = new URL(".", document.currentScript.src);

  function samePage(a, b) {
    var strip = function (p) { return p.replace(/\/index\.html$/, "/"); };
    return strip(a) === strip(b);
  }

  function build() {
    var style = document.createElement("style");
    style.textContent = CSS;
    document.head.appendChild(style);

    var nav = document.createElement("nav");
    nav.className = "specnav";
    nav.id = "specnav";
    nav.setAttribute("aria-label", "Spec pages");

    var home = document.createElement("a");
    home.className = "home";
    home.href = new URL("index.html", root).href;
    home.textContent = "touchstone spec";
    nav.appendChild(home);

    PAGES.forEach(function (p) {
      if (p.group) {
        var h = document.createElement("h2");
        h.textContent = p.group;
        nav.appendChild(h);
        return;
      }
      var a = document.createElement("a");
      a.className = "page";
      var url = new URL(p.path, root);
      a.href = url.href;
      a.textContent = p.title;
      if (samePage(url.pathname, location.pathname)) a.setAttribute("aria-current", "page");
      nav.appendChild(a);
    });

    var toggle = document.createElement("button");
    toggle.className = "specnav-toggle";
    toggle.type = "button";
    toggle.textContent = "☰ Menu";
    toggle.setAttribute("aria-controls", "specnav");
    toggle.setAttribute("aria-expanded", "false");

    var backdrop = document.createElement("div");
    backdrop.className = "specnav-backdrop";

    function setOpen(open) {
      nav.classList.toggle("open", open);
      backdrop.classList.toggle("open", open);
      toggle.setAttribute("aria-expanded", String(open));
      toggle.textContent = open ? "✕ Close" : "☰ Menu";
    }
    toggle.addEventListener("click", function () { setOpen(!nav.classList.contains("open")); });
    backdrop.addEventListener("click", function () { setOpen(false); });
    document.addEventListener("keydown", function (e) { if (e.key === "Escape") setOpen(false); });

    document.body.prepend(backdrop);
    document.body.prepend(nav);
    document.body.prepend(toggle);
    document.documentElement.classList.add("has-specnav");
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", build);
  else build();
})();
