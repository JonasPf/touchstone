// Install tabs: one OS line at a time, with a highlight that slides. Without this script
// the tabs stay hidden and every line shows. See specs/features/site.html.
(function () {
  [].forEach.call(document.querySelectorAll(".install"), function (box) {
    var tabs = box.querySelector(".tabs");
    var thumb = tabs.querySelector(".thumb");
    var btns = [].slice.call(tabs.querySelectorAll("button"));
    var panels = [].slice.call(box.querySelectorAll(".panel"));
    var cur = 0;
    function pick(i) {
      cur = i;
      btns.forEach(function (b, j) { b.setAttribute("aria-selected", i === j); });
      panels.forEach(function (p, j) { p.hidden = i !== j; });
      var b = btns[i];
      thumb.style.width = b.offsetWidth + "px";
      thumb.style.height = b.offsetHeight + "px";
      thumb.style.transform = "translate(" + b.offsetLeft + "px," + b.offsetTop + "px)";
    }
    tabs.hidden = false;
    btns.forEach(function (b, i) { b.addEventListener("click", function () { pick(i); }); });
    addEventListener("resize", function () { pick(cur); });
    pick(/Mac/.test(navigator.platform + " " + navigator.userAgent) ? 0 : 2);
  });
})();
