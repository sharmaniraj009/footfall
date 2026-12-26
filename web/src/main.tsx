import { FormEvent, useCallback, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, ApiError, Site } from "./api";
import EventsView from "./Events";
import LandingView from "./Landing";
import { ToastProvider } from "./toast";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/500.css";
import "./styles.css";

function Login({ onDone }: { onDone: () => void }) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setError("");
    api.login(password).then(onDone, (e: Error) => setError(e.message));
  };
  return (
    <form className="login" onSubmit={submit}>
      <h1>Footfall</h1>
      <div className="field">
        <label htmlFor="password">Password</label>
        <input id="password" className="input" type="password" autoComplete="current-password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
      </div>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <button className="textbtn">Sign in</button>
    </form>
  );
}

function App() {
  const [data, setData] = useState<{ sites: Site[]; keepDays: number } | null>(null);
  const [state, setState] = useState<"loading" | "out" | "in" | "failed">("loading");
  const [key, setKey] = useState(() => new URLSearchParams(window.location.search).get("site") ?? "");
  const load = useCallback(() => {
    api.sites().then(
      (d) => {
        setData(d);
        setState("in");
      },
      (e) => setState(e instanceof ApiError && e.status === 401 ? "out" : "failed"),
    );
  }, []);
  useEffect(load, [load]);

  if (state === "out") return <Login onDone={load} />;
  if (state === "failed") return <div className="loading">The server didn't answer. Reload to try again.</div>;
  if (!data) return <div className="loading">Loading</div>;
  const site = data.sites.find((s) => s.key === key) ?? data.sites[0];
  const pick = (k: string) => {
    setKey(k);
    window.history.replaceState(null, "", `?site=${k}`);
  };
  return (
    <>
      <header className="top">
        <h1>Footfall</h1>
        {data.sites.length > 1 ? (
          <select className="input" aria-label="Site" value={site.key} onChange={(e) => pick(e.target.value)}>
            {data.sites.map((s) => (
              <option key={s.key} value={s.key}>
                {s.name}
              </option>
            ))}
          </select>
        ) : (
          <span>{site.name}</span>
        )}
        <button className="textbtn dim" onClick={() => api.logout().then(() => setState("out"))}>
          Sign out
        </button>
      </header>
      <main>
        {site.lite ? <LandingView key={site.key} site={site} /> : <EventsView key={site.key} site={site} keepDays={data.keepDays} />}
      </main>
    </>
  );
}

createRoot(document.getElementById("root")!).render(
  <ToastProvider>
    <App />
  </ToastProvider>,
);
