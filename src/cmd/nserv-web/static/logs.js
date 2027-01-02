{
  const view = document.getElementById("logs");
  const search = document.getElementById("log-search");
  const levels = document.getElementById("log-levels");
  const copy = document.getElementById("copy-logs");
  const resume = document.getElementById("resume-logs");
  const empty = document.getElementById("no-match");

  const timeFormat = new Intl.DateTimeFormat("en", { timeStyle: "medium", hourCycle: "h23" });
  const dayFormat = new Intl.DateTimeFormat("en", { dateStyle: "full" });
  const shown = { all: ["", "warning", "error"], warning: ["warning", "error"], error: ["error"] };

  let level = "all";
  let atEnd = true;
  // The groups opened by hand, not by a search.
  const opened = new Set();

  const selecting = () => {
    const selection = getSelection();
    return !selection.isCollapsed && view.contains(selection.anchorNode);
  };
  const paused = () => !atEnd || selecting();
  const showState = () => { resume.hidden = !paused(); };
  const measure = () => {
    atEnd = view.scrollHeight - view.scrollTop - view.clientHeight < 8;
    showState();
  };

  const showTimes = () => {
    for (const time of view.querySelectorAll("time:not([title])")) {
      const date = new Date(time.dateTime);
      time.textContent = timeFormat.format(date);
      time.title = dayFormat.format(date);
    }
  };

  const showDays = () => {
    for (const day of view.querySelectorAll(".day")) day.remove();
    let previous = "";
    for (const entry of view.querySelectorAll(".entry:not([hidden])")) {
      const day = entry.querySelector("time")?.title;
      if (!day) continue;
      if (previous && day !== previous) {
        const title = document.createElement("div");
        title.className = "day";
        title.textContent = day;
        entry.before(title);
      }
      previous = day;
    }
  };

  // Without entries, filters all of them.
  const filter = (entries = view.querySelectorAll(".entry")) => {
    const wanted = search.value.trim().toLowerCase();
    const matches = (line) => {
      const visible = shown[level].includes(line.dataset.level) && line.textContent.toLowerCase().includes(wanted);
      line.hidden = !visible;
      return visible;
    };
    for (const entry of entries) {
      entry.hidden = [...entry.querySelectorAll(".line[data-level]")].filter(matches).length === 0;
      if (entry.matches("details")) entry.open = wanted !== "" || opened.has(entry.dataset.key);
      entry.dataset.seen = "";
    }
    empty.hidden = !view.querySelector(".entry") || Boolean(view.querySelector(".entry:not([hidden])"));
    showDays();
    if (atEnd) view.scrollTop = view.scrollHeight;
  };

  search.addEventListener("input", () => filter());
  levels.addEventListener("click", (event) => {
    const button = event.target.closest("button");
    if (!button) return;
    level = button.value;
    for (const other of levels.children) other.setAttribute("aria-pressed", other === button);
    filter();
  });

  view.addEventListener("scroll", measure);
  view.addEventListener("toggle", measure, true);
  addEventListener("resize", measure);
  document.addEventListener("selectionchange", showState);
  view.addEventListener("click", (event) => {
    const group = event.target.closest("summary")?.parentElement;
    if (!group) return;
    // The click has not changed it yet.
    if (group.open) opened.delete(group.dataset.key);
    else opened.add(group.dataset.key);
  });

  resume.addEventListener("click", () => {
    if (selecting()) getSelection().removeAllRanges();
    view.scrollTop = view.scrollHeight;
    measure();
    htmx.trigger("#log-lines", "refresh");
  });

  const lineText = (line) => {
    const parts = [...line.children].map((part) => part.textContent.trim());
    return parts.filter(Boolean).join("  ");
  };
  copy.addEventListener("click", async () => {
    const visible = [...view.querySelectorAll(".line")].filter((line) =>
      line.matches("summary") ? !line.parentElement.open && !line.parentElement.hidden : line.checkVisibility());
    try {
      await navigator.clipboard.writeText(visible.map(lineText).join("\n"));
      copy.textContent = "Copied";
      setTimeout(() => { copy.textContent = "Copy"; }, 2000);
    } catch {
      // Without HTTPS or the permission, the text is at least ready for Ctrl+C.
      getSelection().selectAllChildren(view);
    }
  });

  // A refresh would move the lines being read, or lose the text being selected.
  document.addEventListener("htmx:beforeRequest", (event) => {
    if (event.detail.elt.id === "log-lines" && paused()) event.preventDefault();
  });
  document.addEventListener("htmx:beforeSwap", (event) => {
    const { target, xhr } = event.detail;
    if (target.id !== "log-lines") return;
    if (paused()) event.detail.shouldSwap = false;
    else if (xhr.getResponseHeader("Logs-Restarted")) target.before(...target.querySelectorAll(".entry"));
  });
  document.addEventListener("htmx:afterSwap", (event) => {
    if (event.detail.target.id !== "log-lines") return;
    showTimes();
    const added = view.querySelectorAll(".entry:not([data-seen])");
    if (added.length > 0) filter(added);
  });

  showTimes();
  filter();
}
