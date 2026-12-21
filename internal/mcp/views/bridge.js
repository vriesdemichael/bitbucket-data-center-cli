// The view's side of MCP Apps (2026-01-26): JSON-RPC 2.0 over postMessage
// with the host that renders it. Written for this page rather than taken
// from the reference SDK, which would put some 400 KB of dependencies into
// every view; the protocol it covers is small and stable.

const APPS_PROTOCOL_VERSION = "2026-01-26";
const REQUEST_TIMEOUT_MS = 30000;

function createBridge(appInfo) {
  let nextID = 1;
  const pending = new Map();
  const listeners = new Map();

  function post(message) {
    // The host's origin is not known inside its sandbox, so "*" is the only
    // target there is. What leaves this way is the view's own requests.
    window.parent.postMessage(message, "*");
  }

  function request(method, params, timeout = REQUEST_TIMEOUT_MS) {
    const id = nextID++;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error(method + " got no answer"));
      }, timeout);
      pending.set(id, {
        resolve: (value) => { clearTimeout(timer); resolve(value); },
        reject: (error) => { clearTimeout(timer); reject(error); },
      });
      post({ jsonrpc: "2.0", id, method, params });
    });
  }

  function notify(method, params) {
    post({ jsonrpc: "2.0", method, params });
  }

  function respond(id, result) {
    post({ jsonrpc: "2.0", id, result });
  }

  // room is the most width a host lets an inline view have, where it gives a
  // most rather than a width it holds the frame to. Codex 26.1204 gives only a
  // most, starts the frame wider than that, and sizes the frame to the width the
  // view reports, so a view that reported the width it was started at kept a
  // frame that ran past the edge Codex shows. An inline view is laid out within
  // the most (view.css), and reports no more.
  let room = null;
  function noteRoom(context) {
    const dimensions = context && context.containerDimensions;
    if (!dimensions || typeof dimensions !== "object") return;
    room = typeof dimensions.width !== "number" && typeof dimensions.maxWidth === "number" && dimensions.maxWidth > 0
      ? Math.floor(dimensions.maxWidth) : null;
    document.documentElement.style.setProperty("--bb-room", room ? room + "px" : "none");
  }
  listeners.set("ui/notifications/host-context-changed", [noteRoom]);

  // A view lays itself out, and would report its size, before the host has
  // answered ui/initialize, so before it knows the most width. The latest size
  // waits for that answer instead, and goes then, within the most.
  let initialized = false;
  let heldSize = null;
  function sendSize(width, height) {
    const inline = document.documentElement.dataset.mode !== "fullscreen";
    notify("ui/notifications/size-changed", { width: room && inline ? Math.min(width, room) : width, height });
  }

  function emit(method, params) {
    for (const listener of listeners.get(method) || []) {
      try {
        listener(params);
      } catch (error) {
        console.error(error);
      }
    }
  }

  window.addEventListener("message", (event) => {
    // Only the host speaks to the view.
    if (event.source !== window.parent) return;
    const message = event.data;
    if (!message || typeof message !== "object" || message.jsonrpc !== "2.0") return;

    if (typeof message.method !== "string") {
      const waiting = pending.get(message.id);
      if (!waiting) return;
      pending.delete(message.id);
      if (message.error) {
        waiting.reject(new Error(message.error.message || "the host refused the request"));
      } else {
        waiting.resolve(message.result);
      }
      return;
    }

    if (message.id !== undefined && message.id !== null) {
      switch (message.method) {
        case "ping":
          respond(message.id, {});
          return;
        case "ui/resource-teardown":
          emit("teardown", message.params);
          respond(message.id, {});
          return;
        default:
          post({ jsonrpc: "2.0", id: message.id, error: { code: -32601, message: "Method not found" } });
          return;
      }
    }

    emit(message.method, message.params);
  });

  return {
    on(method, listener) {
      const list = listeners.get(method) || [];
      list.push(listener);
      listeners.set(method, list);
    },

    async connect(timeout) {
      const result = await request("ui/initialize", {
        appInfo,
        appCapabilities: { availableDisplayModes: ["inline", "fullscreen"] },
        protocolVersion: APPS_PROTOCOL_VERSION,
      }, timeout);
      noteRoom(result && result.hostContext);
      notify("ui/notifications/initialized", {});
      initialized = true;
      if (heldSize) {
        sendSize(heldSize.width, heldSize.height);
        heldSize = null;
      }
      return result || {};
    },

    reportSize(width, height) {
      if (!initialized) {
        heldSize = { width, height };
        return;
      }
      sendSize(width, height);
    },

    openLink(url) {
      return request("ui/open-link", { url });
    },

    // A call of one of bb's tools, which the host passes to the server.
    callTool(name, args, timeout) {
      return request("tools/call", { name, arguments: args }, timeout);
    },

    // A read of one of bb's resources, which the host passes to the server.
    readResource(uri, timeout) {
      return request("resources/read", { uri }, timeout);
    },

    requestDisplayMode(mode) {
      return request("ui/request-display-mode", { mode });
    },

    // The context the model reads on its next turn. Each call replaces the
    // last; nothing is sent to the model until the person writes.
    updateModelContext(text) {
      return request("ui/update-model-context", { content: [{ type: "text", text }] });
    },

    // A message in the person's name. Only ever sent from a click.
    sendMessage(text) {
      return request("ui/message", { role: "user", content: [{ type: "text", text }] });
    },
  };
}
