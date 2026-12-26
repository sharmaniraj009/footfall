import { useEffect, useMemo, useState } from "react";
import { api, EventPerson, EventRow, EventsOverview, EventTotals, EventVisit, Site } from "./api";
import { useToast } from "./toast";
import { BarList, Card, duration, FlowChart, FunnelChart, Legend, LineChart, LineTable, num as n, pct, Refreshing, RetentionGrid, SERIES, StatTile, useKept } from "./charts";

// What people do in the app, in order: funnels, what comes before and after an
// event, and one person's or one visit's timeline, for one site.

const words = (s: string) => s.replace(/_/g, " ");
// "pageview@/login" or "pageview /login" → "page view /login"
const stepLabel = (s: string) => {
  const cut = s.search(/[@ ]/);
  const name = cut < 0 ? s : s.slice(0, cut), path = cut < 0 ? "" : s.slice(cut + 1);
  return name === "pageview" ? `page view${path ? ` ${path}` : ""}` : words(name);
};
const when = (iso: string) => new Date(iso).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
const clock = (iso: string) => new Date(iso).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit" });

type Measure = keyof EventTotals;
const MEASURES: [Measure, string][] = [
  ["events", "Times"],
  ["people", "People"],
  ["visits", "Visits"],
];

export function lastDays(count: number): string[] {
  const out: string[] = [];
  const d = new Date();
  d.setUTCHours(0, 0, 0, 0);
  d.setUTCDate(d.getUTCDate() - (count - 1));
  for (let i = 0; i < count; i++, d.setUTCDate(d.getUTCDate() + 1)) out.push(d.toISOString().slice(0, 10));
  return out;
}

function StepSelect({ value, options, onChange, label, placeholder }: { value: string; options: string[]; onChange: (v: string) => void; label: string; placeholder?: string }) {
  return (
    <select className="input" aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      {placeholder && <option value="">{placeholder}</option>}
      {options.map((o) => (
        <option key={o} value={o}>
          {stepLabel(o)}
        </option>
      ))}
    </select>
  );
}

function MeasurePicker({ value, onChange }: { value: Measure; onChange: (m: Measure) => void }) {
  return (
    <div className="seg" role="group" aria-label="Count">
      {MEASURES.map(([k, label]) => (
        <button key={k} aria-pressed={value === k} onClick={() => onChange(k)}>
          {label}
        </button>
      ))}
    </div>
  );
}

// Visits and signed-in people, one line each.
function Activity({ o, days }: { o: EventsOverview; days: string[] }) {
  const by = new Map(o.summary.daily.map((d) => [d.day, d]));
  const lines = [
    { label: "Visits", color: SERIES[0], values: days.map((d) => by.get(d)?.visits ?? 0) },
    { label: "Signed-in people", color: SERIES[1], values: days.map((d) => by.get(d)?.people ?? 0) },
  ];
  return (
    <Card title="Visits and signed-in people, per day" table={<LineTable days={days} lines={lines} />}>
      <Legend items={lines} />
      <LineChart days={days} lines={lines} />
    </Card>
  );
}

// Up to four events over time. An event keeps its colour while it stays on the chart.
function Trends({ o, days }: { o: EventsOverview; days: string[] }) {
  const [measure, setMeasure] = useState<Measure>("events");
  const [picked, setPicked] = useState<{ name: string; slot: number }[] | null>(null);
  // Start with the three most frequent actions that aren't page views.
  const shown = picked ?? o.summary.names.filter((x) => x.name !== "pageview").slice(0, 3).map((x, slot) => ({ name: x.name, slot }));
  const lines = shown.map((p) => {
    const by = new Map(o.summary.series.filter((s) => s.name === p.name).map((s) => [s.day, s[measure]]));
    return { label: words(p.name), color: SERIES[p.slot], values: days.map((d) => by.get(d) ?? 0), name: p.name };
  });
  const add = (name: string) => {
    const slot = [0, 1, 2, 3].find((i) => !shown.some((p) => p.slot === i));
    if (name && slot !== undefined) setPicked([...shown, { name, slot }]);
  };
  const unused = [...o.eventNames].sort().filter((x) => !shown.some((p) => p.name === x));
  return (
    <Card
      title="Events over time"
      table={<LineTable days={days} lines={lines} />}
      controls={
        <div className="viz-controls">
          <MeasurePicker value={measure} onChange={setMeasure} />
          {shown.length < 4 && <StepSelect label="Add an event to the chart" value="" placeholder="Add an event…" options={unused} onChange={add} />}
        </div>
      }
    >
      {shown.length === 0 ? (
        <p className="hint" style={{ margin: 0 }}>
          Add an event to draw it.
        </p>
      ) : (
        <>
          <Legend items={lines.map((l) => ({ label: l.label, color: l.color, onRemove: () => setPicked(shown.filter((p) => p.name !== l.name)) }))} />
          <LineChart days={days} lines={lines} />
        </>
      )}
    </Card>
  );
}

