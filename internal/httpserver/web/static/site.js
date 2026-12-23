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

// Show each share button where the browser has a share sheet, such as on a
// phone. A visitor who closes the sheet is not an error.
for (const button of document.querySelectorAll("button[data-share]")) {
  if (!navigator.share) break;
  button.hidden = false;
  button.addEventListener("click", () =>
    navigator.share({ url: button.dataset.share }).catch((error) => {
      if (error.name !== "AbortError") throw error;
    }),
  );
}

// Highlight a paste when highlight.js is on the page. An empty language is
// plain text and stays plain. An unknown one, such as "auto", falls back to
// auto-detect. Without the script, the text stays plain.
const code = document.querySelector("code[data-language]");
if (code && code.dataset.language && window.hljs) {
  const language = code.dataset.language;
  const result = hljs.getLanguage(language)
    ? hljs.highlight(code.textContent, { language, ignoreIllegals: true })
    : hljs.highlightAuto(code.textContent);
  code.innerHTML = result.value;
}
