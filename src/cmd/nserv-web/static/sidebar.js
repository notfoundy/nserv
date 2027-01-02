{
  const toggle = document.getElementById("toggle-games");
  const list = document.getElementById("sidebar-games");

  const open = (visible) => {
    list.hidden = !visible;
    toggle.setAttribute("aria-expanded", visible);
  };

  // Absent as long as the games are unknown.
  if (toggle) {
    toggle.hidden = false;
    open(localStorage.getItem("games-list") !== "closed");
    toggle.addEventListener("click", () => {
      open(list.hidden);
      localStorage.setItem("games-list", list.hidden ? "closed" : "open");
    });
  }
}