function Funnel({ site, days, options }: { site: Site; days: number; options: string[] }) {
  const toast = useToast();
  const [steps, setSteps] = useState<string[]>(site.funnels[0]?.steps ?? [options[0], options[1] ?? options[0]]);
  const key = steps.join("|");
  const [result, busy] = useKept(() => api.funnel(site.key, days, steps).then((r) => ({ key, steps: r.steps })), [days, key], (e) => toast(e.message));
  const done = result && result.steps.length === steps.length ? result.steps : null;
  const first = done?.[0]?.count ?? 0, last = done?.[done.length - 1]?.count ?? 0;
  const took = done?.slice(1).every((s) => s.medianSeconds != null) ? done.slice(1).reduce((a, s) => a + (s.medianSeconds ?? 0), 0) : null;

  return (
    <Card
      title="Funnel"
      note="Counts people who did each step after the one before, at any time in the period. A signed-in person counts once; a signed-out visit counts by itself."
      table={
        done && (
          <div className="mtable-wrap">
            <table className="mtable">
              <thead>
                <tr>
                  <th scope="col">step</th>
                  <th scope="col">reached</th>
                  <th scope="col">of step 1</th>
                  <th scope="col">of the step before</th>
                  <th scope="col">typical time</th>
                </tr>
              </thead>
              <tbody>
                {done.map((s, i) => (
                  <tr key={i}>
                    <td>
                      {i + 1}. {stepLabel(steps[i])}
                    </td>
                    <td>{n(s.count)}</td>
                    <td>{pct(s.count, first)}</td>
                    <td>{i ? pct(s.count, done[i - 1].count) : "–"}</td>
                    <td>{s.medianSeconds != null ? duration(s.medianSeconds) : "–"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )
      }
      controls={
        <>
          <div className="seg" role="group" aria-label="Ready-made funnels">
            {site.funnels.map(({ name, steps: s }) => (
              <button key={name} aria-pressed={s.join("|") === key} onClick={() => setSteps(s)}>
                {name}
              </button>
            ))}
          </div>
          <ol className="funnel-steps">
            {steps.map((s, i) => (
              <li key={i}>
                <span className="funnel-n">{i + 1}</span>
                <StepSelect label={`Step ${i + 1}`} value={s} options={options} onChange={(v) => setSteps(steps.map((x, j) => (j === i ? v : x)))} />
                {steps.length > 2 && (
                  <button className="viz-x" aria-label={`Remove step ${i + 1}`} onClick={() => setSteps(steps.filter((_, j) => j !== i))}>
                    ×
                  </button>
                )}
              </li>
            ))}
            {steps.length < 8 && (
              <li>
                <button className="textbtn" style={{ padding: "8px 0" }} onClick={() => setSteps([...steps, options[0]])}>
                  Add a step
                </button>
              </li>
            )}
          </ol>
        </>
      }
    >
      {!done ? (
        <span className="hint">Loading…</span>
      ) : (
        <Refreshing busy={busy}>
          <div className="funnel-head">
            <div className="stat">
              <span className="n">{pct(last, first)}</span>
              <span className="flabel">Finished all {steps.length} steps</span>
            </div>
            <div className="stat">
              <span className="n">
                {n(last)} <span className="muted">of {n(first)}</span>
              </span>
              <span className="flabel">People</span>
            </div>
            {took !== null && last > 0 && (
              <div className="stat">
                <span className="n">{duration(took)}</span>
                <span className="flabel">Typical time, start to finish</span>
              </div>
            )}
          </div>
          <FunnelChart steps={done} labels={steps.map(stepLabel)} />
        </Refreshing>
      )}
    </Card>
  );
}

function Paths({ site, days, options }: { site: Site; days: number; options: string[] }) {
  const toast = useToast();
  const [step, setStep] = useState(options.find((x) => !x.startsWith("pageview")) ?? options[0]);
  const [p, busy] = useKept(() => api.paths(site.key, days, step), [days, step], (e) => toast(e.message));
  const side = (title: string, rows: { step: string; count: number }[], edge: string) => (
    <div className="mtable-wrap">
      <table className="mtable">
        <thead>
          <tr>
            <th scope="col">{title}</th>
            <th scope="col">times</th>
            <th scope="col">share</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.step}>
              <td>{r.step ? stepLabel(r.step) : edge}</td>
              <td>{n(r.count)}</td>
              <td>{pct(r.count, p?.total ?? 0)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
  return (
    <Card
      title="Before and after"
      controls={<StepSelect label="Event" value={step} options={options} onChange={setStep} />}
      note="What people did just before and just after, inside the same visit. Band thickness is how often."
      table={
        p && p.total > 0 ? (
          <div className="two-col">
            {side("Just before", p.before, "start of visit")}
            {side("Just after", p.after, "end of visit")}
          </div>
        ) : undefined
      }
    >
      {!p ? (
        <span className="hint">Loading…</span>
      ) : p.total === 0 ? (
        <p className="hint" style={{ margin: 0 }}>
          Nobody did this in the period.
        </p>
      ) : (
        <Refreshing busy={busy}>
          <FlowChart paths={p} center={stepLabel(step)} name={stepLabel} />
        </Refreshing>
      )}
    </Card>
  );
}

function Retention({ site }: { site: Site }) {
  const toast = useToast();
  const [r] = useKept(() => api.retention(site.key), [site.key], (e) => toast(e.message));
  if (!r) return null;
  return (
    <Card title="Who comes back" note="Each row is the people who joined in one week; each cell is the share of them who did anything that many weeks later. * marks the week still in progress.">
      {r.cohorts.length === 0 ? (
        <p className="hint" style={{ margin: 0 }}>
          Nobody has joined in the last 12 weeks. This needs signed-in people: see identify() in the README.
        </p>
      ) : (
        <RetentionGrid cohorts={r.cohorts} />
      )}
    </Card>
  );
}

function Counts({ title, first, rows, limit, start = "events" }: { title: string; first: string; start?: Measure; rows: EventsOverview["summary"]["names"]; limit?: number }) {
  const [measure, setMeasure] = useState<Measure>(start);
  const name = (r: { name: string }) => (first === "event" ? stepLabel(r.name) : r.name || "none");
  const sorted = [...rows].sort((a, b) => b[measure] - a[measure]).slice(0, limit);
  return (
    <Card
      title={title}
      controls={rows.length > 0 && <MeasurePicker value={measure} onChange={setMeasure} />}
      table={
        rows.length > 0 && (
          <div className="mtable-wrap">
            <table className="mtable">
              <thead>
                <tr>
                  <th scope="col">{first}</th>
                  <th scope="col">times</th>
                  <th scope="col">people</th>
                  <th scope="col">visits</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.name}>
                    <td>{name(r)}</td>
                    <td>{n(r.events)}</td>
                    <td>{n(r.people)}</td>
                    <td>{n(r.visits)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )
      }
    >
      {rows.length === 0 ? (
        <p className="hint" style={{ margin: 0 }}>
          Nothing yet in this period.
        </p>
      ) : (
        <BarList
          unit={MEASURES.find(([k]) => k === measure)![1].toLowerCase()}
          rows={sorted.map((r) => ({
            label: name(r),
            value: r[measure],
            detail: MEASURES.filter(([k]) => k !== measure).map(([k, label]) => ({ label: label.toLowerCase(), value: n(r[k]) })),
          }))}
        />
      )}
    </Card>
  );
}

type Who = { user: string; label: string } | { session: string; label: string };

function Timeline({ site, who, onClose }: { site: Site; who: Who; onClose: () => void }) {
  const toast = useToast();
  const [rows, setRows] = useState<EventRow[] | null>(null);
  const id = "user" in who ? who.user : who.session;
  useEffect(() => {
    let live = true;
    setRows(null);
    api
      .timeline(site.key, "user" in who ? { user: who.user } : { session: who.session })
      .then((r) => live && setRows(r.events))
      .catch((e: Error) => toast(e.message));
    return () => {
      live = false;
    };
  }, [id, toast]); // eslint-disable-line react-hooks/exhaustive-deps

  // Newest visit first; inside a visit, in the order things happened.
  const visits = useMemo(() => {
    const by = new Map<string, EventRow[]>();
    for (const r of rows ?? []) by.set(r.session, [r, ...(by.get(r.session) ?? [])]);
    return [...by.values()];
  }, [rows]);

  return (
    <section className="field timeline" style={{ gap: 16 }} aria-live="polite">
      <div className="mhead">
        <span className="flabel">{"user" in who ? `What ${who.label} did` : who.label}</span>
        <button className="textbtn dim" onClick={onClose}>
          Close
        </button>
      </div>
      {!rows ? (
        <span className="hint">Loading…</span>
      ) : rows.length === 0 ? (
        <p className="hint" style={{ margin: 0 }}>
          Nothing recorded.
        </p>
      ) : (
        visits.map((v) => (
          <div key={v[0].session} className="field" style={{ gap: 6 }}>
            <span className="hint">
              {when(v[0].at)} · {v[0].session ? v[0].device : "sent by the server"} · {v.length} {v.length === 1 ? "event" : "events"}
            </span>
            <ol className="tl">
              {v.map((r, i) => (
                <li key={i}>
                  <time dateTime={r.at}>{clock(r.at)}</time>
                  <span>{r.name === "pageview" ? `page view ${r.path}` : words(r.name)}</span>
                  <span className="muted">
                    {Object.entries(r.props)
                      .map(([k, val]) => `${k} ${val === true ? "yes" : val === false ? "no" : val}`)
                      .join(" · ")}
                  </span>
                </li>
              ))}
            </ol>
          </div>
        ))
      )}
      {rows && rows.length >= 500 && <span className="hint">Showing the latest 500 events.</span>}
    </section>
  );
}

function People({ site, days }: { site: Site; days: number }) {
  const toast = useToast();
  const [data, setData] = useState<{ people: EventPerson[]; visits: EventVisit[] } | null>(null);
  const [who, setWho] = useState<Who | null>(null);
  const [all, setAll] = useState(false);
  useEffect(() => {
    let live = true;
    setData(null);
    api
      .people(site.key, days)
      .then((r) => live && setData(r))
      .catch((e: Error) => toast(e.message));
    return () => {
      live = false;
    };
  }, [days, toast]);
  if (!data) return null;
  return (
    <>
      <section className="field" style={{ gap: 12 }}>
        <span className="flabel">People</span>
        {data.people.length === 0 ? (
          <p className="hint" style={{ margin: 0 }}>
            Nobody signed in during this period.
          </p>
        ) : (
          <div className="mtable-wrap">
            <table className="mtable">
              <thead>
                <tr>
                  <th scope="col">person</th>
                  <th scope="col">events</th>
                  <th scope="col">visits</th>
                  <th scope="col">days active</th>
                  <th scope="col">last seen</th>
                </tr>
              </thead>
              <tbody>
                {(all ? data.people : data.people.slice(0, 15)).map((p) => (
                  <tr key={p.id}>
                    <td>
                      <button className="textbtn" style={{ padding: 0, textTransform: "none", letterSpacing: 0 }} onClick={() => setWho({ user: p.id, label: p.label || p.id })}>
                        {p.label || p.id}
                      </button>
                    </td>
                    <td>{n(p.events)}</td>
                    <td>{n(p.visits)}</td>
                    <td>{n(p.activeDays)}</td>
                    <td>{when(p.lastSeen)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {!all && data.people.length > 15 && (
        <div>
          <button className="textbtn" style={{ marginLeft: -6 }} onClick={() => setAll(true)}>
            Show all {data.people.length} people
          </button>
        </div>
      )}
      {who && "user" in who && <Timeline site={site} who={who} onClose={() => setWho(null)} />}

      <section className="field" style={{ gap: 12 }}>
        <span className="flabel">Latest visits</span>
        {data.visits.length === 0 ? (
          <p className="hint" style={{ margin: 0 }}>
            No visits yet in this period.
          </p>
        ) : (
          <div className="mtable-wrap">
            <table className="mtable">
              <thead>
                <tr>
                  <th scope="col">started</th>
                  <th scope="col">who</th>
                  <th scope="col">device</th>
                  <th scope="col">arrived on</th>
                  <th scope="col">from</th>
                  <th scope="col">events</th>
                </tr>
              </thead>
              <tbody>
                {data.visits.map((v) => (
                  <tr key={v.session}>
                    <td>
                      <button className="textbtn" style={{ padding: 0, textTransform: "none", letterSpacing: 0 }} onClick={() => setWho({ session: v.session, label: `Visit, ${when(v.started)}${v.user ? ` · ${v.label || v.user}` : " · signed out"}` })}>
                        {when(v.started)}
                      </button>
                    </td>
                    <td>{v.user ? v.label || v.user : <span className="muted">signed out</span>}</td>
                    <td>{v.device}</td>
                    <td>{v.entry}</td>
                    <td>{v.source || "–"}</td>
                    <td>{n(v.events)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {who && "session" in who && <Timeline site={site} who={who} onClose={() => setWho(null)} />}
    </>
  );
}

type View = "overview" | "actions" | "dropoff" | "paths" | "returning" | "people";
// One question at a time: the name on the tab, and what the view answers.
const VIEWS: [View, string, string][] = [
  ["overview", "Overview", "How busy is it?"],
  ["actions", "Actions", "What do people do, and how often?"],
  ["dropoff", "Drop-off", "Where do people give up on the way to something?"],
  ["paths", "Paths", "What do people do just before and after an action?"],
  ["returning", "Returning", "Do people come back after they join?"],
  ["people", "People", "What did one person do, step by step?"],
];

export default function EventsView({ site, keepDays }: { site: Site; keepDays: number }) {
  const toast = useToast();
  const [days, setDays] = useState(30);
  const [view, setView] = useState<View>("overview");
  const [o, busy] = useKept(() => api.summary(site.key, days), [site.key, days], (e) => toast(e.message));

  // Every event, then page views of one route.
  const options = useMemo(() => {
    if (!o) return [];
    const names = [...o.eventNames].sort();
    const paths = [...o.paths].sort().map((p) => `pageview@${p}`);
    return [...names, ...paths];
  }, [o]);

  const shown = o?.summary.days ?? days; // the period the numbers on screen belong to
  const dayList = useMemo(() => lastDays(Math.max(shown, 2)), [shown]);
  const period = shown === 1 ? "day" : `${shown} days`;
  const spark = (key: keyof EventTotals) => {
    const by = new Map(o?.summary.daily.map((d) => [d.day, d[key]]) ?? []);
    return dayList.map((d) => by.get(d) ?? 0);
  };

  return (
    <div className="metrics">
      <div className="views" role="group" aria-label="What to look at">
        {VIEWS.map(([k, label]) => (
          <button key={k} aria-pressed={view === k} onClick={() => setView(k)}>
            {label}
          </button>
        ))}
      </div>
      <div className="view-head">
        <p className="view-lede">{VIEWS.find(([k]) => k === view)![2]}</p>
        {view !== "returning" && (
          <div className="seg" role="group" aria-label="Period">
            {[
              [1, "Today"],
              [7, "7 days"],
              [30, "30 days"],
              [90, "90 days"],
              [365, "1 year"],
            ].filter(([d]) => !keepDays || (d as number) <= Math.max(keepDays, 1)).map(([d, label]) => (
              <button key={d} aria-pressed={days === d} onClick={() => setDays(d as number)}>
                {label}
              </button>
            ))}
          </div>
        )}
      </div>
      {!o ? (
        <div className="loading" style={{ minHeight: 200 }}>
          Loading
        </div>
      ) : (
        <>
          {view === "overview" && (
            <Refreshing busy={busy}>
              <div className="metrics">
                <div className="stat-grid three">
                  <StatTile label="Visits" value={o.summary.totals.visits} previous={o.summary.previous.visits} spark={spark("visits")} period={period} />
                  <StatTile label="Signed-in people" value={o.summary.totals.people} previous={o.summary.previous.people} spark={spark("people")} period={period} />
                  <StatTile label="Events" value={o.summary.totals.events} previous={o.summary.previous.events} spark={spark("events")} period={period} />
                </div>
                {shown > 1 && <Activity o={o} days={dayList} />}
                <Counts title="Most common actions" first="event" rows={o.summary.names} limit={6} />
                <Counts title="Where visits came from" first="source" rows={o.summary.sources} start="visits" />
              </div>
            </Refreshing>
          )}
          {view === "actions" && (
            <Refreshing busy={busy}>
              <div className="metrics">
                {shown > 1 && <Trends o={o} days={dayList} />}
                <Counts title="What people do" first="event" rows={o.summary.names} />
                <Counts title="Pages" first="page" rows={o.summary.pages} />
              </div>
            </Refreshing>
          )}
          {view === "dropoff" && <Funnel site={site} days={days} options={options} />}
          {view === "paths" && <Paths site={site} days={days} options={options} />}
          {view === "returning" && <Retention site={site} />}
          {view === "people" && <People site={site} days={days} />}

          <details className="view-about">
            <summary>What is recorded</summary>
            <p className="hint">
              The page's path without its query, the event's name and values, phone or desktop, and a category for where a visit came from. No IP address, browser details or full referrer.{" "}
              {site.events ? "Only the events and values listed in footfall.json are kept." : "This site accepts any event; list its events in footfall.json to keep only those."} {keepDays ? `Kept ${keepDays} days.` : "Kept for good."} A visit is one
              browser tab until it closes. Days are UTC.
            </p>
          </details>
        </>
      )}
    </div>
  );
}
