// The browser client: queues what someone does and posts it in small batches.
//
//   const footfall = init({ host: "https://stats.example.com", site: "my-shop" });
//   footfall.capture("cart_add");
//
// It sends the page's path without its query and, on a visit's first page view,
// the referring site's host and the link's utm_source and utm_campaign. It sets no cookie; a random code in sessionStorage
// holds one tab's visit together and is gone when the tab closes.

export type Value = string | number | boolean;
export type Events = Record<string, object>;

export interface Options {
  /** Where the Footfall server is, e.g. "https://stats.example.com". */
  host: string;
  /** The site's key in footfall.json. */
  site: string;
  /** Record page views, also when a single-page app changes the address. Default true. */
  pageviews?: boolean;
  /** Record clicks on elements with a data-track attribute. Default true. */
  clicks?: boolean;
  /** For a landing page: also record every link and button clicked, by its text, and how far people scroll. */
  lite?: boolean;
  /** The path to record for an address. Default: its pathname. */
  path?: (location: Location) => string;
  /** Say in the console what the server kept, and why not. */
  debug?: boolean;
}

type Args<P> = {} extends P ? [props?: P] : [props: P];

export interface Tracker<E extends Events = Record<string, Record<string, Value>>> {
  /** Record that something happened. */
  capture<K extends keyof E & string>(name: K, ...props: Args<E[K]>): void;
  /** Record a page view now; only needed with pageviews: false. */
  pageview(): void;
  /** Say who is signed in. The signature is made on your server (see README). */
  identify(user: string, signature: string): void;
  /** Call on sign-out, so the next person in this tab isn't joined to the last one. */
  reset(): void;
  /** Stop recording in this browser, until optIn. Remembered. */
  optOut(): void;
  optIn(): void;
  /** Send what is waiting now. */
  flush(): void;
  /** This visit's code, for events your server sends about the same visit. */
  session(): string;
}

interface Queued {
  name: string;
  path: string;
  props: object;
  at: number;
  first?: boolean;
  ref?: string;
  utmSource?: string;
  utmCampaign?: string;
}

const BATCH = 50;
const OUT = "footfall.off";

