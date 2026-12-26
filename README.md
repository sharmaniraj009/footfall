# Footfall

See what people do on your sites, step by step: trends, funnels, what happens
before and after an action, who comes back, and one person's timeline. You host
it yourself. One Go binary and a Postgres database serve any number of sites.

It began as the usage events inside Owned, made independent of that app.

**What is stored:** the event's name, its values, the page's path (not the
query string), a random code per browser tab, phone or desktop, and a category
for where the visit came from (search, instagram, direct…), with the campaign name
if the link had one. No cookies on your
site, IP addresses, user agents or full referrers. Bots are ignored.

## Run it

Needs Go 1.26, Node 22 and Postgres.

```sh
make                                   # builds bin/footfall
createdb footfall
cp footfall.example.json footfall.json # then list your own sites in it

export FOOTFALL_DATABASE_URL='postgres:///footfall?host=/var/run/postgresql'
export FOOTFALL_SECRET=$(openssl rand -hex 32)   # keep this one; see below
export FOOTFALL_PASSWORD='the dashboard password'
bin/footfall
```

The dashboard is at http://localhost:8090. The tables are made on first start.
`bin/footfall help` lists every setting and command.

Keep `FOOTFALL_SECRET` the same between restarts: the sites' secrets, the read
token and dashboard sign-ins are all derived from it.

## Add it to a site

Any site, with a script tag:

```html
<script defer src="https://stats.example.com/t.js" data-site="my-shop"></script>
```

That records page views, including when a single-page app changes the address.
Record a click without writing any script:

```html
<button data-track="plan_pick" data-track-plan="pro">Choose Pro</button>
```

or anything else from your code:

```js
footfall.capture("cart_add");
```

In an app with a build step, use the client in `client/`
(`npm install ../footfall/client` after `make`):

```ts
import { init } from "footfall-client";

// Optional: list your events and TypeScript checks every call.
type Events = { cart_add: {}; plan_pick: { plan: "free" | "pro" } };

export const footfall = init<Events>({ host: "https://stats.example.com", site: "my-shop" });
footfall.capture("plan_pick", { plan: "pro" });
```

**Nothing showing up?** Add `data-debug` to the script tag (or `debug: true`).
The browser console then says what the server kept, and why it dropped the rest.
The usual cause is an address missing from the site's `origins`.

## Landing pages: the lite version

For a single page you don't need the whole dashboard. Mark the site as lite and
say what counts as success:

```json
"my-landing": { "origins": ["https://example.com"], "lite": true, "goal": "signup" }
```

```html
<script defer src="https://stats.example.com/t.js" data-site="my-landing" data-lite></script>
<a href="/signup" data-track="signup">Get started</a>
```

You get one screen: visits, how many reached the goal, which sources bring people
who do, what they clicked, and how far they scrolled. Clicks on links and buttons
are recorded by themselves, under the text on them (up to 60 characters), so use
`data-lite` only where that text is the same for everyone, not in an app that
shows people's names on buttons.

To see **which post or ad** brought people, tag the links you share:

```
https://example.com/?utm_source=instagram&utm_campaign=diwali-reel
```

Tag links in apps such as WhatsApp too: they often don't say where a visit came
from, and without a tag it counts as "direct".

The goal can also come from your code, `footfall.capture("signup")`, or from your
server, if you pass along the visit's `footfall.session()`.

## footfall.json

One entry per site. `bin/footfall check` checks it; restart to apply a change.

| Key | |
|---|---|
| `origins` | Where the site runs, e.g. `https://example.com`, `https://*.example.com`, or `*` for anywhere. Events from other addresses are dropped. |
| `events` | The only events to store, with the values each may carry: `"bool"`, `"number"` or a list of words. |
| `paths` | Route patterns, e.g. `/products/:slug` or `/docs/*`. Other addresses are stored as `(other)`. |
| `funnels` | Ready-made funnels for the dashboard. A step is an event, or `pageview@/path`. |
| `lite`, `goal` | For a landing page; see above. Instead of `events` and `funnels`. |
| `keepDays` | At the top level, for all sites: delete events older than this many days. Left out, events are kept for good. |

`events` and `paths` are optional. **With them**, nothing unexpected can be
stored, whatever a page sends, so no names, emails or typed text. **Without
them**, any event is accepted, with text values up to 100 characters, and paths
are stored with numbers, long codes and emails replaced by `:id`. That is quick
to start with, but then it's up to you not to send anything personal.

## Signed-in people

Tell the page who is signed in, and a visit that began signed out joins up with
the account. That is also what "Returning" and "People" need. Since anyone could
type someone else's id into a request, your server signs it:

```js
// on your server; SITE_SECRET is printed by: footfall secret my-shop
const sig = crypto.createHmac("sha256", SITE_SECRET).update(userId).digest("hex");
```

```js
// in the page, once you know who it is
footfall.identify(userId, sig);
footfall.reset(); // on sign-out
```

Use an internal id, not an email address. An id whose signature is wrong is
ignored and the visit stays signed out.

## From your own server

Send `Authorization: Bearer <site secret>`. Never put the site secret in a page.

| | |
|---|---|
| `POST /api/v1/events` | `{"events":[{"name":"order_done","user":"42","props":{},"at":"2026-01-02T15:04:05Z"}]}`, for things a browser shouldn't be trusted with. Up to 1000; each needs `user` or `session` (`footfall.session()` in the page). |
| `PUT /api/v1/people/42` | `{"label":"anna","joinedAt":"…","tracking":false}`, each optional. `label` is shown on the dashboard. `joinedAt` sets the retention week (otherwise: first seen). |
| `GET /api/v1/people/42` | Everything stored about them, for a data export. |
| `DELETE /api/v1/people/42` | Deletes them and their events, for when an account is deleted. |

**Consent and opting out.** `tracking: false` deletes what was stored about
someone and keeps nothing from then on. For visitors who aren't signed in,
`footfall.optOut()` stops recording in that browser. Footfall doesn't ask for
consent: if you need it, add the script only once you have it. Say in your
privacy policy what you record.

## Ask Claude about it

Footfall is also an MCP server, read-only:

```sh
claude mcp add --transport http footfall https://stats.example.com/mcp \
  --header "Authorization: Bearer $(bin/footfall token)"
```

The same token works for scripts: `GET /api/summary?site=my-shop&days=30`, and
`landing`, `funnel`, `paths`, `retention`, `people`, `timeline`, `sites`.

## Put it on a server

1. Copy `bin/footfall` to `/opt/footfall/` and `footfall.json` to `/etc/footfall/`.
2. Put the settings in `/etc/footfall/footfall.env` (`chmod 600`), with
   `FOOTFALL_TRUST_PROXY=1`.
3. Install `deploy/footfall.service` in `/etc/systemd/system/`, then
   `systemctl enable --now footfall`.
4. Put HTTPS in front with `deploy/Caddyfile`. `GET /healthz` is for monitoring.

Some ad blockers block requests to a separate stats domain. Expect the numbers
to be a little low.

Run one instance: rate limits and the few seconds of events waiting to be
written are held in memory. They are written on a normal stop; a crash can lose
up to 5 seconds.

## Work on it

```sh
export FOOTFALL_TEST_DATABASE_URL='postgres://…/footfall_test'
make test   # Go
make e2e    # a real browser, a site on another origin, and the dashboard
```

`internal/ingest` decides what is stored, `internal/store` holds the queries,
`internal/server` the HTTP and MCP side, `client/` the browser client, and `web/`
the dashboard.
