"use strict";

(() => {
  const focus = document.getElementById("focus");
  const history = document.getElementById("history-list");
  const empty = document.getElementById("history-empty");
  const connection = document.getElementById("connection");
  const connectionLabel = document.getElementById("connection-label");
  const timeFormat = new Intl.DateTimeFormat("nb-NO", {
    timeZone: "Europe/Oslo", hour: "2-digit", minute: "2-digit", second: "2-digit",
  });
  const dateFormat = new Intl.DateTimeFormat("nb-NO", {
    timeZone: "Europe/Oslo", day: "2-digit", month: "short", year: "numeric",
  });
  let lastSignature = "";
  let failures = 0;
  let timer;
  let active = false;

  function element(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function nameOf(passage) {
    return [passage.firstName, passage.lastName].filter(Boolean).join(" ").trim()
      || `Deltaker ${passage.checkinId}`;
  }

  function portrait(passage, className) {
    const node = element("div", `portrait ${className}`);
    const initials = [passage.firstName, passage.lastName]
      .filter((part) => part && part.trim()).map((part) => Array.from(part.trim())[0]).join("").toUpperCase();
    const fallback = element("span", "initials", initials || "—");
    fallback.setAttribute("aria-hidden", "true");
    node.append(fallback);
    if (passage.imageUrl) {
      const image = element("img");
      image.alt = `Bilde av ${nameOf(passage)}`;
      image.referrerPolicy = "no-referrer";
      image.decoding = "async";
      image.addEventListener("load", () => node.classList.add("has-image"));
      image.addEventListener("error", () => {
        image.remove();
        node.classList.remove("has-image");
        node.setAttribute("aria-label", "Bilde ikke tilgjengelig");
      });
      image.src = passage.imageUrl;
      node.append(image);
    } else {
      node.setAttribute("aria-label", "Bilde ikke tilgjengelig");
    }
    return node;
  }

  function dateOf(passage) {
    const date = new Date(passage.happenedAt);
    return Number.isNaN(date.getTime()) ? null : date;
  }

  function timestamp(passage, className) {
    const date = dateOf(passage);
    const node = element("time", className, date ? timeFormat.format(date) : "Ukjent tidspunkt");
    if (date) {
      node.dateTime = date.toISOString();
      node.title = dateFormat.format(date);
    }
    return node;
  }

  function renderFocus(passage) {
    const details = element("div", "focus-details");
    const topline = element("div", "focus-topline");
    const direction = element("span", "direction");
    direction.dataset.direction = passage.direction;
    const arrow = element("span", "direction-arrow", passage.direction === "entry" ? "↗" : "↙");
    arrow.setAttribute("aria-hidden", "true");
    direction.append(arrow, document.createTextNode(passage.direction === "entry" ? "INN" : "UT"));
    const date = dateOf(passage);
    topline.append(direction, element("span", "focus-date", date ? dateFormat.format(date) : ""));
    const meta = element("div", "focus-meta");
    meta.append(timestamp(passage, "focus-time"), element("span", "device-name", passage.deviceSn || "Ukjent port"));
    details.append(topline, element("h3", "focus-name", nameOf(passage)), meta);
    focus.replaceChildren(portrait(passage, "focus-portrait"), details);
  }

  function renderHistory(passages) {
    const rows = passages.map((passage) => {
      const row = element("li", "history-row");
      const info = element("div");
      const meta = element("div", "history-meta");
      const direction = element("span", "history-direction", passage.direction === "entry" ? "Inn" : "Ut");
      direction.dataset.direction = passage.direction;
      meta.append(direction, document.createTextNode("·"), element("span", "", passage.deviceSn || "Ukjent port"));
      info.append(element("p", "history-name", nameOf(passage)), meta);
      const time = timestamp(passage, "history-time");
      const date = dateOf(passage);
      if (date) time.append(element("span", "history-day", dateFormat.format(date)));
      row.append(portrait(passage, "history-portrait"), info, time);
      return row;
    });
    history.replaceChildren(...rows);
    empty.hidden = passages.length > 0;
    document.getElementById("history-count").textContent = `${passages.length} / 10`;
  }

  function setConnection(state, label) {
    connection.dataset.state = state;
    if (connectionLabel.textContent !== label) connectionLabel.textContent = label;
  }

  async function refresh() {
    if (active) return;
    active = true;
    clearTimeout(timer);
    try {
      const response = await fetch("/api/passages", { cache: "no-store", signal: AbortSignal.timeout(5000) });
      if (!response.ok) throw new Error("Request failed");
      const data = await response.json();
      if (!data.ok || !Array.isArray(data.passages)) throw new Error("Invalid response");
      const passages = data.passages.slice(0, 10);
      const signature = JSON.stringify(passages);
      if (signature !== lastSignature) {
        if (passages.length) {
          renderFocus(passages[0]);
        } else if (lastSignature) {
          const waiting = element("div", "waiting");
          waiting.append(element("h3", "", "Venter på neste passering"), element("p", "", "Ingen passeringer å vise akkurat nå."));
          focus.replaceChildren(waiting);
        }
        renderHistory(passages);
        lastSignature = signature;
      }
      document.getElementById("edge-id").textContent = data.edgeId || "Turnstile Edge";
      failures = 0;
      setConnection("live", "Live");
    } catch {
      failures += 1;
      setConnection("offline", "Mistet forbindelsen · prøver igjen");
    } finally {
      active = false;
      timer = setTimeout(refresh, failures ? Math.min(1000 * 2 ** failures, 10000) : 1000);
    }
  }

  window.addEventListener("online", refresh);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
  refresh();
})();
