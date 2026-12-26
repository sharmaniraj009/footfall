export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const r = await fetch(path, { method, headers: body ? { "Content-Type": "application/json" } : undefined, body: body ? JSON.stringify(body) : undefined });
  if (r.status === 204) return undefined as T;
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new ApiError(r.status, data.error ?? "The server didn't answer.");
  return data;
}
const get = <T,>(path: string, q: Record<string, string | number> = {}, steps: string[] = []) =>
  call<T>("GET", `/api/${path}?${new URLSearchParams([...Object.entries(q).map(([k, v]) => [k, String(v)]), ...steps.map((s) => ["step", s])])}`);

export const api = {
  login: (password: string) => call<void>("POST", "/api/login", { password }),
  logout: () => call<void>("POST", "/api/logout"),
  sites: () => get<{ sites: Site[]; keepDays: number }>("sites"),
  summary: (site: string, days: number) => get<EventsOverview>("summary", { site, days }),
  landing: (site: string, days: number) => get<Landing>("landing", { site, days }),
  funnel: (site: string, days: number, steps: string[]) => get<{ steps: FunnelStep[] }>("funnel", { site, days }, steps),
  paths: (site: string, days: number, step: string) => get<EventPaths>("paths", { site, days, step }),
  retention: (site: string) => get<{ cohorts: RetentionCohort[] }>("retention", { site }),
  people: (site: string, days: number) => get<{ people: EventPerson[]; visits: EventVisit[] }>("people", { site, days }),
  timeline: (site: string, who: { user: string } | { session: string }) => get<{ events: EventRow[] }>("timeline", { site, ...who }),
};

export interface Site {
  key: string;
  name: string;
  origins: string[];
  events: Record<string, Record<string, "bool" | "number" | string[]>> | null; // null: any event is accepted
  paths: string[];
  funnels: { name: string; steps: string[] }[];
  lite: boolean;
  goal: string; // lite: "" when none is set
}
export interface LandingCount {
  name: string;
  visits: number;
  reached: number; // visits that reached the goal
}
export interface Landing {
  days: number;
  totals: LandingCount;
  previous: LandingCount;
  daily: LandingCount[]; // name is the day
  sources: LandingCount[];
  campaigns: LandingCount[];
  devices: LandingCount[];
  clicks: { name: string; visits: number; times: number }[];
  scroll: { depth: number; visits: number }[];
}
export interface EventTotals {
  events: number;
  people: number; // signed-in people
  visits: number; // browser-tab visits, signed in or not
}
export interface EventsOverview {
  summary: {
    days: number;
    totals: EventTotals;
    previous: EventTotals; // the same length of time just before
    series: ({ day: string; name: string } & EventTotals)[]; // per event, per day
    daily: ({ day: string } & EventTotals)[];
    names: ({ name: string } & EventTotals)[];
    pages: ({ name: string } & EventTotals)[];
    sources: ({ name: string } & EventTotals)[];
  };
  eventNames: string[];
  paths: string[];
}
export interface FunnelStep {
  name: string;
  path?: string;
  count: number;
  medianSeconds: number | null; // typical time from the step before
}
export interface RetentionCohort {
  week: string; // the Monday of the week they joined in
  size: number;
  active: number[]; // people active in each week since; index 0 is the joining week
}
export interface EventPaths {
  total: number;
  before: { step: string; count: number }[];
  after: { step: string; count: number }[];
}
export interface EventPerson {
  id: string;
  label: string;
  events: number;
  visits: number;
  activeDays: number;
  lastSeen: string;
}
export interface EventVisit {
  session: string;
  user: string; // "" for a signed-out visit
  label: string;
  device: string;
  started: string;
  ended: string;
  events: number;
  entry: string;
  source: string;
}
export interface EventRow {
  at: string;
  session: string;
  name: string;
  path: string;
  props: Record<string, string | number | boolean>;
  device: string;
}
