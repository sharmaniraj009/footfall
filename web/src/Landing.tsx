import { useMemo, useState } from "react";
import { api, LandingCount, Site } from "./api";
import { BarList, Card, Legend, LineChart, LineTable, num, pct, Refreshing, SERIES, StatTile, useKept } from "./charts";
import { lastDays } from "./Events";
import { useToast } from "./toast";

// The lite dashboard: one screen for a landing page.

const words = (s: string) => s.replace(/_/g, " ");
const PERIODS: [number, string][] = [
  [1, "Today"],
  [7, "7 days"],
  [30, "30 days"],
  [90, "90 days"],
];

function Rates({ title, first, rows, goal }: { title: string; first: string; rows: LandingCount[]; goal: string }) {
  return (
    <section className="field" style={{ gap: 12 }}>
      <span className="flabel">{title}</span>
      <div className="mtable-wrap">
        <table className="mtable">
          <thead>
            <tr>
              <th scope="col">{first}</th>
              <th scope="col">visits</th>
              {goal && <th scope="col">{words(goal)}</th>}
              {goal && <th scope="col">rate</th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.name}>
                <td>{r.name}</td>
                <td>{num(r.visits)}</td>
                {goal && <td>{num(r.reached)}</td>}
                {goal && <td>{pct(r.reached, r.visits)}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

export default function LandingView({ site }: { site: Site }) {
  const toast = useToast();
  const [days, setDays] = useState(30);
  const [d, busy] = useKept(() => api.landing(site.key, days), [site.key, days], (e) => toast(e.message));
  const shown = d?.days ?? days; // the period the numbers on screen belong to
  const dayList = useMemo(() => lastDays(Math.max(shown, 2)), [shown]);
  if (!d) return <div className="loading">Loading</div>;

  const by = new Map(d.daily.map((x) => [x.name, x]));
  const visits = dayList.map((x) => by.get(x)?.visits ?? 0), reached = dayList.map((x) => by.get(x)?.reached ?? 0);
  const lines = [{ label: "Visits", color: SERIES[0], values: visits }];
  if (site.goal) lines.push({ label: words(site.goal), color: SERIES[1], values: reached });
  const period = shown === 1 ? "day" : `${shown} days`;
  const { totals: t, previous: p } = d;

  return (
    <div className="metrics">
      <div className="view-head">
        <p className="view-lede">Is the page working?</p>
        <div className="seg" role="group" aria-label="Period">
          {PERIODS.map(([n, label]) => (
            <button key={n} aria-pressed={days === n} onClick={() => setDays(n)}>
              {label}
            </button>
          ))}
        </div>
      </div>
      <Refreshing busy={busy}>
        <div className="metrics">
          <div className="stat-grid three">
            <StatTile label="Visits" value={t.visits} previous={p.visits} spark={visits} period={period} />
            {site.goal ? (
              <>
                <StatTile label={words(site.goal)} value={t.reached} previous={p.reached} spark={reached} period={period} />
                <div className="stat" style={{ alignContent: "start" }}>
                  <span className="n">{pct(t.reached, t.visits)}</span>
                  <span className="flabel">Reached the goal</span>
                  <span className="viz-delta muted">{p.visits > 0 ? `${pct(p.reached, p.visits)} in the ${period} before` : "no earlier figure to compare"}</span>
                </div>
              </>
            ) : (
              <p className="hint">Set a goal for this site in footfall.json to see how many visits reach it.</p>
            )}
          </div>
          {shown > 1 && (
            <Card title="Per day" table={<LineTable days={dayList} lines={lines} />}>
              {lines.length > 1 && <Legend items={lines} />}
              <LineChart days={dayList} lines={lines} />
            </Card>
          )}
          <div className="two-col">
            <Rates title="Where visits came from" first="source" rows={d.sources} goal={site.goal} />
            {d.campaigns.length > 0 ? (
              <Rates title="Which post or ad" first="campaign" rows={d.campaigns} goal={site.goal} />
            ) : (
              <section className="field" style={{ gap: 12 }}>
                <span className="flabel">Which post or ad</span>
                <p className="hint" style={{ margin: 0 }}>
                  Add ?utm_source=instagram&amp;utm_campaign=your-post to the links you share, and each one is counted here.
                </p>
              </section>
            )}
            <Rates title="Devices" first="device" rows={d.devices} goal={site.goal} />
          </div>
          <Card title="What people clicked">
            {d.clicks.length === 0 ? (
              <p className="hint" style={{ margin: 0 }}>
                No clicks on links or buttons yet. They are recorded when the script tag has data-lite.
              </p>
            ) : (
              <BarList unit="visits" rows={d.clicks.map((c) => ({ label: c.name, value: c.visits, detail: [{ label: "clicks", value: num(c.times) }] }))} />
            )}
          </Card>
          <Card title="How far they scrolled" note="Visits that saw this much of the page.">
            <BarList
              unit="visits"
              rows={d.scroll.map((s) => ({ label: s.depth === 100 ? "Whole page" : `${s.depth}% of the page`, value: s.visits, detail: [{ label: "of all visits", value: pct(s.visits, t.visits) }] }))}
            />
          </Card>
        </div>
      </Refreshing>
    </div>
  );
}
