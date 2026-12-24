// The client check (ADR-107): measures what this client's host lets a view do,
// which a server cannot see, and says what it means for bb's views (ADR-106).
//
// It is laid out for the person who asked: a tile for each thing they would
// notice a view do or not do, which opens on a press to what it means, and every
// measurement and the report closed under Technical details. What needs no press
// runs when the page opens; a link, full screen and sending to the chat wait for
// the person's press on their tile, since a host acts on those only after a click.
//
// The report does not depend on the route it is testing: it shows here as text to
// select, goes to the model through the view's context, and goes to the server
// where the host passes tool calls. It holds no credential, pull request or person,
// and not Bitbucket's address, which is scrubbed from all of them.
//
// The check needs nothing of what it measures: its marks and pictures are drawn
// shapes and the views' own styles, and its tiles open without a call.

const SETTINGS = /*BB_CHECK_CONFIG*/{};
const CHECK_KEY = "io.github.vriesdemichael.bb/check";
const CHECK_TOOL = "view_check";
const CHECK_TIMEOUT_MS = 10000;
const LADDER_TIMEOUT_MS = 30000;
const WAIT_FOR_RESULT_MS = 8000;
const HOST_FOLLOWS_MS = 800;
// The report stays under what the server keeps: the latest of the host's changes
// and of what its policy stopped, with a count of the rest.
const MAX_CHANGES = 20;
const MAX_VIOLATIONS = 20;
// The sizes a view's own calls try, in KiB, each until one does not arrive. The
// largest a view carries in practice is under a mebibyte, though sixty avatars
// of the most Bitbucket allows could take it to some twenty. The ladder stops at
// four all the same, because a larger answer can cost more than the step: Codex
// 26.1204 closed its connection to bb on 16 MiB, so the check's report and every
// later call of bb's were lost.
const META_LADDER_KIB = [64, 256, 1024, 4096];
// An address that cannot resolve, so nothing leaves the machine even in a host
// that enforces no policy.
const UNLISTED = "https://bb-check.invalid";
// Reserved for documentation, so a press opens nothing of anyone's.
const LINK_HTTPS = "https://example.com/?bb-check";
const LINK_HTTP = "http://example.com/?bb-check";
const TEST_MESSAGE = "This is a test from bb's client check, to see whether a view can send to the chat. Please ignore it.";
const ONE_PIXEL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";

const bridge = createBridge({ name: "bb-check", version: "1" });

// The report, as far as it has got.
const report = {
  bb: { version: SETTINGS.version || null, page_build: SETTINGS.build || null, answer_version: null, answer_build: null, builds_differ: null },
  // Which running bb answered the agent's call, and which a view's own: a host
  // may pass a view's calls to another bb than the one the agent talks to.
  instances: { answer: null, view_call: null, same: null },
  tiles: {},
  headline: null,
  warnings: [],
  initialize: null,
  frame: null,
  tool_result: { arrived: false },
  meta_size: {},
  resources_read: {},
  tools_call: null,
  passed_undeclared: [],
  data_image: null,
  network: {},
  sandbox_csp: null,
  policy_violations: [],
  policy_violations_dropped: 0,
  model_context: null,
  size: null,
  presses: {},
  display_mode_changes: [],
  display_mode_changes_dropped: 0,
  declared_only: {},
  server: null,
  not_capturable: [
    "Whether the model sees a result's _meta or structuredContent: only the model's own requests show that.",
    "Whether the model reads what a view hands it through its context: a host takes it and may drop it.",
    "Where a client stores a result on disk.",
  ],
};

const state = {
  running: true, waited: false, standalone: false, copied: "", busy: null, spacer: null,
  open: null, details: false, ownFullscreen: false, fullscreen: false,
};

// The tiles: what a person notices bb's views do or not do, each a row of
// ADR-106's table, with what they get where it works and what they get without
// it. They follow what bb's views ask of a host, not another server's.
const TILES = {
  drawing: {
    name: "Drawing",
    works: "A view draws what the agent shows you as soon as the answer arrives.",
    without: "A view says it cannot be drawn, and the agent answers in words.",
  },
  updates: {
    name: "Updates and actions",
    works: "A view stays current while you watch it, opens a pull request's other tabs and lists in place, approves and comments where bb lets the agent, and a pull request form suggests branches and reviewers and is submitted from the view.",
    without: "A view says when it was read and that it does not update. Its tabs and actions open Bitbucket, and a pull request form hands what you wrote to the conversation.",
  },
  links: {
    name: "Links",
    press: "link",
    // Whether a page opened only the person sees: a host can answer that it
    // opened an http address and open nothing.
    asks: {
      said: "This app answered that it opened Bitbucket's address. Some apps answer so and open nothing, and only you can see which this is.",
      question: "Did Bitbucket open, in your browser or in this app?",
      yes: "It opened",
      no: "Nothing opened",
    },
    works: "A link in a view opens in your browser.",
    without: "A view shows the address, with Copy, for you to open yourself.",
  },
  fullscreen: {
    name: "Full screen",
    press: "fullscreen",
    works: "Expand opens a pull request, a list or a diff over the whole window, where a diff is Bitbucket's diff page, one file at a time.",
    without: "Expand opens the view in place, in the conversation.",
  },
  chat: {
    name: "Ask in chat",
    press: "message",
    works: "Ask about this puts lines you picked in a diff into the conversation, and a pull request form can hand what you wrote to it.",
    without: "A view offers no Ask about this. A pull request form hands what you wrote over through the view's context, or as text to select.",
  },
};

const STATE_WORDS = {
  works: "Works",
  partly: "Partly",
  not_here: "Not here",
  press_to_try: "Press to try",
  asks: "Did it work?",
  checking: "Checking",
};

const STATE_ICONS = {
  works: "buildSuccessful",
  partly: "buildUnknown",
  not_here: "buildCancelled",
  press_to_try: "arrow",
  asks: "buildUnknown",
  checking: "buildInProgress",
};

function capabilities() {
  return (report.initialize && report.initialize.host_capabilities) || {};
}

