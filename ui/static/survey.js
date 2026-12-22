// Shows a question only when its condition is met, and keeps interviews on the
// device while there is no connection.
(function () {
  "use strict";
  var form = document.querySelector("form[data-ask]");
  if (!form) return;
  var parts = form.querySelectorAll("fieldset[data-if]");
  var began = Date.now();

  function chosen(name) {
    return Array.prototype.map.call(form.querySelectorAll('input[name="' + name + '"]:checked'), function (x) { return x.value; });
  }

  // The questions are in order, so a hidden question also hides the ones that
  // depend on it: disabled fields count as not answered.
  function update() {
    parts.forEach(function (p) {
      var source = form.querySelector('[data-q="' + p.dataset.if + '"]');
      var want = p.dataset.is.split(" ");
      var show = !(source && source.disabled) && chosen(p.dataset.if).some(function (v) { return want.indexOf(v) >= 0; });
      p.hidden = !show;
      p.disabled = !show;
    });
  }
  form.addEventListener("change", update);
  form.querySelectorAll(".only").forEach(function (x) { x.hidden = true; });
  update();

  form.addEventListener("submit", function () {
    var s = form.querySelector('input[name="seconds"]');
    if (s && s.value === "") s.value = Math.max(1, Math.round((Date.now() - began) / 1000));
  });
  if (form.dataset.ask !== "interview" || !window.fetch) return;

  // Interviews without a connection wait here until the page is open again
  // and the server answers. The ref makes sure that none is stored twice.
  var key = "waiting-interviews " + form.dataset.user;
  var note = document.getElementById("waiting");
  var busy = false;

  function load() {
    try { return JSON.parse(localStorage.getItem(key)) || []; } catch (e) { return []; }
  }
  function store(list) {
    if (list.length) localStorage.setItem(key, JSON.stringify(list)); else localStorage.removeItem(key);
    tell("");
  }
  function tell(more) {
    var n = load().length;
    note.hidden = n === 0 && !more;
    note.firstElementChild.textContent = (n ? n + (n === 1 ? " interview waits" : " interviews wait") + " on this device for a connection. " : "") + more;
    note.querySelector("button").hidden = n === 0;
  }
  function csrf() {
    var x = form.querySelector('input[name="csrf"]');
    return x ? x.value : "";
  }
  function send(url, pairs) {
    var body = new URLSearchParams(pairs);
    body.set("csrf", csrf());
    return fetch(url, { method: "POST", body: body, credentials: "same-origin" });
  }
  function saved(res) { return res.ok && new URL(res.url).pathname.indexOf("/interviews/") === 0; }

  // flush sends what waits, one after the other. One that the server refuses
  // stays on the device and does not hold up the others.
  function flush(event, refused) {
    var from = refused || 0;
    var list = load();
    if (busy) return;
    if (from >= list.length) {
      return tell(from ? "The server did not accept " + from + ". Sign in again, or check that the survey is still open." : "");
    }
    var item = JSON.stringify(list[from]);
    busy = true;
    send(list[from].url, list[from].pairs).then(function (res) {
      busy = false;
      if (!saved(res)) return flush(null, from + 1);
      store(load().filter(function (x) { return JSON.stringify(x) !== item; }));
      flush(null, from);
    }, function () { busy = false; tell(""); });
  }
  form.addEventListener("submit", function (e) {
    e.preventDefault();
    var pairs = [];
    new FormData(form).forEach(function (v, k) { if (k !== "csrf") pairs.push([k, v]); });
    var button = form.querySelector('button[type="submit"]');
    button.disabled = true;
    send(form.action, pairs).then(function (res) {
      if (saved(res)) { window.location = res.url; return; }
      button.disabled = false;
      form.submit(); // nothing was stored: send it again to see the messages
    }, function () {
      var list = load();
      list.push({ url: form.action, pairs: pairs });
      try { store(list); } catch (err) {
        button.disabled = false;
        return tell("This interview could not be kept on the device. Do not close the page, and try again.");
      }
      button.disabled = false;
      var place = form.querySelector('[name="place"]'), old = place ? place.value : "";
      form.reset();
      form.querySelectorAll("input:checked").forEach(function (x) { x.checked = false; });
      if (place) place.value = old;
      var ref = new Uint32Array(3);
      crypto.getRandomValues(ref);
      form.querySelector('input[name="ref"]').value = "dev-" + Array.from(ref).join("-");
      form.querySelector('input[name="seconds"]').value = "";
      began = Date.now();
      update();
      tell("You can start the next interview now.");
      window.scrollTo(0, 0);
    });
  });
  note.querySelector("button").addEventListener("click", flush);
  window.addEventListener("online", flush);
  flush();
})();