function newId(): string {
  const b = new Uint8Array(15);
  crypto.getRandomValues(b);
  return btoa(String.fromCharCode(...b)).replace(/\+/g, "-").replace(/\//g, "_"); // 20 characters
}

// Storage can be blocked; recording must work, or at least not break, without it.
function stored(kind: "sessionStorage" | "localStorage", key: string, set?: string | null): string | null {
  try {
    const s = window[kind];
    if (set === null) s.removeItem(key);
    else if (set !== undefined) s.setItem(key, set);
    return s.getItem(key);
  } catch {
    return null;
  }
}

export function init<E extends Events = Record<string, Record<string, Value>>>(o: Options): Tracker<E> {
  const nothing = () => {};
  // On a server, or inside someone else's page, nothing is recorded.
  if (typeof window === "undefined" || window.top !== window) {
    return { capture: nothing, pageview: nothing, identify: nothing, reset: nothing, optOut: nothing, optIn: nothing, flush: nothing, session: () => "" };
  }

  const url = o.host.replace(/\/+$/, "") + "/e";
  const visitKey = `footfall.visit.${o.site}`, seenKey = `footfall.seen.${o.site}`;
  let memory = "", memorySeen = false;
  let queue: Queued[] = [];
  let timer: number | undefined;
  let user = "", signature = "";
  let off = stored("localStorage", OUT) === "1";
  let lastPath: string | undefined;

  const where = () => (o.path ? o.path(window.location) : window.location.pathname);

  const session = () => {
    const v = stored("sessionStorage", visitKey);
    if (v) return v;
    memory ||= newId();
    stored("sessionStorage", visitKey, memory);
    return memory;
  };

  const post = (events: Queued[]) => {
    const now = Date.now();
    const body = JSON.stringify({
      site: o.site,
      session: session(),
      ...(user && { user, sig: signature }),
      ...(o.debug && { debug: true }),
      events: events.map(({ at, ...e }) => ({ ...e, ago: now - at })),
    });
    // text/plain keeps this a simple request, with no preflight before each batch.
    fetch(url, { method: "POST", keepalive: true, credentials: "omit", headers: { "Content-Type": "text/plain" }, body })
      .then((r) => (o.debug ? r.json().then((d) => console.info("[footfall]", events.map((e) => e.name), d)) : undefined))
      .catch((e) => o.debug && console.warn("[footfall] not sent", e));
  };

  const flush = () => {
    window.clearTimeout(timer);
    timer = undefined;
    while (queue.length) post(queue.splice(0, BATCH));
  };

  const add = (name: string, props: object, extra?: Partial<Queued>) => {
    if (off) return;
    try {
      queue.push({ name, path: where(), props, at: Date.now(), ...extra });
      if (queue.length >= 20) flush();
      else timer ??= window.setTimeout(flush, 4000);
    } catch (e) {
      if (o.debug) console.warn("[footfall]", e); // recording must never break the page
    }
  };

  const pageview = () => {
    if (off) return;
    lastPath = where();
    const first = !memorySeen && !stored("sessionStorage", seenKey);
    memorySeen = true;
    stored("sessionStorage", seenKey, "1");
    let ref = "";
    try {
      if (first && document.referrer) ref = new URL(document.referrer).hostname;
    } catch {
      /* an address we can't read */
    }
    const q = new URLSearchParams(window.location.search);
    add("pageview", {}, first ? { first, ref, utmSource: q.get("utm_source") ?? undefined, utmCampaign: q.get("utm_campaign") ?? undefined } : undefined);
  };

  const reset = () => {
    flush();
    user = signature = memory = "";
    stored("sessionStorage", visitKey, null);
  };

  const tracker: Tracker<E> = {
    capture: (name, ...props) => add(name, props[0] ?? {}),
    pageview,
    identify(id, sig) {
      if (user === id && signature === sig) return;
      if (user && user !== id) reset();
      user = id;
      signature = sig;
      // Even with nothing waiting: it ties what this visit already sent to them.
      if (off) return;
      if (queue.length) flush();
      else post([]);
    },
    reset,
    optOut() {
      off = true;
      queue = [];
      stored("localStorage", OUT, "1");
    },
    optIn() {
      off = false;
      stored("localStorage", OUT, null);
    },
    flush,
    session,
  };

  if (o.pageviews !== false) {
    const moved = () => where() !== lastPath && pageview();
    for (const m of ["pushState", "replaceState"] as const) {
      const was = history[m];
      history[m] = function (this: History, ...a: Parameters<History["pushState"]>) {
        was.apply(this, a);
        moved();
      };
    }
    window.addEventListener("popstate", moved);
    pageview();
  }

  if (o.clicks !== false) {
    // <button data-track="plan_pick" data-track-plan="pro">
    document.addEventListener(
      "click",
      (e) => {
        if (!(e.target instanceof Element)) return;
        const el = e.target.closest("[data-track]");
        if (!el) {
          const plain = o.lite && e.target.closest("a, button");
          const on = plain && (plain.getAttribute("aria-label") || plain.textContent || "").replace(/\s+/g, " ").trim().slice(0, 60);
          if (on) add("click", { on });
          return;
        }
        const props: Record<string, Value> = {};
        for (const a of Array.from(el.attributes)) if (a.name.startsWith("data-track-")) props[a.name.slice(11).replace(/-/g, "_")] = a.value;
        add(el.getAttribute("data-track")!, props);
      },
      true,
    );
  }

  if (o.lite) {
    // Each quarter of the page, once, when its end has been on screen.
    let next = 25;
    const look = () => {
      const seen = (100 * (window.scrollY + window.innerHeight + 2)) / document.documentElement.scrollHeight;
      for (; next <= 100 && seen >= next; next += 25) add("scroll", { depth: next });
      if (next > 100) window.removeEventListener("scroll", look);
    };
    window.addEventListener("scroll", look, { passive: true });
    if (document.readyState === "complete") look();
    else window.addEventListener("load", look);
  }

  // Leaving or hiding the page sends what's waiting.
  document.addEventListener("visibilitychange", () => document.visibilityState === "hidden" && flush());
  window.addEventListener("pagehide", flush);
  return tracker;
}
