// Landing page progressive enhancement (GIT-15): theme toggle, mobile menu, copy buttons.
// The page is fully readable without this file.
(function () {
  "use strict";
  var KEY = "gcs-theme"; // same key as /app (GIT-7 §10.1)
  var root = document.documentElement;
  var NEXT = { system: "light", light: "dark", dark: "system" };

  function readMode() {
    try {
      var t = localStorage.getItem(KEY);
      return t === "light" || t === "dark" ? t : "system";
    } catch (e) { return "system"; }
  }
  function applyMode(mode) {
    if (mode === "system") root.removeAttribute("data-theme");
    else root.setAttribute("data-theme", mode);
  }

  // Theme toggle: System -> Light -> Dark; icon, aria-label and title name the current mode.
  var toggle = document.querySelector(".theme-toggle");
  if (toggle) {
    var show = function (mode) {
      var label = "Theme: " + mode;
      toggle.setAttribute("data-mode", mode);
      toggle.setAttribute("aria-label", label);
      toggle.setAttribute("title", label);
    };
    var current = readMode();
    show(current);
    toggle.hidden = false;
    toggle.addEventListener("click", function () {
      var mode = current = NEXT[current];
      try {
        localStorage.setItem(KEY, mode);
      } catch (e) {}
      applyMode(mode);
      show(mode);
    });
    window.addEventListener("storage", function (e) {
      if (e.key === KEY) { current = readMode(); applyMode(current); show(current); }
    });
  }

  // Mobile menu (< 768px).
  var menuBtn = document.querySelector(".menu-btn");
  var nav = document.getElementById("site-nav");
  if (menuBtn && nav) {
    var setOpen = function (open) {
      nav.classList.toggle("is-open", open);
      menuBtn.setAttribute("aria-expanded", open ? "true" : "false");
      menuBtn.setAttribute("aria-label", open ? "Close menu" : "Open menu");
    };
    menuBtn.hidden = false;
    menuBtn.addEventListener("click", function () { setOpen(!nav.classList.contains("is-open")); });
    nav.addEventListener("click", function (e) { if (e.target.closest("a")) setOpen(false); });
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && nav.classList.contains("is-open")) { setOpen(false); menuBtn.focus(); }
    });
  }

  // Copy buttons: label changes to "Copied" for 2 s.
  if (navigator.clipboard && window.isSecureContext) {
    Array.prototype.forEach.call(document.querySelectorAll(".copy-btn"), function (btn) {
      var pre = btn.parentNode.querySelector("pre");
      var timer;
      btn.hidden = false;
      btn.addEventListener("click", function () {
        navigator.clipboard.writeText(pre.textContent).then(function () {
          btn.textContent = "Copied";
          btn.setAttribute("aria-label", "Copied");
          clearTimeout(timer);
          timer = setTimeout(function () {
            btn.textContent = "Copy";
            btn.setAttribute("aria-label", btn.getAttribute("data-label"));
          }, 2000);
        });
      });
    });
  }
})();
