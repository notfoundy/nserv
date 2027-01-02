const password = document.getElementById("password");
const toggle = document.getElementById("toggle-password");

function show(visible) {
  password.type = visible ? "text" : "password";
  toggle.textContent = visible ? "Hide" : "Show";
  toggle.setAttribute("aria-label", visible ? "Hide password" : "Show password");
}

toggle.hidden = false;
toggle.addEventListener("click", () => show(password.type === "password"));
// Browsers may remember the content of a text field, never that of a password field.
password.form.addEventListener("submit", () => show(false));