// offersFullscreen goes as the views go: a host that lists its display modes is
// taken at its word, and one that lists none is asked.
function offersFullscreen() {
  const listed = report.initialize && report.initialize.available_display_modes;
  return Array.isArray(listed) ? listed.includes("fullscreen") : Boolean(report.initialize);
}

// tileState says what a view does in this client: a thing the host does not
// say it does is not here, whatever the check's own try of it found, since a
// view takes the host at its word and never tries it.
function tileState(name) {
  if (!report.initialize) return "checking";
  const declared = capabilities();
  switch (name) {
    case "drawing":
      return drawing(declared);
    case "updates":
      if (!declared.serverTools) return "not_here";
      if (!report.tools_call) return "checking";
      return callsWork() ? "works" : "not_here";
    case "links":
      return tried(name, Boolean(declared.openLinks));
    case "fullscreen":
      return tried(name, offersFullscreen());
    case "chat":
      return tried(name, Boolean(declared.message));
  }
  return "checking";
}

function callsWork() {
  return Boolean(report.tools_call && report.tools_call.answered && !report.tools_call.is_error);
}

// drawing is whether a view gets what it draws: in show's answer, or failing
// that through a call of its own, which a host may hold to a size.
function drawing(declared) {
  if (!report.tool_result.arrived) return state.waited ? "not_here" : "checking";
  const server = report.server || {};
  if (server.shown === false) return "not_here";
  if (report.tool_result.meta) return "works";
  if (!declared.serverTools) return "not_here";
  if (!report.tools_call) return "checking";
  if (!callsWork()) return "not_here";
  const sizes = report.meta_size;
  if (sizes.view_call_failed_at_kib === undefined) return state.running ? "checking" : "works";
  return sizes.view_call_largest_kib ? "partly" : "not_here";
}

// tried is a thing the host only vouches for: press to try until a press worked
// or failed. Where only the person sees whether it worked, a press the host
// took asks them, and their word decides.
function tried(name, offered) {
  if (!offered) return "not_here";
  const done = report.presses[TILES[name].press];
  if (!done) return "press_to_try";
  if (!done.took) return "not_here";
  if (!TILES[name].asks) return "works";
  if (done.person_says === undefined) return "asks";
  return done.person_says ? "works" : "not_here";
}

// The check's sentences call the client this app. A host's name for itself is
// not always the name its person knows it by: Codex names itself chatgpt, and
// Goose MCP-UI Host. The line under the tiles and the report keep the name the
// host gave.

// headline is the one line above the tiles. It says nothing is missing only once
// every tile was found working.
function headline(states) {
  const values = Object.values(states);
  if (state.running || values.includes("checking")) return "Checking what this app lets bb's views do…";
  if (values.includes("not_here") || values.includes("partly")) return "In this app, bb's views do less than they can. Press a tile that says Not here or Partly to see what you get instead.";
  if (values.includes("asks")) return "Nothing was found missing so far. Answer the question under the tile that asks: only you can see whether it worked.";
  if (values.includes("press_to_try")) return "Nothing was found missing so far. Press each tile that says Press to try: only your press tries it.";
  return "In this app, bb's views can do everything checked here.";
}

// warnings are what stops every view, said above the tiles, since no tile is true
// while they hold.
function warnings() {
  const out = [];
  if (report.bb.builds_differ) {
    out.push("This page and check_views' answer come from two builds of bb. The app may have kept the page from before bb was updated, or drawn an answer it kept in the page of the bb it runs now. Ask for check_views again; if this stays, in a new conversation.");
  }
  if (state.waited && !report.tool_result.arrived) {
    out.push("check_views' answer never reached this page, and a view draws what show answers. The other tiles say what a view could do once it has drawn.");
  } else if (report.server && report.server.shown === false) {
    out.push("This app draws this page and told bb it displays no views, so show shows nothing in it.");
  }
  return out;
}

// effects says what the answers mean for bb's views, not only what they are.
function effects() {
  const out = [];
  const initialized = report.initialize;
  const declared = capabilities();
  if (initialized && !declared.serverTools) {
    out.push("The host declares no serverTools: views do not stay current, their tabs and actions open Bitbucket instead, and a pull request form cannot submit.");
  } else if (report.tools_call && (report.tools_call.error || report.tools_call.is_error)) {
    out.push("The host declares serverTools, and the check's call failed" + (report.tools_call.error ? " (" + report.tools_call.error + ")" : "") + ". Unless view_check was excluded, views fail where they read themselves again or act.");
  }
  const fullscreen = report.presses.fullscreen;
  if (fullscreen && !fullscreen.took) {
    out.push("The host was asked for fullscreen and did not give it: a view's Expand opens in place.");
  }
  if (declared.updateModelContext) {
    out.push("The host takes a view's context. Whether the model reads it is not known here, so Add to chat context promises only that it was taken.");
  } else if (initialized) {
    out.push("The host declares no updateModelContext: views offer no Add to chat context, and the model is not told what a person opens in one.");
  }
  if (initialized && !declared.message) {
    out.push("The host declares no message: views offer no Ask about this.");
  }
  if (initialized && !declared.openLinks) {
    out.push("The host declares no openLinks: a link in a view is shown to copy.");
  }
  const link = report.presses.link;
  if (declared.openLinks && link && link.took && link.person_says === false) {
    out.push("The host answered that it opened Bitbucket's address, and the person saw nothing open. " + (SETTINGS.scheme === "http"
      ? "A view shows an http address to copy after each press, so its links can still be opened by hand."
      : "A view takes the host's answer for an https address, so its links seem to do nothing here."));
  }
  if (report.tool_result.arrived && !report.tool_result.meta && !(report.server && report.server.shown === false)) {
    out.push("The host passed check_views' answer on without the data a view draws from." + droppedRead(declared));
  }
  if (report.instances.same === false) {
    // The answer's bb may also have stopped: a host can draw an answer it kept
    // from an earlier conversation, and a later bb answers the view's calls. Only
    // a fresh answer tells the two apart.
    out.push("A view's call reached another bb than the one that answered check_views. Either the host passes a view's calls to another running bb than the one the agent talks to, or it drew an answer it kept from a bb that has since stopped. Ask for check_views again: if this stays, the host passes a view's calls on, diagnose's counts of a view's reads and calls stay at nothing, and this report is what says what a view can do.");
  }
  const caller = report.tools_call && report.tools_call.caller;
  if (caller && caller.displays_views === false) {
    out.push("A view's calls arrive declaring no views: a server that refuses such calls refuses this view's.");
  }
  if (report.passed_undeclared.length > 0) {
    out.push("The host passed on what it did not declare (" + report.passed_undeclared.join(", ") + "). bb's views go by what it declares, and do not use it.");
  }
  return out.concat(warnings());
}

