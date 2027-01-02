"use strict";

// Shows the value under the pointer. Everything is delegated: htmx replaces the charts.
let current = null;

function hide() {
    current?.querySelectorAll(".cursor, .tip").forEach((element) => element.remove());
    current = null;
}

function show(plot, index) {
    const labels = JSON.parse(plot.dataset.labels);
    index = Math.max(0, Math.min(labels.length - 1, index));
    if (current !== plot) {
        hide();
        current = plot;
        for (const name of ["cursor", "tip"]) {
            const element = document.createElement("div");
            element.className = name;
            plot.append(element);
        }
        plot.querySelector(".tip").setAttribute("role", "status");
    }
    plot.dataset.index = index;
    const position = index / (labels.length - 1);
    const tip = plot.querySelector(".tip");
    tip.textContent = labels[index] || "No data";
    plot.querySelector(".cursor").style.left = `${position * 100}%`;
    tip.style.left = `${position * (plot.clientWidth - tip.offsetWidth)}px`;
}

document.addEventListener("pointermove", (event) => {
    const plot = event.target.closest?.(".plot");
    if (!plot) {
        if (current && current !== document.activeElement) hide();
        return;
    }
    const box = plot.getBoundingClientRect();
    const count = JSON.parse(plot.dataset.labels).length;
    show(plot, Math.round(((event.clientX - box.left) / box.width) * (count - 1)));
});
document.documentElement.addEventListener("pointerleave", hide);

document.addEventListener("focusin", (event) => {
    if (event.target.matches(".plot") && event.target.matches(":focus-visible")) show(event.target, Infinity);
});
document.addEventListener("focusout", hide);
document.addEventListener("keydown", (event) => {
    const step = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
    if (!step || !event.target.matches(".plot")) return;
    event.preventDefault();
    show(event.target, Number(event.target.dataset.index ?? 0) + step);
});

// A refresh would remove the value being read.
document.addEventListener("htmx:beforeRequest", (event) => {
    if (current && event.target.id === "charts") event.preventDefault();
});
