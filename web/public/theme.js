try {
  const theme = localStorage.getItem("catdori.theme");
  document.documentElement.dataset.theme = theme === "dark" ? "dark" : "light";
  document.documentElement.lang = localStorage.getItem("catdori.lang") === "en" ? "en" : "ko";
} catch {
  // Browsers that block storage use the defaults from index.html.
}
