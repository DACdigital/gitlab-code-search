// Landing page progressive enhancement: mobile menu, copy buttons, install tabs.
// The page is fully readable without this file (both install methods are shown one after another).
(function () {
  "use strict";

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

  // Install tabs (WAI-ARIA tabs pattern: arrow keys move between tabs).
  Array.prototype.forEach.call(document.querySelectorAll("[data-tabs]"), function (box) {
    var list = box.querySelector("[role=tablist]");
    var tabs = Array.prototype.slice.call(box.querySelectorAll("[role=tab]"));
    var select = function (tab, focus) {
      tabs.forEach(function (t) {
        var on = t === tab;
        t.setAttribute("aria-selected", on ? "true" : "false");
        t.tabIndex = on ? 0 : -1;
        document.getElementById(t.getAttribute("aria-controls")).hidden = !on;
      });
      if (focus) tab.focus();
    };
    list.hidden = false;
    box.classList.add("js-tabs");
    Array.prototype.forEach.call(box.querySelectorAll(".tab-panel > h3"), function (h) { h.hidden = true; });
    tabs.forEach(function (tab, i) {
      tab.addEventListener("click", function () { select(tab, false); });
      tab.addEventListener("keydown", function (e) {
        var d = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
        if (d) { e.preventDefault(); select(tabs[(i + d + tabs.length) % tabs.length], true); }
      });
    });
    select(tabs[0], false);
  });

  // Copy buttons: label changes to "Copied" for 2 s. Comment lines are copied too (they are shell comments).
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
