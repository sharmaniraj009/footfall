import { CSSProperties, KeyboardEvent, PointerEvent, ReactNode, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { EventPaths, FunnelStep, RetentionCohort } from "./api";

// The dashboard's charts, plain SVG and HTML. Colours are the chart palette in
// styles.css (.viz): identity colours in a fixed order for lines, one blue for
// magnitude. Text always uses the page's own inks; every chart has a hover
// readout and the same numbers in a table next to it.

export const SERIES = ["var(--series-1)", "var(--series-2)", "var(--series-3)", "var(--series-4)"];
// One hue, light to dark, for "how much" (retention cells).
const RAMP = ["#cce3fd", "#b6d5f8", "#9dc8f7", "#84b9f3", "#6aabf1", "#519ced", "#338ced", "#257de0", "#2370cd", "#1b64be", "#1757ac", "#0f4a96", "#0e3d7e"];

export const num = (v: number) => v.toLocaleString();
const compact = (v: number) => (v >= 10000 ? `${+(v / 1000).toFixed(v >= 100000 ? 0 : 1)}K` : num(v));
export const pct = (a: number, b: number) => (b > 0 ? `${Math.round((100 * a) / b)}%` : "–");
const shortDay = (d: string) => new Date(d + "T00:00:00Z").toLocaleDateString(undefined, { month: "short", day: "numeric", timeZone: "UTC" });

export function duration(seconds: number): string {
  const s = Math.round(seconds);
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ${Math.round((s % 3600) / 60)}m`;
  return `${Math.floor(s / 86400)}d ${Math.round((s % 86400) / 3600)}h`;
}

function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [w, setW] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    setW(el.clientWidth);
    const ro = new ResizeObserver(() => setW(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, w] as const;
}

// A round number at or above v, for the top of an axis.
function niceMax(v: number): number {
  if (v <= 4) return 4;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 4, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

/* ---------------- hover readout ---------------- */

interface Tip {
  x: number;
  y: number;
  body: ReactNode;
}

function TipBox({ tip, width }: { tip: Tip | null; width: number }) {
  if (!tip) return null;
  const side: CSSProperties = tip.x > width / 2 ? { right: width - tip.x + 12 } : { left: tip.x + 12 };
  return (
    <div className="viz-tip" style={{ top: Math.max(tip.y, 0), ...side }} role="status">
      {tip.body}
    </div>
  );
}

export function TipRows({ title, rows }: { title: string; rows: { key?: string; label: string; value: string }[] }) {
  return (
    <>
      <div className="viz-tip-title">{title}</div>
      {rows.map((r) => (
        <div className="viz-tip-row" key={r.label}>
          {r.key && <span className="viz-key" style={{ background: r.key }} />}
          <strong>{r.value}</strong>
          <span>{r.label}</span>
        </div>
      ))}
    </>
  );
}

/* ---------------- chart or table ---------------- */

export function Card({ title, controls, table, children, note }: { title: string; controls?: ReactNode; table?: ReactNode; children: ReactNode; note?: ReactNode }) {
  const [asTable, setAsTable] = useState(false);
  return (
    <section className="field viz-card" style={{ gap: 16 }}>
      <div className="mhead">
        <span className="flabel">{title}</span>
        {table && (
          <button className="textbtn dim" style={{ padding: 0 }} aria-pressed={asTable} onClick={() => setAsTable((v) => !v)}>
            {asTable ? "Show chart" : "Show table"}
          </button>
        )}
      </div>
      {controls}
      {asTable && table ? table : children}
      {note && (
        <p className="hint" style={{ margin: 0 }}>
          {note}
        </p>
      )}
    </section>
  );
}

export function Legend({ items }: { items: { label: string; color: string; onRemove?: () => void }[] }) {
  return (
    <div className="viz-legend">
      {items.map((s) => (
        <span key={s.label} className="viz-legend-item">
          <span className="viz-key" style={{ background: s.color }} />
          {s.label}
          {s.onRemove && (
            <button className="viz-x" aria-label={`Remove ${s.label}`} onClick={s.onRemove}>
              ×
            </button>
          )}
        </span>
      ))}
    </div>
  );
}

/* ---------------- lines over time ---------------- */

export interface Line {
  label: string;
  color: string;
  values: number[];
}

export function LineChart({ days, lines, height = 240 }: { days: string[]; lines: Line[]; height?: number }) {
  const [ref, W] = useWidth<HTMLDivElement>();
  const [at, setAt] = useState<number | null>(null);
  const m = { top: 12, right: 16, bottom: 26, left: 40 };
  const iw = Math.max(W - m.left - m.right, 10), ih = height - m.top - m.bottom;
  const top = niceMax(Math.max(0, ...lines.flatMap((l) => l.values)));
  const x = (i: number) => m.left + (days.length > 1 ? (i / (days.length - 1)) * iw : iw / 2);
  const y = (v: number) => m.top + ih - (v / top) * ih;
  const ticks = [0, top / 2, top];
  // A few dates along the bottom: as many as fit without touching.
  const every = Math.max(1, Math.ceil(days.length / Math.max(2, Math.floor(iw / 90))));
  const xt = days.map((_, i) => i).filter((i) => i % every === 0 && days.length - 1 - i >= every);
  if (days.length > 1) xt.push(days.length - 1);

  const move = (e: PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const i = Math.round(((e.clientX - r.left - m.left) / iw) * (days.length - 1));
    setAt(Math.min(days.length - 1, Math.max(0, i)));
  };
  const key = (e: KeyboardEvent<SVGSVGElement>) => {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    e.preventDefault();
    setAt((a) => Math.min(days.length - 1, Math.max(0, (a ?? days.length - 1) + (e.key === "ArrowLeft" ? -1 : 1))));
  };
  const total = (l: Line) => l.values.reduce((a, b) => a + b, 0);

  return (
    <div className="viz" ref={ref}>
      {W > 0 && (
        <svg
          width={W}
          height={height}
          role="img"
          tabIndex={0}
          aria-label={`${lines.map((l) => `${l.label}: ${num(total(l))}`).join(", ")} over ${days.length} days. Use the arrow keys to read each day.`}
          onPointerMove={move}
          onPointerLeave={() => setAt(null)}
          onKeyDown={key}
          onBlur={() => setAt(null)}
        >
          {ticks.map((t) => (
            <g key={t}>
              <line x1={m.left} x2={W - m.right} y1={y(t)} y2={y(t)} className="viz-grid" />
              <text x={m.left - 8} y={y(t)} dy="0.32em" textAnchor="end" className="viz-axis">
                {compact(t)}
              </text>
            </g>
          ))}
          {xt.map((i) => (
            <text key={i} x={x(i)} y={height - 6} textAnchor={i === 0 ? "start" : i === days.length - 1 ? "end" : "middle"} className="viz-axis">
              {shortDay(days[i])}
            </text>
          ))}
          {lines.length === 1 && days.length > 1 && (
            <path d={`M${x(0)},${y(0)} ${lines[0].values.map((v, i) => `L${x(i)},${y(v)}`).join(" ")} L${x(days.length - 1)},${y(0)} Z`} fill={lines[0].color} opacity={0.1} />
          )}
          {lines.map((l) => (
            <path key={l.label} d={l.values.map((v, i) => `${i ? "L" : "M"}${x(i)},${y(v)}`).join(" ")} fill="none" stroke={l.color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
          ))}
          {at !== null && <line x1={x(at)} x2={x(at)} y1={m.top} y2={m.top + ih} className="viz-cross" />}
          {lines.map((l) => {
            const i = at ?? days.length - 1; // the end dot when nothing is hovered
            return <circle key={l.label} cx={x(i)} cy={y(l.values[i] ?? 0)} r={4} fill={l.color} stroke="var(--bg)" strokeWidth={2} />;
          })}
        </svg>
      )}
      <TipBox
        width={W}
        tip={at === null ? null : { x: x(at), y: m.top, body: <TipRows title={shortDay(days[at])} rows={lines.map((l) => ({ key: l.color, label: l.label, value: num(l.values[at] ?? 0) }))} /> }}
      />
    </div>
  );
}

export function LineTable({ days, lines }: { days: string[]; lines: Line[] }) {
  return (
    <div className="mtable-wrap" style={{ maxHeight: 320, overflowY: "auto" }}>
      <table className="mtable">
        <thead>
          <tr>
            <th scope="col">day</th>
            {lines.map((l) => (
              <th key={l.label} scope="col">
                {l.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {[...days.keys()].reverse().map((i) => (
            <tr key={days[i]}>
              <td>{shortDay(days[i])}</td>
              {lines.map((l) => (
                <td key={l.label}>{num(l.values[i] ?? 0)}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/* ---------------- headline numbers ---------------- */

export function StatTile({ label, value, previous, spark, period }: { label: string; value: number; previous: number; spark: number[]; period: string }) {
  const change = previous > 0 ? Math.round((100 * (value - previous)) / previous) : null;
  const max = Math.max(1, ...spark);
  const W = 96, H = 24;
  const px = (i: number) => (spark.length > 1 ? (i / (spark.length - 1)) * (W - 8) + 4 : W / 2);
  const py = (v: number) => H - 4 - (v / max) * (H - 8);
  return (
    <div className="stat">
      <span className="n">{num(value)}</span>
      <span className="flabel">{label}</span>
      {spark.length > 1 && (
        <svg width={W} height={H} aria-hidden>
          <path d={spark.map((v, i) => `${i ? "L" : "M"}${px(i)},${py(v)}`).join(" ")} fill="none" stroke="var(--faint)" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
          <circle cx={px(spark.length - 1)} cy={py(spark[spark.length - 1])} r={3} fill="var(--series-1)" />
        </svg>
      )}
      <span className="viz-delta">
        {change === null ? (
          <span className="muted">no earlier figure to compare</span>
        ) : (
          <>
            <span className={change > 0 ? "up" : change < 0 ? "down" : ""}>
              {change > 0 ? "▲ up" : change < 0 ? "▼ down" : "no change"}
              {change !== 0 && ` ${Math.abs(change)}%`}
            </span>
            <span className="muted"> vs the {period} before</span>
          </>
        )}
      </span>
    </div>
  );
}

/* ---------------- funnel ---------------- */

export function FunnelChart({ steps, labels }: { steps: FunnelStep[]; labels: string[] }) {
  const [ref, W] = useWidth<HTMLDivElement>();
  const [tip, setTip] = useState<Tip | null>(null);
  const first = steps[0]?.count ?? 0;
  const show = (i: number, el: HTMLElement) => {
    const s = steps[i], prev = i > 0 ? steps[i - 1].count : null;
    const rows = [
      { label: "reached this step", value: num(s.count) },
      { label: "of everyone who started", value: pct(s.count, first) },
    ];
    if (prev !== null) {
      rows.push({ label: "continued from the step before", value: pct(s.count, prev) });
      rows.push({ label: "left before this step", value: num(prev - s.count) });
      if (s.medianSeconds != null) rows.push({ label: "typical time from the step before", value: duration(s.medianSeconds) });
    }
    const box = el.getBoundingClientRect(), host = ref.current!.getBoundingClientRect();
    setTip({ x: Math.min(box.left - host.left + 140, W - 20), y: box.bottom - host.top + 6, body: <TipRows title={`${i + 1}. ${labels[i]}`} rows={rows} /> });
  };
  return (
    <div className="viz" ref={ref}>
      <ol className="fchart">
        {steps.map((s, i) => {
          const prev = i > 0 ? steps[i - 1].count : s.count;
          const w = first > 0 ? (100 * s.count) / first : 0, lost = first > 0 ? (100 * (prev - s.count)) / first : 0;
          return (
            <li key={i}>
              {i > 0 && (
                <div className="fchart-between">
                  <span aria-hidden>↓</span> {prev > 0 ? `${pct(s.count, prev)} continued` : "nobody to continue"}
                  {s.medianSeconds != null && <span className="muted"> · typically after {duration(s.medianSeconds)}</span>}
                </div>
              )}
              <div className="fchart-label">
                <span className="muted">{i + 1}</span> {labels[i]}
              </div>
              <div className="fchart-row" tabIndex={0} onPointerEnter={(e) => show(i, e.currentTarget)} onPointerLeave={() => setTip(null)} onFocus={(e) => show(i, e.currentTarget)} onBlur={() => setTip(null)}>
                <div className="fchart-track">
                  {w > 0 && <span className="fchart-kept" style={{ width: `${w}%` }} />}
                  {lost > 0 && <span className="fchart-lost" style={{ width: `calc(${lost}% - 2px)` }} />}
                </div>
                <span className="fchart-value">
                  <strong>{num(s.count)}</strong> <span className="muted">{pct(s.count, first)}</span>
                </span>
              </div>
            </li>
          );
        })}
      </ol>
      <Legend
        items={[
          { label: "reached the step", color: "var(--series-1)" },
          { label: "left since the step before", color: "var(--series-wash)" },
        ]}
      />
      <TipBox tip={tip} width={W} />
    </div>
  );
}

/* ---------------- what comes before and after ---------------- */

interface Node {
  label: string;
  count: number;
  y: number;
  h: number;
}

// Keep the biggest few and fold the rest into "other".
function topNodes(rows: { step: string; count: number }[], name: (s: string) => string, edge: string, keep: number) {
  const sorted = [...rows].sort((a, b) => b.count - a.count);
  const out = sorted.slice(0, keep).map((r) => ({ label: r.step ? name(r.step) : edge, count: r.count }));
  const rest = sorted.slice(keep).reduce((a, r) => a + r.count, 0);
  if (rest > 0) out.push({ label: `${sorted.length - keep} others`, count: rest });
  return out;
}

export function FlowChart({ paths, center, name }: { paths: EventPaths; center: string; name: (s: string) => string }) {
  const [ref, W] = useWidth<HTMLDivElement>();
  const [tip, setTip] = useState<Tip | null>(null);
  const [hot, setHot] = useState<string | null>(null);
  const narrow = W < 560;
  const keep = narrow ? 4 : 6;
  const before = useMemo(() => topNodes(paths.before, name, "start of visit", keep), [paths, name, keep]);
  const after = useMemo(() => topNodes(paths.after, name, "end of visit", keep), [paths, name, keep]);
  const rows = Math.max(before.length, after.length, 1);
  const gap = 14, node = 10, top = 24;
  const H = Math.max(220, rows * 48) + top;
  const labelW = narrow ? 104 : 190;
  const total = Math.max(paths.total, 1);
  // Every node gets room for its two lines of text, however small its count,
  // so the scale is what's left after the small ones have taken theirs.
  const slot = 30, avail = H - top - 8;
  const fit = (list: { count: number }[]) => {
    let sc = avail / total;
    for (let pass = 0; pass < 4; pass++) {
      const small = list.filter((n) => n.count * sc < slot);
      const big = list.reduce((a, n) => a + (n.count * sc < slot ? 0 : n.count), 0);
      if (big === 0) break;
      sc = Math.max((avail - gap * (list.length - 1) - slot * small.length) / big, 0.01);
    }
    return sc;
  };
  const scale = Math.min(fit(before), fit(after), avail / total);
  const place = (list: { label: string; count: number }[]): Node[] => {
    const used = list.reduce((a, n) => a + Math.max(n.count * scale, slot), 0) + gap * (list.length - 1);
    let y = top + Math.max((H - top - used) / 2, 0);
    return list.map((n) => {
      const h = Math.max(n.count * scale, 2), room = Math.max(h, slot);
      const out = { ...n, y: y + (room - h) / 2, h };
      y += room + gap;
      return out;
    });
  };
  const L = place(before), R = place(after);
  const cH = total * scale, cY = top + (H - top - cH) / 2;
  const xL = labelW, xC = W / 2 - node / 2, xR = W - labelW - node;
  const cut = (s: string) => {
    const max = Math.floor((labelW - 12) / 7);
    return s.length > max ? s.slice(0, max - 1) + "…" : s;
  };
  // A band from one node to the middle node, as thick as its count.
  const band = (x0: number, y0: number, x1: number, y1: number, h: number) => {
    const mid = (x0 + x1) / 2;
    return `M${x0},${y0} C${mid},${y0} ${mid},${y1} ${x1},${y1} L${x1},${y1 + h} C${mid},${y1 + h} ${mid},${y0 + h} ${x0},${y0 + h} Z`;
  };
  const side = (nodes: Node[], which: "before" | "after") => {
    let off = cY;
    return nodes.map((n) => {
      const id = which + n.label, h = n.count * scale, y1 = off;
      off += h;
      const d = which === "before" ? band(xL + node, n.y, xC, y1, h) : band(xC + node, y1, xR, n.y, h);
      const nx = which === "before" ? xL : xR;
      const enter = () => {
        setHot(id);
        setTip({
          x: which === "before" ? xL + node : xR,
          y: n.y,
          body: <TipRows title={n.label} rows={[{ label: which === "before" ? `times just before ${center}` : `times just after ${center}`, value: num(n.count) }, { label: "of the time", value: pct(n.count, paths.total) }]} />,
        });
      };
      const leave = () => {
        setHot(null);
        setTip(null);
      };
      return (
        <g key={id} tabIndex={0} onPointerEnter={enter} onPointerLeave={leave} onFocus={enter} onBlur={leave} className="viz-flow">
          <path d={d} fill="var(--series-1)" opacity={hot === null ? 0.18 : hot === id ? 0.4 : 0.08} />
          <rect x={nx} y={n.y} width={node} height={n.h} rx={2} fill="var(--series-1)" />
          <text x={which === "before" ? nx - 8 : nx + node + 8} y={n.y + n.h / 2} dy="-0.2em" textAnchor={which === "before" ? "end" : "start"} className="viz-label">
            {cut(n.label)}
          </text>
          <text x={which === "before" ? nx - 8 : nx + node + 8} y={n.y + n.h / 2} dy="1em" textAnchor={which === "before" ? "end" : "start"} className="viz-axis">
            {num(n.count)} · {pct(n.count, paths.total)}
          </text>
          {/* a hit area bigger than the thin node */}
          <rect x={which === "before" ? 0 : nx} y={n.y - gap / 2} width={labelW + node} height={n.h + gap} fill="transparent" />
        </g>
      );
    });
  };
  return (
    <div className="viz" ref={ref}>
      {W > 0 && (
        <svg width={W} height={H} role="img" aria-label={`What happened just before and just after ${center}, ${num(paths.total)} times`}>
          <text x={narrow ? 0 : xL + node} y={12} textAnchor={narrow ? "start" : "end"} className="viz-axis">
            {narrow ? "BEFORE" : "JUST BEFORE"}
          </text>
          <text x={W / 2} y={12} textAnchor="middle" className="viz-axis">
            {narrow ? `${num(paths.total)} TIMES` : `${cut(center).toUpperCase()} · ${num(paths.total)}`}
          </text>
          <text x={narrow ? W : xR} y={12} textAnchor={narrow ? "end" : "start"} className="viz-axis">
            {narrow ? "AFTER" : "JUST AFTER"}
          </text>
          {side(L, "before")}
          {side(R, "after")}
          <rect x={xC} y={cY} width={node} height={cH} rx={2} fill="var(--series-1)" />
        </svg>
      )}
      <TipBox tip={tip} width={W} />
    </div>
  );
}

/* ---------------- retention ---------------- */

export function RetentionGrid({ cohorts }: { cohorts: RetentionCohort[] }) {
  const [ref, W] = useWidth<HTMLDivElement>();
  const [tip, setTip] = useState<Tip | null>(null);
  const weeks = Math.max(0, ...cohorts.map((c) => c.active.length));
  const show = (c: RetentionCohort, n: number, el: HTMLElement) => {
    const box = el.getBoundingClientRect(), host = ref.current!.getBoundingClientRect();
    setTip({
      x: box.left - host.left + box.width / 2,
      y: box.bottom - host.top + 6,
      body: (
        <TipRows
          title={`Joined the week of ${shortDay(c.week)} · ${n === 0 ? "that week" : `${n} ${n === 1 ? "week" : "weeks"} later`}`}
          rows={[
            { label: `of ${num(c.size)} people were active`, value: num(c.active[n]) },
            { label: "of the cohort", value: pct(c.active[n], c.size) },
          ]}
        />
      ),
    });
  };
  return (
    <div className="viz" ref={ref}>
      <div className="mtable-wrap">
        <table className="heat">
          <thead>
            <tr>
              <th scope="col">joined</th>
              <th scope="col">people</th>
              {Array.from({ length: weeks }, (_, n) => (
                <th key={n} scope="col">
                  {n === 0 ? "week 0" : `+${n}`}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {[...cohorts].reverse().map((c) => (
              <tr key={c.week}>
                <th scope="row">{shortDay(c.week)}</th>
                <td className="heat-size">{num(c.size)}</td>
                {Array.from({ length: weeks }, (_, n) => {
                  if (n >= c.active.length) return <td key={n} />;
                  const share = c.size > 0 ? c.active[n] / c.size : 0;
                  const step = Math.min(RAMP.length - 1, Math.floor(share * RAMP.length));
                  const current = n === c.active.length - 1; // this week isn't over yet
                  return (
                    <td key={n}>
                      <span
                        className="heat-cell"
                        tabIndex={0}
                        style={share > 0 ? { background: RAMP[step], color: step >= 6 ? "#fff" : "#111" } : undefined}
                        onPointerEnter={(e) => show(c, n, e.currentTarget)}
                        onPointerLeave={() => setTip(null)}
                        onFocus={(e) => show(c, n, e.currentTarget)}
                        onBlur={() => setTip(null)}
                      >
                        {pct(c.active[n], c.size)}
                        {current && "*"}
                      </span>
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="heat-scale" aria-hidden>
        <span>0%</span>
        <span className="heat-ramp" style={{ background: `linear-gradient(to right, ${RAMP.join(",")})` }} />
        <span>100%</span>
      </div>
      <TipBox tip={tip} width={W} />
    </div>
  );
}

/* ---------------- ranked bars ---------------- */

export function BarList({ rows, unit }: { rows: { label: string; value: number; detail: { label: string; value: string }[] }[]; unit: string }) {
  const [ref, W] = useWidth<HTMLDivElement>();
  const [tip, setTip] = useState<Tip | null>(null);
  const max = Math.max(1, ...rows.map((r) => r.value));
  const show = (i: number, el: HTMLElement) => {
    const box = el.getBoundingClientRect(), host = ref.current!.getBoundingClientRect();
    setTip({ x: Math.min(W / 2, 260), y: box.bottom - host.top + 4, body: <TipRows title={rows[i].label} rows={[{ label: unit, value: num(rows[i].value) }, ...rows[i].detail]} /> });
  };
  return (
    <div className="viz" ref={ref}>
      <ul className="bars">
        {rows.map((r, i) => (
          <li key={r.label} tabIndex={0} onPointerEnter={(e) => show(i, e.currentTarget)} onPointerLeave={() => setTip(null)} onFocus={(e) => show(i, e.currentTarget)} onBlur={() => setTip(null)}>
            <span className="bars-label">{r.label}</span>
            <span className="bars-track">
              <span className="bars-bar" style={{ width: `${(100 * r.value) / max}%` }} />
              <span className="bars-value">{num(r.value)}</span>
            </span>
          </li>
        ))}
      </ul>
      <TipBox tip={tip} width={W} />
    </div>
  );
}

// Fades its content while new numbers load, instead of jumping to "Loading".
export function Refreshing({ busy, children }: { busy: boolean; children: ReactNode }) {
  return <div style={{ opacity: busy ? 0.45 : 1, transition: "opacity 0.2s" }}>{children}</div>;
}

// Keeps the last loaded value on screen while the next one is fetched.
export function useKept<T>(load: () => Promise<T>, deps: unknown[], onError: (e: Error) => void): [T | null, boolean] {
  const [data, setData] = useState<T | null>(null);
  const [busy, setBusy] = useState(true);
  useEffect(() => {
    let live = true;
    setBusy(true);
    load()
      .then((d) => {
        if (!live) return;
        setData(d);
        setBusy(false);
      })
      .catch((e) => live && onError(e));
    return () => {
      live = false;
    };
  }, deps); // eslint-disable-line react-hooks/exhaustive-deps
  return [data, busy];
}
