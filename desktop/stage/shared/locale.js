// Shared locale and accent helpers for desktop stage and setup windows.
(function () {
  function isChineseLocale(locale) {
    return typeof locale === "string" && locale.toLowerCase().startsWith("zh");
  }

  function pickAccent(seed, palette) {
    const text = (seed || "gent").trim();
    let hash = 0;
    for (let i = 0; i < text.length; i += 1) {
      hash = (hash * 31 + text.charCodeAt(i)) >>> 0;
    }
    return palette[hash % palette.length];
  }

  window.podgentsUi = {
    isChineseLocale,
    pickAccent,
  };
})();
