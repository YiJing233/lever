(function () {
  if (window.lever) return;

  const params = new URLSearchParams(window.location.search);
  const pathMatch = /^\/v\/([^/]+)\//.exec(window.location.pathname);
  const sessionKey = pathMatch ? "lever:view-bridge:" + pathMatch[1] : "";

  let nonce = params.get("__lever_nonce") || "";
  let parentOrigin = params.get("__lever_parent") || "";

  if (nonce && parentOrigin && sessionKey) {
    try {
      sessionStorage.setItem(
        sessionKey,
        JSON.stringify({ nonce, parentOrigin }),
      );
    } catch {
      /* Ignore storage restrictions in opaque contexts. */
    }
  } else if ((!nonce || !parentOrigin) && sessionKey) {
    try {
      const saved = JSON.parse(sessionStorage.getItem(sessionKey) || "null");
      if (saved && typeof saved.nonce === "string" && typeof saved.parentOrigin === "string") {
        nonce = nonce || saved.nonce;
        parentOrigin = parentOrigin || saved.parentOrigin;
      }
    } catch {
      /* Ignore invalid cached bootstrap info. */
    }
  }

  let port = null;
  let hostState = null;
  let seq = 0;
  const pending = new Map();
  const listeners = new Map();

  function applyTheme(themeState) {
    if (!themeState) return;
    const root = document.documentElement;
    const mode = themeState.mode === "dark" ? "dark" : "light";
    root.classList.toggle("dark", mode === "dark");
    root.dataset.theme = mode;
    root.style.colorScheme = mode;
    if (themeState.tokens && typeof themeState.tokens === "object") {
      for (const [key, value] of Object.entries(themeState.tokens)) {
        if (typeof key === "string" && key.startsWith("--") && typeof value === "string") {
          root.style.setProperty(key, value);
        }
      }
    }
  }

  function applyHostState(state) {
    if (!state || typeof state !== "object") return;
    hostState = { ...(hostState || {}), ...state };
    if (state.theme) applyTheme(state.theme);
    if (typeof state.locale === "string" && state.locale) {
      document.documentElement.lang = state.locale;
    }
    if (state.context && typeof state.context.surface === "string") {
      document.documentElement.dataset.surface = state.context.surface;
    }
  }

  function emit(name, payload) {
    const handlers = listeners.get(name);
    if (!handlers) return;
    for (const fn of [...handlers]) {
      try {
        fn(payload);
      } catch (err) {
        console.error("[lever-bridge] listener error:", err);
      }
    }
  }

  let resolveReady;
  let rejectReady;
  const readyPromise = new Promise((resolve, reject) => {
    resolveReady = resolve;
    rejectReady = reject;
  });

  function onPortMessage(event) {
    const msg = event.data;
    if (!msg || typeof msg !== "object") return;
    if (msg.type === "res") {
      const entry = pending.get(msg.id);
      if (!entry) return;
      pending.delete(msg.id);
      if (msg.ok) {
        entry.resolve(msg.data);
      } else {
        const err = new Error(
          (msg.error && msg.error.message) || "Lever bridge request failed",
        );
        err.code = (msg.error && msg.error.code) || "bridge_error";
        entry.reject(err);
      }
      return;
    }
    if (msg.type === "event") {
      if (msg.name === "theme") {
        applyHostState({ theme: msg.data });
      } else if (msg.name === "locale") {
        applyHostState({ locale: msg.data });
      } else if (msg.name === "context") {
        applyHostState({ context: msg.data });
      }
      emit(msg.name, msg.data);
    }
  }

  function onWindowMessage(event) {
    if (!parentOrigin || event.origin !== parentOrigin) return;
    const msg = event.data;
    if (!msg || msg.type !== "lever:init" || !event.ports || !event.ports[0]) {
      return;
    }
    if (nonce && msg.nonce && msg.nonce !== nonce) return;
    window.removeEventListener("message", onWindowMessage);
    port = event.ports[0];
    port.onmessage = onPortMessage;
    port.start();
    applyHostState(msg.state);
    resolveReady(hostState);
  }

  window.addEventListener("message", onWindowMessage);

  if (window.parent && window.parent !== window && nonce && parentOrigin) {
    window.parent.postMessage({ type: "lever:hello", nonce }, parentOrigin);
  } else {
    rejectReady(new Error("Lever bridge must run inside a Lever plugin view iframe"));
  }

  async function call(method, paramsObj) {
    await readyPromise;
    return new Promise((resolve, reject) => {
      const id = String(++seq);
      pending.set(id, { resolve, reject });
      port.postMessage({
        type: "req",
        id,
        method,
        params: paramsObj === undefined ? {} : paramsObj,
      });
    });
  }

  function on(eventName, handler) {
    if (typeof handler !== "function") return () => {};
    let set = listeners.get(eventName);
    if (!set) {
      set = new Set();
      listeners.set(eventName, set);
    }
    set.add(handler);
    return () => {
      set.delete(handler);
    };
  }

  window.lever = Object.freeze({
    ready: () => readyPromise,
    getHostState: () => hostState,
    on,
    call,
    backend: Object.freeze({
      invoke: (action, actionParams) =>
        call("backend.invoke", { action, params: actionParams }),
    }),
    storage: Object.freeze({
      get: (key) => call("storage.get", { key }),
      set: (key, value) =>
        call("storage.set", {
          key,
          value: typeof value === "string" ? value : JSON.stringify(value),
        }),
      delete: (key) => call("storage.delete", { key }),
      list: (prefix) => call("storage.list", { prefix: prefix || "" }),
    }),
    agents: Object.freeze({
      list: () => call("agents.list"),
    }),
    chat: Object.freeze({
      list: (agentId) => call("chat.list", { agentId: agentId || "" }),
      messages: (sessionId, options) =>
        call("chat.messages", { sessionId, ...(options || {}) }),
      compose: (options) => call("chat.compose", options),
      send: (options) => call("chat.send", options),
    }),
    tasks: Object.freeze({
      list: (options) => call("tasks.list", options || {}),
      create: (input) => call("tasks.create", input),
      update: (id, patch) => call("tasks.update", { id, patch }),
    }),
    notes: Object.freeze({
      list: () => call("notes.list"),
      get: (id) => call("notes.get", { id }),
      create: (input) => call("notes.create", input),
      update: (id, patch) => call("notes.update", { id, patch }),
    }),
    ui: Object.freeze({
      toast: (message, level) =>
        call("ui.toast", { message, level: level || "info" }),
      setTitle: (title) => call("ui.setTitle", { title }),
      navigate: (target) => call("ui.navigate", target),
      openExternal: (url) => call("ui.openExternal", { url }),
    }),
  });
})();
