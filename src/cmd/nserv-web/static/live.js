document.addEventListener("click", async (event) => {
  const button = event.target.closest("[data-copy]");
  if (!button) return;
  const source = button.parentElement.querySelector("code, pre");
  try {
    await navigator.clipboard.writeText(source.textContent);
    button.textContent = "Copied";
    setTimeout(() => { button.textContent = "Copy"; }, 2000);
  } catch {
    // Without HTTPS or the permission, the text is at least ready for Ctrl+C.
    getSelection().selectAllChildren(source);
  }
});

// A refresh would lose the text being selected.
document.addEventListener("htmx:beforeRequest", (event) => {
  const live = event.detail.elt;
  const selection = getSelection();
  if (live.id === "live" && !selection.isCollapsed && live.contains(selection.anchorNode)) event.preventDefault();
});
