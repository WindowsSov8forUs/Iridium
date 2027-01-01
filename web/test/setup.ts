// What index.html carries from the daemon (internal/webui): this Iridium is the node "home".
const meta = document.createElement("meta");
meta.name = "ir-node";
meta.content = "home";
document.head.append(meta);

// As the browser's own: an animation cancelled that nobody waits for is no error (happy-dom's is).
const { animate } = Element.prototype;
Element.prototype.animate = function (...x) {
  const a = animate.apply(this, x);
  a.finished.catch(() => {});
  return a;
};

// The unit suite has no daemon. Unconfigured background queries should see
// an offline server, even on machines running something on happy-dom's port.
const fetchResource = globalThis.fetch;
globalThis.fetch = async (input, init) => {
  const url = new URL(typeof input === "object" && "url" in input ? input.url : input, location.href);
  if (url.origin === location.origin && url.pathname.startsWith("/v1/")) {
    throw new TypeError(`Unmocked API request to ${url.pathname}`);
  }
  return fetchResource(input, init);
};
