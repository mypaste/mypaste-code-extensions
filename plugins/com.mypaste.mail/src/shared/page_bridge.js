// The page side of the host protocol, written once for both pages of this
// package. scripts/build-surfaces.mjs splices this file into each page's one
// script block at the `//<<include shared/page_bridge.js>>` marker, so the
// wire — the channel to the parent window, the table of pending requests, and
// the theme the host pushes — has a single owner. A page adds only what it
// asks the runtime and how it draws the answer.
var Bridge = (function () {
  "use strict";

  var seq = 0;
  var pending = new Map();
  var applied = [];
  var onDocument = null;
  var onTheme = null;
  var root = document.documentElement;

  function post(message) {
    try { window.parent.postMessage(message, "*"); } catch (error) { /* no host */ }
  }

  function request(message) {
    var requestId = ++seq;
    return new Promise(function (resolve, reject) {
      pending.set(requestId, { resolve: resolve, reject: reject });
      message.v = 1;
      message.requestId = requestId;
      post(message);
    });
  }

  function readAnswer(output) {
    var data = null;
    try { data = JSON.parse(output || "{}"); } catch (error) { throw new Error("扩展的回答无法读取"); }
    if (data && data.ok === false) {
      throw new Error(data.error && data.error.message ? data.error.message : "操作没有完成");
    }
    return data || {};
  }

  // applyTheme repaints from the tokens the host resolved. The page's own
  // palette paints the first frame; this is the host's answer arriving after
  // it, and the page's cached document is never a second source of truth.
  function applyTheme(message) {
    var tokens = message.tokens || {};
    if (message.scheme === "light" || message.scheme === "dark") {
      root.dataset.scheme = message.scheme;
    }
    applied.forEach(function (name) {
      root.style.removeProperty("--" + name);
      root.style.removeProperty("--mp-" + name);
    });
    applied = [];
    Object.keys(tokens).forEach(function (name) {
      if (!/^[a-z][a-z0-9-]*$/.test(name)) return;
      var value = tokens[name];
      if (typeof value !== "string" || !value || value.length > 160) return;
      root.style.setProperty("--" + name, value);
      root.style.setProperty("--mp-" + name, value);
      applied.push(name);
    });
    if (onTheme) onTheme(root.dataset.scheme || "", applied.slice());
  }

  window.addEventListener("message", function (event) {
    var message = event.data;
    if (!message || typeof message !== "object") return;
    // A message shaped with `m` comes from a document inside this page — the
    // letter frame, for the panel — and is the page's own to route.
    if (message.m) {
      if (onDocument) onDocument(event, message);
      return;
    }
    if (message.v !== 1) return;
    if (message.type === "theme") { applyTheme(message); return; }
    if (message.type !== "result") return;
    var waiter = pending.get(message.requestId);
    if (!waiter) return;
    pending.delete(message.requestId);
    if (!message.ok) {
      waiter.reject(new Error(typeof message.error === "string" && message.error ? message.error : "操作没有完成"));
      return;
    }
    waiter.resolve(message.output !== undefined ? message.output : message.value);
  });

  return {
    post: post,
    request: request,
    readAnswer: readAnswer,
    // onDocument takes the letter frame's reports; onTheme takes the scheme
    // and token names each time the host repaints this page.
    onDocument: function (fn) { onDocument = fn; },
    onTheme: function (fn) { onTheme = fn; }
  };
})();