// droppedRead says what a view does about an answer that lost what it draws: it
// reads that with a call of its own, where those pass and keep their _meta.
function droppedRead(declared) {
  const sizes = report.meta_size;
  if (!declared.serverTools || (report.tools_call && (report.tools_call.error || report.tools_call.is_error))) {
    return " A view cannot read it with a call of its own here, so it says it cannot be drawn.";
  }
  if (sizes.view_call_largest_kib) {
    return " A view reads it with a call of its own, which kept its data here up to " + sizes.view_call_largest_kib + " KiB.";
  }
  if (sizes.view_call_failed_at_kib) {
    return " A view's own call lost " + sizes.view_call_failed_at_kib + " KiB of data too, so a view that carries as much says it cannot be drawn.";
  }
  return "";
}

// addressForms are the ways Bitbucket's address gets written: as the server wrote
// them, and as a browser puts it in order, lower case and in punycode.
function addressForms() {
  const forms = (SETTINGS.forms || []).slice();
  try {
    const parsed = new URL(SETTINGS.bitbucket);
    forms.push(parsed.origin, parsed.host, parsed.hostname);
  } catch {
    // An address a browser cannot read writes no form of its own.
  }
  return [...new Set(forms)].filter(Boolean).sort((a, b) => b.length - a.length);
}

