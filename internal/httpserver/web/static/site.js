// The little script jump-pad keeps. Every page works without it.

// Fill each timezone field with the zone of this browser, so a picked
// date means the visitor's own day.
for (const field of document.querySelectorAll('input[name="timezone"]')) {
  field.value = Intl.DateTimeFormat().resolvedOptions().timeZone;
}

// Show each copy button, and copy its link on a click.
for (const button of document.querySelectorAll("button[data-copy]")) {
  button.hidden = false;
  button.addEventListener("click", async () => {
    await navigator.clipboard.writeText(button.dataset.copy);
    button.textContent = "Copied";
  });
}

// Highlight a paste when highlight.js is on the page. An empty or unknown
// language falls back to auto-detect. Without the script, the text stays
// plain.
const code = document.querySelector("code[data-language]");
if (code && window.hljs) {
  const language = code.dataset.language;
  const result = hljs.getLanguage(language)
    ? hljs.highlight(code.textContent, { language, ignoreIllegals: true })
    : hljs.highlightAuto(code.textContent);
  code.innerHTML = result.value;
}
