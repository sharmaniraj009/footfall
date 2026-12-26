// The script-tag version:
//
//   <script defer src="https://stats.example.com/t.js" data-site="my-shop"></script>
//
// It puts the tracker on window.footfall. To call it before it has loaded:
//
//   window.footfall = window.footfall || [];
//   footfall.push(["capture", "cart_add"]);
import { init, Tracker } from "./footfall";

type Call = [keyof Tracker, ...unknown[]];

const el = document.currentScript as HTMLScriptElement | null;
const site = el?.dataset.site;
if (!el || !site) {
  console.warn('[footfall] add data-site="your-site" to the script tag');
} else {
  const w = window as unknown as { footfall?: Call[] | Tracker };
  const waiting = Array.isArray(w.footfall) ? w.footfall : [];
  const t = init({
    site,
    host: el.dataset.host || new URL(el.src).origin,
    pageviews: el.dataset.pageviews !== "false",
    clicks: el.dataset.clicks !== "false",
    lite: el.dataset.lite !== undefined,
    debug: el.dataset.debug !== undefined,
  });
  const call = ([method, ...args]: Call) => (t[method] as (...a: unknown[]) => unknown)?.(...args);
  w.footfall = Object.assign(t, { push: call });
  waiting.forEach(call);
}