// ADDRESS finds the address in any string, in any case, as whole names: a host
// called "git" leaves "digit" alone, and a dot at the end of a sentence does not go
// on with it. The server's scrub of what it keeps reads the same.
const ADDRESS = addressForms().map((form) => new RegExp(
  "(^|[^a-z0-9-])" + form.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&") + "(?=$|[^a-z0-9.-]|\\.($|[^a-z0-9-]))", "gi"));

// scrub takes the address out of every string it is asked to write. Keys and the
// report's shape stay as they are.
function scrub(key, value) {
  if (typeof value !== "string") return value;
  return ADDRESS.reduce((text, matcher) => text.replace(matcher, "$1<bitbucket>"), value);
}

// settle writes what the tiles, the line above them and the warnings say into
// the report, so whoever reads it sees what the person saw.
function settle() {
  const states = {};
  for (const name of Object.keys(TILES)) states[name] = tileState(name);
  report.tiles = states;
  report.headline = scrub("", headline(states));
  report.warnings = warnings();
  return states;
}

// reportText is the report as it leaves the page, in every direction.
function reportText() {
  settle();
  return JSON.stringify(Object.assign({ effects: effects() }, report), scrub, 2);
}

function wait(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

// outcome is a request's answer, or that it failed and why.
async function outcome(answer, keep) {
  try {
    const result = await answer;
    if (result && result.isError) return { answered: true, is_error: true };
    return Object.assign({ answered: true }, keep ? keep(result) : null);
  } catch (error) {
    return { answered: false, error: (error && error.message) || "no answer" };
  }
}

// The checks that need no press.

function checkInitialize(result) {
  const declared = result.hostCapabilities || {};
  const context = result.hostContext || {};
  report.initialize = {
    host_info: result.hostInfo || null,
    protocol_version: result.protocolVersion || null,
    host_capabilities: declared,
    host_context_keys: Object.keys(context).sort(),
    available_display_modes: context.availableDisplayModes || null,
    display_mode: context.displayMode || null,
    container_dimensions: context.containerDimensions || null,
    platform: context.platform || null,
  };
  report.declared_only.logging = Boolean(declared.logging);
  state.fullscreen = context.displayMode === "fullscreen";
}

function checkFrame() {
  const ancestors = window.location.ancestorOrigins;
  report.frame = { origin: window.location.origin, ancestors: ancestors ? [...ancestors] : null };
}

function noteResult(result) {
  const payload = result && result._meta ? result._meta[CHECK_KEY] : undefined;
  const structured = result && result.structuredContent;
  report.tool_result = {
    arrived: true,
    content: Boolean(result && Array.isArray(result.content) && result.content.length > 0),
    structured_content: Boolean(structured),
    meta: Boolean(payload),
  };
  if (structured) {
    report.server = Object.assign({}, structured);
    noteInstance("answer", structured.instance);
  }
  // The answer's build against this page's. A host may keep a page for a session,
  // or draw a kept answer in the page of the bb it starts later, so either may be
  // the older: a build says only that the two differ.
  const build = payload ? payload.build : structured && structured.page;
  const version = payload ? payload.version : structured && structured.version;
  if (build) {
    report.bb.answer_build = build;
    report.bb.answer_version = version || null;
    report.bb.builds_differ = build !== SETTINGS.build;
  }
  if (payload) report.meta_size.model_call_kib = payload.meta_kib;
}

async function checkResources() {
  const read = (uri) => outcome(bridge.readResource(uri, CHECK_TIMEOUT_MS), (result) => {
    const first = (result && result.contents && result.contents[0]) || {};
    return { type: first.mimeType || null, has_text: typeof first.text === "string", has_blob: typeof first.blob === "string" };
  });
  const [page, image, text, pdf, template] = await Promise.all([
    read("ui://bb/check/page.html"),
    read("ui://bb/check/fixture.png"),
    read("ui://bb/check/fixture.txt"),
    read("ui://bb/check/fixture.pdf"),
    read("ui://bb/check/template/any"),
  ]);
  report.resources_read = { page, image, text, pdf, template };
  if (!capabilities().serverResources && [page, image, text, pdf, template].some((answer) => answer.answered && !answer.is_error)) {
    report.passed_undeclared.push("serverResources");
  }
}

function noteInstance(which, instance) {
  if (!instance) return;
  report.instances[which] = instance;
  const { answer, view_call: viewCall } = report.instances;
  if (answer && viewCall) report.instances.same = answer === viewCall;
}

async function checkToolCall() {
  report.tools_call = await outcome(bridge.callTool(CHECK_TOOL, {}, CHECK_TIMEOUT_MS), (result) => {
    const answered = (result && result.structuredContent) || {};
    return { reached_server: Boolean(result && result.structuredContent), caller: answered.caller || null, instance: answered.instance || null };
  });
  noteInstance("view_call", report.tools_call.instance);
  if (!report.tools_call.answered || report.tools_call.is_error) return;
  if (!capabilities().serverTools) report.passed_undeclared.push("serverTools");
  render();
  // The largest result that reaches a view through its own calls, which a host
  // may treat otherwise than the model's.
  for (const kib of META_LADDER_KIB) {
    const result = await outcome(bridge.callTool(CHECK_TOOL, { meta_kib: kib }, LADDER_TIMEOUT_MS), (answer) => ({
      arrived: Boolean(answer && answer._meta && answer._meta[CHECK_KEY]),
    }));
    if (!result.arrived) {
      report.meta_size.view_call_failed_at_kib = kib;
      break;
    }
    report.meta_size.view_call_largest_kib = kib;
    render();
  }
}

function drawsImage(url, timeout) {
  return new Promise((resolve) => {
    const image = new Image();
    const timer = setTimeout(() => resolve(false), timeout);
    image.onload = () => { clearTimeout(timer); resolve(image.naturalWidth > 0); };
    image.onerror = () => { clearTimeout(timer); resolve(false); };
    image.src = url;
  });
}

// A policy's violation is an event, and it says what was blocked. Every one goes
// into the report, the latest kept, since the page itself needs nothing a policy
// could stop and so anything stopped is a measurement.
const violations = [];
document.addEventListener("securitypolicyviolation", (event) => {
  violations.push({ blocked: event.blockedURI, directive: event.effectiveDirective });
  report.policy_violations.push({ blocked: event.blockedURI, directive: event.effectiveDirective });
  if (report.policy_violations.length > MAX_VIOLATIONS) {
    report.policy_violations.shift();
    report.policy_violations_dropped++;
  }
});

function originOfURL(url) {
  try {
    return new URL(url).origin;
  } catch {
    return null;
  }
}

// violationFor is the directive that stopped a kind of request to this address.
function violationFor(url, kind) {
  const found = violations.find((violation) => originOfURL(violation.blocked) === originOfURL(url) && violation.directive === kind);
  return found ? found.directive : null;
}

async function fetchReaches(url) {
  try {
    await fetch(url, { mode: "no-cors", credentials: "omit", cache: "no-store", signal: AbortSignal.timeout(CHECK_TIMEOUT_MS) });
    return true;
  } catch {
    return false;
  }
}

// checkNetwork asks for a fetch and an image, of nothing anyone wrote: Bitbucket's
// status, and the default avatar of a user that does not exist. Their outcome goes
// into the report, and nothing they answer does.
async function checkNetwork() {
  const base = SETTINGS.bitbucket;
  const image = (url) => drawsImage(url, CHECK_TIMEOUT_MS);
  const targets = {
    bitbucket_fetch: { url: base + "/status", kind: "connect-src", look: fetchReaches },
    bitbucket_image: { url: base + "/users/bb-check/avatar.png?s=16", kind: "img-src", look: image },
    unlisted_fetch: { url: UNLISTED + "/status", kind: "connect-src", look: fetchReaches },
    unlisted_image: { url: UNLISTED + "/image.png", kind: "img-src", look: image },
  };
  const names = Object.keys(targets);
  const reached = await Promise.all(names.map((name) => targets[name].look(targets[name].url)));
  // The violation's event comes a moment after the failure it explains.
  await wait(100);
  names.forEach((name, index) => {
    report.network[name] = { got_through: reached[index], policy_violation: violationFor(targets[name].url, targets[name].kind) };
  });
  report.sandbox_csp = {
    host_says_approved: (capabilities().sandbox || {}).csp || null,
    got_through: names.filter((name) => report.network[name].got_through),
    blocked_by_policy: names.filter((name) => report.network[name].policy_violation),
  };
}

// watchSize tells the host how tall the page is, which it sizes an inline frame to.
function watchSize() {
  let queued = false;
  const app = document.getElementById("app");
  new ResizeObserver(() => {
    if (queued) return;
    queued = true;
    requestAnimationFrame(() => {
      queued = false;
      bridge.reportSize(Math.ceil(document.documentElement.clientWidth), Math.ceil(app.getBoundingClientRect().height));
    });
  }).observe(app);
}

// checkSize grows the view past its frame and shrinks it again, and looks at
// whether the frame follows what it reports and whether a scrollbar stays. The
// check is short, so it grows by more than a host holds a view to: once grown, the
// frame's height is that hold.
async function checkSize() {
  if (state.fullscreen) {
    report.size = { measured: false, why: "the view is in fullscreen" };
    return;
  }
  const app = document.getElementById("app");
  await wait(HOST_FOLLOWS_MS);
  const before = window.innerHeight;
  state.spacer = el("div", { class: "size-spacer" });
  state.spacer.style.height = Math.max(600, before + 400 - app.getBoundingClientRect().height) + "px";
  render();
  await wait(HOST_FOLLOWS_MS);
  const grown = window.innerHeight;
  state.spacer = null;
  render();
  await wait(HOST_FOLLOWS_MS);
  const shrunk = window.innerHeight;
  report.size = {
    measured: true,
    follows_growth: grown > before,
    follows_shrinking: shrunk < grown,
    grown_height_px: grown,
    scrollbar_px_after: window.innerWidth - document.documentElement.clientWidth,
  };
}

async function checkModelContext() {
  report.model_context = await outcome(bridge.updateModelContext("bb's client check is measuring what this client lets a view do."));
}

// share sends the report where it can go: to the model through the view's context,
// and to the server where the host passes tool calls, for the next diagnose.
async function share() {
  const text = reportText();
  await outcome(bridge.updateModelContext("What bb's client check measured in this client:\n\n" + text));
  if (report.tools_call && report.tools_call.answered && !report.tools_call.is_error) {
    await outcome(bridge.callTool(CHECK_TOOL, { report: JSON.parse(text) }, CHECK_TIMEOUT_MS));
  }
}

// shareSoon sends a report that has changed since, once it settles.
let shareTimer = null;
function shareSoon() {
  if (state.running) return;
  clearTimeout(shareTimer);
  shareTimer = setTimeout(share, 300);
}

async function runChecks() {
  checkFrame();
  report.data_image = await drawsImage(ONE_PIXEL, CHECK_TIMEOUT_MS);
  render();
  await Promise.all([checkResources(), checkToolCall(), checkNetwork(), checkModelContext()]);
  render();
  await checkSize();
  state.running = false;
  render();
  await share();
}

// The tries a tile's press makes, each of something a host only vouches for.
const TRIES = {
  link: () => outcome(bridge.openLink(SETTINGS.bitbucket || LINK_HTTPS)).then((answer) => Object.assign(answer, { took: answer.answered && !answer.is_error, opened: "bitbucket" })),
  fullscreen: () => outcome(bridge.requestDisplayMode("fullscreen"), (result) => ({ mode: (result && result.mode) || null })).then((answer) => {
    answer.took = answer.answered && answer.mode === "fullscreen";
    if (answer.took) {
      state.ownFullscreen = true;
      setMode("fullscreen");
    }
    return answer;
  }),
  // The report gives the text it sent, so whoever reads the report can find the
  // message in the conversation by it.
  message: () => outcome(bridge.sendMessage(TEST_MESSAGE)).then((answer) => Object.assign(answer, { took: answer.answered && !answer.is_error, text: TEST_MESSAGE })),
};

// The presses only a developer needs, under Technical details.
const PRESSES = {
  link_other_scheme: {
    label: () => "ui/open-link, " + (SETTINGS.scheme === "http" ? "https" : "http") + " to example.com",
    asks: "Did a page open?",
    run: () => outcome(bridge.openLink(SETTINGS.scheme === "http" ? LINK_HTTPS : LINK_HTTP)),
  },
  window_open: {
    label: () => "window.open",
    asks: "Did a page open?",
    run: async () => ({ answered: true, returned_a_window: Boolean(window.open(LINK_HTTPS, "_blank")) }),
  },
  clipboard: {
    label: () => "Clipboard write",
    run: async () => {
      try {
        await navigator.clipboard.writeText("bb client check");
        return { answered: true };
      } catch (error) {
        return { answered: false, error: (error && error.name) || "no clipboard" };
      }
    },
  },
  inline: {
    label: () => "ui/request-display-mode, inline",
    run: () => outcome(bridge.requestDisplayMode("inline"), (result) => ({ mode: (result && result.mode) || null })).then((answer) => {
      if (answer.mode) setMode(answer.mode);
      return answer;
    }),
  },
};

// pressTile opens or closes what a tile means, and tries first what has not been
// tried. While the host answers, the tile takes no second press.
async function pressTile(name) {
  if (state.busy) return;
  if (tileState(name) === "press_to_try") {
    await tryTile(name);
    state.open = name;
    render();
    return;
  }
  state.open = state.open === name ? null : name;
  render();
}

async function tryTile(name) {
  const press = TILES[name].press;
  state.busy = name;
  render();
  try {
    report.presses[press] = await TRIES[press]();
  } catch (error) {
    report.presses[press] = { answered: false, took: false, error: (error && error.message) || "it failed" };
  }
  state.busy = null;
  render();
  shareSoon();
}

async function pressDetail(name) {
  if (state.busy) return;
  state.busy = name;
  render();
  try {
    report.presses[name] = await PRESSES[name].run();
  } catch (error) {
    report.presses[name] = { answered: false, error: (error && error.message) || "it failed" };
  }
  state.busy = null;
  render();
  shareSoon();
}

// said is the person's own word on what a press did, which nothing else can see.
function said(name, seen) {
  report.presses[name].person_says = seen;
  render();
  shareSoon();
}

function setMode(mode) {
  state.fullscreen = mode === "fullscreen";
  if (!state.fullscreen) state.ownFullscreen = false;
  document.documentElement.dataset.mode = state.fullscreen ? "fullscreen" : "inline";
}

function backToChat() {
  bridge.requestDisplayMode("inline")
    .then((result) => setMode(result && result.mode ? result.mode : "inline"), () => {})
    .finally(render);
}

// The pictures: a view as it looks where the thing works, beside one as it looks
// here. They hold a made-up example and nothing of the person's, and cannot be
// pressed or read as a view.

const EXAMPLE_TITLE = "Add retries to the payment client";
const EXAMPLE_ADDRESS = "https://bitbucket.example.com/projects/PAY/repos/payments/pull-requests/42";

function fake(label, extraClass) {
  return el("span", { class: "button fake" + (extraClass ? " " + extraClass : "") }, label);
}

function miniCard(...extra) {
  return el("div", { class: "mini-card" },
    el("div", { class: "mini-title" }, icon("pullRequest"), EXAMPLE_TITLE),
    el("div", { class: "mini-meta faint" }, "PAY / payments · #42 · feature/retries into main"),
    extra);
}

function miniDiff(selected) {
  const lines = [
    [" ", "func (c *Client) Pay(ctx context.Context) error {"],
    ["-", "\treturn c.send(ctx)"],
    ["+", "\treturn retry(ctx, 3, c.send)"],
    [" ", "}"],
  ];
  return el("div", { class: "mini-diff mono" }, lines.map(([sign, text], index) =>
    el("div", { class: "mini-line" + (sign === "+" ? " added" : sign === "-" ? " removed" : "") + (selected && index >= 1 && index <= 2 ? " selected" : "") },
      el("span", { class: "mini-sign" }, sign), text)));
}

function miniSelection(asks, adds) {
  return el("div", { class: "mini-actions" },
    el("span", { class: "mini-meta" }, "2 lines of src/client.go"),
    adds ? fake("Add to chat context") : null,
    asks ? fake("Ask about this", "primary") : null,
    fake("Clear", "ghost"));
}

function miniTabs() {
  return el("div", { class: "mini-tabs" }, el("span", { class: "mini-tab on" }, "Overview"), el("span", { class: "mini-tab" }, "Diff"), el("span", { class: "mini-tab" }, "Commits"));
}

// The views' own words, as they say them where a host does less.
const PICTURES = {
  drawing: {
    works: () => miniCard(miniTabs(), el("div", { class: "mini-stamp faint" }, "As of 10:02")),
    here: () => el("div", { class: "notice" }, "This client passed bb's answer on without what the view draws, so it cannot be drawn here. Ask for it in the conversation instead."),
  },
  updates: {
    works: () => miniCard(miniTabs(),
      el("div", { class: "mini-actions" }, fake("Approve"), fake("Request changes", "ghost")),
      el("div", { class: "mini-stamp faint" }, "As of 10:02", icon("refresh"))),
    here: () => miniCard(miniTabs(),
      el("div", { class: "mini-actions" }, fake("Approve"), fake("Request changes", "ghost")),
      el("div", { class: "mini-stamp faint" }, "This client does not let a view act, so these open Bitbucket."),
      el("div", { class: "mini-stamp faint" }, "As of 10:02 · does not update in this client")),
  },
  links: {
    works: () => el("div", { class: "mini-window" },
      el("div", { class: "mini-bar mono" }, "bitbucket.example.com"),
      el("div", { class: "mini-title" }, EXAMPLE_TITLE)),
    here: () => {
      const why = linkWhy();
      if (!why) return miniCard(el("div", { class: "mini-actions" }, fake("Open in Bitbucket", "ghost")));
      return el("div", { class: "notice link-notice" },
        el("p", {}, LINK_WORDS[why]),
        el("div", { class: "link-row" }, el("span", { class: "mono link-address" }, SETTINGS.scheme === "http" ? EXAMPLE_ADDRESS.replace("https:", "http:") : EXAMPLE_ADDRESS), fake("Copy", "ghost")));
    },
  },
  fullscreen: {
    works: () => el("div", { class: "mini-screen" },
      el("div", { class: "mini-meta faint" }, "src/client.go · 1 of 3 files"),
      miniDiff(false)),
    here: () => el("div", { class: "mini-chat" },
      el("div", { class: "mini-bubble" }),
      miniCard(miniDiff(false)),
      el("div", { class: "mini-bubble short" })),
  },
  // As a diff's selection bar is: Ask about this where the host takes a message,
  // Add to chat context where it takes a context.
  chat: {
    works: () => el("div", {}, miniDiff(true), miniSelection(true, true)),
    here: () => el("div", {}, miniDiff(true), miniSelection(false, Boolean(capabilities().updateModelContext))),
  },
};

// linkWhy is what a view in this app says above Bitbucket's address after a
// press, as a key of LINK_WORDS, or null where a view shows the address nowhere.
function linkWhy() {
  if (!capabilities().openLinks) return "none";
  const done = report.presses.link;
  if (done && !done.took) return "refused";
  return SETTINGS.scheme === "http" ? "unconfirmed" : null;
}

function pictures(name) {
  return el("div", { class: "pictures", "aria-hidden": "true", inert: true },
    el("figure", { class: "picture" }, el("figcaption", { class: "faint" }, "Where it works"), PICTURES[name].works()),
    el("figure", { class: "picture" }, el("figcaption", { class: "faint" }, "In this app"), PICTURES[name].here()));
}

// The page.

function tileButton(name, tileState) {
  const busy = state.busy === name;
  return el("button", {
    type: "button", class: "tile", "data-tile": name, "data-state": tileState, "data-focus": "tile-" + name,
    "aria-expanded": state.open === name ? "true" : "false", "aria-controls": "tile-panel", "aria-busy": busy ? "true" : null,
    onclick: () => pressTile(name),
  },
  el("span", { class: "tile-name" }, TILES[name].name),
  el("span", { class: "tile-state" }, icon(busy ? "buildInProgress" : STATE_ICONS[tileState]), busy ? "Trying…" : STATE_WORDS[tileState]));
}

// whyNot says what was found, in this app, for a tile that is not here.
function whyNot(name, done) {
  if (done && done.took) return "This app answered that it opened Bitbucket's address, and you saw nothing open. It may have asked you first: you can try again.";
  if (done) return "This app did not take the press. It may have asked you first, or turn it down for now: you can try again.";
  const declared = capabilities();
  const neverAsked = "This app does not say it does this, so bb's views never ask it.";
  switch (name) {
    case "drawing": {
      if (!report.tool_result.arrived) return "check_views' answer never reached this page.";
      if (report.server && report.server.shown === false) return "This app told bb it displays no views.";
      const dropped = "This app passes the answer on without what a view draws";
      if (!declared.serverTools) return dropped + ", and does not let a view read it again.";
      if (!callsWork()) return dropped + ", and refused the view's call to read it again.";
      return dropped + ", and lost it from the view's own call too.";
    }
    case "updates":
      return declared.serverTools ? "This app says it does this, and refused the check's call." : neverAsked;
    case "fullscreen":
      return "This app lists its display modes without full screen, so bb's views never ask for it.";
  }
  return neverAsked;
}

// instead is what a person gets where a tile is not here. A view takes a host's
// answer for an https address, so where the host took Bitbucket's and nothing
// opened, a view shows no address either.
function instead(name) {
  if (name === "links" && !linkWhy()) return "bb's views take this app's answer for an https address, so their links will seem to do nothing here. The agent can give you an address to open yourself.";
  return TILES[name].without;
}

// panel is what a tile means, opened under the tiles.
function panel(name, tileState) {
  const tile = TILES[name];
  const done = tile.press ? report.presses[tile.press] : null;
  const offered = tile.press && tileState !== "checking" && !(tileState === "not_here" && !done);
  const parts = [];
  if (tileState === "checking") {
    parts.push(el("p", {}, "Still checking."));
  } else if (tileState === "works") {
    parts.push(el("p", {}, tile.works));
    if (name === "drawing" && !report.tool_result.meta) {
      parts.push(el("p", { class: "faint" }, "This app passes the answer on without what a view draws, so a view reads it with a call of its own and draws a moment later."));
    }
  } else if (tileState === "press_to_try") {
    parts.push(el("p", {}, tile.works), el("p", { class: "faint" }, "This app says it does this. Press the tile to try it."));
  } else if (tileState === "partly") {
    parts.push(el("p", {}, "This app passes the answer on without what a view draws, so a view reads it with a call of its own, which kept up to " +
      report.meta_size.view_call_largest_kib + " KiB here. A larger view, such as a long diff, says it cannot be drawn, and the agent answers in words."));
    parts.push(pictures(name));
  } else if (tileState === "asks") {
    parts.push(el("p", {}, tile.asks.said), el("div", { class: "press-row" },
      el("span", {}, tile.asks.question),
      el("button", { type: "button", class: "button ghost", "data-said": tile.press + "-yes", "data-focus": "said-" + tile.press + "-yes", onclick: () => said(tile.press, true) }, tile.asks.yes),
      el("button", { type: "button", class: "button ghost", "data-said": tile.press + "-no", "data-focus": "said-" + tile.press + "-no", onclick: () => said(tile.press, false) }, tile.asks.no)));
  } else {
    parts.push(el("p", {}, whyNot(name, done)));
    parts.push(el("p", {}, "Instead: " + instead(name)));
    parts.push(pictures(name));
  }
  if (name === "chat" && done && done.took && done.person_says === undefined) {
    parts.push(el("div", { class: "press-row" },
      el("span", {}, "Did the test message arrive in the conversation, or is it waiting in your message box?"),
      el("button", { type: "button", class: "button ghost", "data-said": "message-sent", "data-focus": "said-sent", onclick: () => said("message", "sent") }, "In the conversation"),
      el("button", { type: "button", class: "button ghost", "data-said": "message-draft", "data-focus": "said-draft", onclick: () => said("message", "draft") }, "In my message box"),
      el("button", { type: "button", class: "button ghost", "data-said": "message-neither", "data-focus": "said-neither", onclick: () => said("message", "neither") }, "Neither")));
  }
  if (offered && done) {
    parts.push(el("div", { class: "form-actions" },
      el("button", { type: "button", class: "button ghost", "data-try-again": name, "data-focus": "again-" + name, disabled: Boolean(state.busy), onclick: () => tryTile(name) }, "Try again")));
  }
  return el("div", { class: "tile-panel", id: "tile-panel", "data-panel": name, role: "region", "aria-label": tile.name }, parts);
}

function words(value) {
  if (value === null || value === undefined) return "not measured";
  return JSON.stringify(value, scrub);
}

function checkRow(label, value) {
  return el("div", { class: "check-row" }, el("dt", {}, label), el("dd", { class: "mono" }, words(value)));
}

function pressRow(name) {
  const check = PRESSES[name];
  const done = report.presses[name];
  return el("div", { class: "check-row press-row" },
    el("button", { type: "button", class: "button", disabled: Boolean(state.busy), "data-press": name, "data-focus": "press-" + name, onclick: () => pressDetail(name) }, check.label()),
    done ? el("span", { class: "mono" }, words(done)) : null,
    done && check.asks && done.person_says === undefined
      ? [el("span", {}, check.asks),
        el("button", { type: "button", class: "button ghost", "data-said": name + "-yes", onclick: () => said(name, true) }, "Yes"),
        el("button", { type: "button", class: "button ghost", "data-said": name + "-no", onclick: () => said(name, false) }, "No")]
      : null);
}

// plainLinkRow is a link as a page writes one, which only the person can say
// anything about: it may open, be swallowed, or be refused.
function plainLinkRow() {
  const link = document.createElement("a");
  link.setAttribute("href", LINK_HTTPS);
  link.setAttribute("target", "_blank");
  link.setAttribute("rel", "noopener");
  link.textContent = "A plain link to example.com";
  link.addEventListener("click", () => {
    report.presses.plain_link = report.presses.plain_link || { pressed: true };
    render();
    shareSoon();
  });
  const done = report.presses.plain_link;
  return el("div", { class: "check-row press-row" }, link,
    done && done.person_says === undefined
      ? [el("span", {}, "Did a page open?"),
        el("button", { type: "button", class: "button ghost", "data-said": "plain_link-yes", onclick: () => said("plain_link", true) }, "Yes"),
        el("button", { type: "button", class: "button ghost", "data-said": "plain_link-no", onclick: () => said("plain_link", false) }, "No")]
      : done ? el("span", { class: "mono" }, words(done)) : null);
}

// copyReport copies the report, or selects it for the person where the clipboard
// is refused: after the page is drawn again, which would take a selection with it.
function copyReport(box) {
  const select = () => {
    state.copied = "Selected: press Ctrl+C.";
    render();
    const drawn = document.querySelector(".report-text");
    drawn.focus();
    drawn.select();
  };
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(box.value).then(() => {
      state.copied = "Copied.";
      render();
    }, select);
  } else {
    select();
  }
}

// reaches says how this page's report gets to the agent in this client, so the
// person knows whether they have to carry it there themselves.
function reaches() {
  if (report.tools_call && report.tools_call.reached_server) {
    return "The agent reads what this check found: ask it to look when you are done here, and you need not paste anything.";
  }
  if (capabilities().updateModelContext) {
    return "What this check found goes into this view's context for the agent, when you send your next message. If the agent says it cannot see it, open Technical details, copy the report and paste it into the conversation.";
  }
  if (report.initialize) {
    return "This app passes nothing from this page to the agent: open Technical details, copy the report and paste it into the conversation.";
  }
  return null;
}

// identity names the app and bb's release, so a picture of the check is enough to
// start on.
function identity() {
  const info = (report.initialize && report.initialize.host_info) || {};
  const app = [info.name, info.version].filter(Boolean).join(" ") || "An app that did not name itself";
  return scrub("", app + " · bb " + (SETTINGS.version || "of an unknown release") + " · page " + (SETTINGS.build || "unknown"));
}

function details() {
  const box = el("textarea", { class: "report-text", readonly: true, rows: 12, "aria-label": "The report" });
  box.value = reportText();
  const meant = effects();
  return el("section", { class: "details-section" },
    el("button", {
      type: "button", class: "text-link details-toggle", "data-details": "toggle", "data-focus": "details",
      "aria-expanded": state.details ? "true" : "false", "aria-controls": "check-details",
      onclick: () => { state.details = !state.details; render(); },
    }, icon(state.details ? "chevronDown" : "chevronRight"), "Technical details"),
    el("div", { id: "check-details", class: "check-details", hidden: !state.details },
      el("h2", {}, "What this means for bb's views"),
      meant.length > 0
        ? el("ul", { class: "effects" }, meant.map((effect) => el("li", {}, effect)))
        : el("p", { class: "faint" }, state.running ? "So far, nothing that limits a view." : "Nothing here limits a view."),
      el("h2", {}, "The report"),
      el("p", { class: "faint" }, "It holds no credential, pull request or person, and not Bitbucket's address, so it can be pasted into an issue."),
      box,
      el("div", { class: "form-actions" },
        el("button", { type: "button", class: "button", "data-copy": "report", "data-focus": "copy", onclick: () => copyReport(box) }, "Copy"),
        state.copied ? el("span", { class: "faint", role: "status" }, state.copied) : null),
      el("h2", {}, "Presses for a developer"),
      el("p", { class: "faint" }, "Each tries one more thing on your press. Where it asks what you saw, answer, since nothing else can see it."),
      Object.keys(PRESSES).map(pressRow),
      plainLinkRow(),
      el("h2", {}, "What was measured"),
      el("dl", { class: "checks" },
        checkRow("Host", report.initialize && report.initialize.host_info),
        checkRow("Host capabilities", report.initialize && report.initialize.host_capabilities),
        checkRow("Display modes", report.initialize && report.initialize.available_display_modes),
        checkRow("Container", report.initialize && report.initialize.container_dimensions),
        checkRow("Frame", report.frame),
        checkRow("bb", report.bb),
        checkRow("The tool result", report.tool_result),
        checkRow("Size of _meta", report.meta_size),
        checkRow("resources/read", report.resources_read),
        checkRow("tools/call", report.tools_call),
        checkRow("Which bb answered", report.instances),
        checkRow("Passed on undeclared", report.passed_undeclared),
        checkRow("data: image draws", report.data_image),
        checkRow("Network", report.network),
        checkRow("Policy", report.sandbox_csp),
        checkRow("Stopped by policy", report.policy_violations),
        checkRow("ui/update-model-context", report.model_context),
        checkRow("Size", report.size),
        checkRow("Display mode changes", report.display_mode_changes),
        checkRow("Declared only", report.declared_only)),
      el("h2", {}, "What this cannot find out"),
      el("ul", { class: "effects faint" }, report.not_capturable.map((item) => el("li", {}, item)))));
}

function render() {
  const app = document.getElementById("app");
  if (state.standalone) {
    app.replaceChildren(el("p", { class: "notice" }, "This page measures what a client that renders MCP Apps lets a view do. Ask for check_views in one."));
    return;
  }
  const focused = document.activeElement && document.activeElement.getAttribute ? document.activeElement.getAttribute("data-focus") : null;
  const states = settle();
  const reach = reaches();
  app.replaceChildren(...[el("div", { class: "check", "data-done": state.running ? null : "true" },
    state.ownFullscreen && state.fullscreen
      ? el("div", { class: "fullscreen-header" }, el("button", { type: "button", class: "button ghost back-button", "data-back": "chat", onclick: backToChat }, icon("arrowLeft"), "Back to the chat"))
      : null,
    el("h1", {}, "What this app lets bb's views do"),
    el("p", { class: "faint" }, "This check runs inside a view, so that the agent and you can tell which parts of bb's views work here. The agent reads what it finds. Links, full screen and Ask in chat are tried only when you press their tile, since an app acts on those only after a person's click."),
    el("p", { class: "headline", role: "status", "aria-live": "polite" }, report.headline),
    report.warnings.map((warning) => el("p", { class: "notice warning-notice" }, warning)),
    el("div", { class: "tiles" }, Object.keys(TILES).map((name) => tileButton(name, states[name]))),
    state.open ? panel(state.open, states[state.open]) : null,
    reach ? el("p", { class: "faint", "data-reaches": "agent" }, reach) : null,
    details(),
    el("p", { class: "identity faint mono" }, identity())), state.spacer].filter(Boolean));
  if (focused) {
    const again = app.querySelector('[data-focus="' + focused + '"]');
    if (again) again.focus();
  }
}

function applyTheme(context) {
  if (!context || typeof context !== "object") return;
  const root = document.documentElement;
  if (context.theme === "light" || context.theme === "dark") root.dataset.theme = context.theme;
  for (const [name, value] of Object.entries((context.styles && context.styles.variables) || {})) {
    if (name.startsWith("--") && typeof value === "string") root.style.setProperty(name, value);
  }
  if (typeof context.displayMode === "string") setMode(context.displayMode);
}

bridge.on("ui/notifications/tool-result", (result) => {
  noteResult(result);
  render();
  shareSoon();
  if (state.waitingForResult) state.waitingForResult();
});

// The host's own fullscreen button shows here, as a host says it changed. The
// latest are kept, and the rest counted.
bridge.on("ui/notifications/host-context-changed", (context) => {
  applyTheme(context);
  if (context && (context.displayMode || context.containerDimensions)) {
    report.display_mode_changes.push({ display_mode: context.displayMode || null, container_dimensions: context.containerDimensions || null });
    if (report.display_mode_changes.length > MAX_CHANGES) {
      report.display_mode_changes.shift();
      report.display_mode_changes_dropped++;
    }
    render();
    shareSoon();
  }
});

async function start() {
  render();
  try {
    const result = await bridge.connect(CHECK_TIMEOUT_MS);
    checkInitialize(result);
    applyTheme(result.hostContext);
    watchSize();
  } catch {
    state.standalone = true;
    render();
    return;
  }
  render();
  // Give the result a moment: the checks that follow do not depend on it, and a
  // host may never pass it on.
  if (!report.tool_result.arrived) {
    await Promise.race([new Promise((resolve) => { state.waitingForResult = resolve; }), wait(WAIT_FOR_RESULT_MS)]);
  }
  state.waited = true;
  await runChecks();
}

start();
