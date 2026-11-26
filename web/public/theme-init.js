// Apply theme and reduced-motion preferences before first paint to avoid flicker.
(function () {
  try {
    var theme = localStorage.getItem("podgents.theme") || "system";
    var systemDark = window.matchMedia("(prefers-color-scheme: dark)").matches;
    var resolved = theme === "system" ? (systemDark ? "dark" : "light") : theme;
    document.documentElement.setAttribute("data-theme", resolved);
    var reduce = localStorage.getItem("podgents.reduceMotion") === "true";
    var systemReduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    document.documentElement.setAttribute("data-motion", reduce || systemReduce ? "reduced" : "full");
  } catch (error) {
    /* Fall back to default light theme + full motion when localStorage is unavailable. */
  }
})();
